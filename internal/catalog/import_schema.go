package catalog

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"datascope-server/internal/management"
)

var importIdentifier = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
var importWords = regexp.MustCompile(`[^a-z0-9]+`)

func defaultImportName(source, prefix string, index int, used map[string]bool) string {
	name := strings.ToLower(strings.TrimSpace(source))
	for _, r := range name {
		if r > 127 {
			name = ""
			break
		}
	}
	name = strings.Trim(importWords.ReplaceAllString(name, "_"), "_")
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		name = prefix + "_" + name
	}
	if !importIdentifier.MatchString(name) {
		name = fmt.Sprintf("%s_%03d", prefix, index+1)
	}
	// Prefix SQL keywords rather than relying on quoting in handwritten queries.
	if isImportKeyword(name) || prefix == "t" && strings.HasPrefix(name, "sqlite_") {
		name = prefix + "_" + name
	}
	if len(name) > 63 {
		name = name[:63]
	}
	base := name
	for n := 2; used[name]; n++ {
		suffix := fmt.Sprintf("_%d", n)
		if len(base)+len(suffix) > 63 {
			base = base[:63-len(suffix)]
		}
		name = base + suffix
	}
	used[name] = true
	return name
}

func isImportKeyword(name string) bool {
	// SQLite's complete keyword set; these names must also work without quotes.
	return strings.Contains(" abort action add after all alter always analyze and as asc attach autoincrement before begin between by cascade case cast check collate column commit conflict constraint create cross current current_date current_time current_timestamp database default deferrable deferred delete desc detach distinct do drop each else end escape except exclude exclusive exists explain fail filter first following for foreign from full generated glob group groups having if ignore immediate in index indexed initially inner insert instead intersect into is isnull join key last left like limit match materialized natural no not nothing notnull null nulls of offset on or order others outer over partition plan pragma preceding primary query raise range recursive references regexp reindex release rename replace restrict returning right rollback row rows savepoint select set table temp temporary then ties to transaction trigger unbounded union unique update using vacuum values view virtual when where window with without ", " "+name+" ")
}

// DefaultImportSchema is metadata-only and never changes source headers.
func DefaultImportSchema(ctx context.Context, tx *sql.Tx, schema string, tables []string, used map[string]bool) ([]management.ImportTable, error) {
	result := make([]management.ImportTable, 0, len(tables))
	for _, source := range tables {
		rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?,?) ORDER BY cid", source, schema)
		if err != nil {
			return nil, err
		}
		table := management.ImportTable{Source: source, Name: defaultImportName(source, "t", len(used), used)}
		columns := map[string]bool{}
		for rows.Next() {
			var column string
			if err = rows.Scan(&column); err != nil {
				rows.Close()
				return nil, err
			}
			table.Columns = append(table.Columns, management.ImportColumn{Source: column, Name: defaultImportName(column, "c", len(table.Columns), columns), Type: "TEXT"})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		result = append(result, table)
	}
	return result, nil
}

func validateImportTable(table management.ImportTable, headers []string) error {
	if !importIdentifier.MatchString(table.Name) || isImportKeyword(table.Name) || strings.HasPrefix(table.Name, "sqlite_") {
		return fmt.Errorf("表名 %q 必须以小写字母开头，仅含小写字母、数字和下划线，最长 63 字符，且不能为保留名称", table.Name)
	}
	if len(table.Columns) != len(headers) {
		return errors.New("导入字段数量与源文件不一致")
	}
	seen := map[string]bool{}
	for i, c := range table.Columns {
		if c.Source != strings.TrimSpace(headers[i]) {
			return fmt.Errorf("第 %d 列与源文件表头不一致", i+1)
		}
		if !importIdentifier.MatchString(c.Name) || isImportKeyword(c.Name) || seen[c.Name] {
			return fmt.Errorf("字段名 %q 无效、重复或为保留字", c.Name)
		}
		seen[c.Name] = true
		switch c.Type {
		case "TEXT", "INTEGER", "REAL", "BOOLEAN", "DATE", "DATETIME":
		default:
			return fmt.Errorf("不支持的导入类型 %q", c.Type)
		}
	}
	return nil
}

func createMappedImportTable(ctx context.Context, tx *sql.Tx, schema string, table management.ImportTable, headers []string) (*sql.Stmt, error) {
	if err := validateImportTable(table, headers); err != nil {
		return nil, err
	}
	cols := make([]string, len(table.Columns))
	for i, c := range table.Columns {
		// SQLite's date affinity is NUMERIC; store validated ISO dates as TEXT.
		typ := c.Type
		if typ == "DATE" || typ == "DATETIME" {
			typ = "TEXT"
		}
		if typ == "BOOLEAN" {
			typ = "INTEGER"
		}
		cols[i] = quoteImportName(c.Name) + " " + typ
	}
	name := quoteImportName(schema) + "." + quoteImportName(table.Name)
	if _, err := tx.ExecContext(ctx, "CREATE TABLE "+name+" ("+strings.Join(cols, ",")+")"); err != nil {
		return nil, err
	}
	return tx.PrepareContext(ctx, "INSERT INTO "+name+" VALUES (?"+strings.Repeat(",?", len(cols)-1)+")")
}

func convertImportValues(values []any, table management.ImportTable, row int) error {
	for i, c := range table.Columns {
		v, err := convertImportValue(values[i], c.Type)
		if err != nil {
			return fmt.Errorf("表 %s 第 %d 行，字段 %s：%w", table.Source, row, c.Source, err)
		}
		values[i] = v
	}
	return nil
}

func convertImportValue(value any, typ string) (any, error) {
	if value == nil {
		return nil, nil
	}
	s := fmt.Sprint(value)
	if b, ok := value.([]byte); ok {
		s = string(b)
	}
	if typ == "TEXT" {
		return s, nil
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	switch typ {
	case "INTEGER":
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, nil
		}
	case "REAL":
		if n, err := strconv.ParseFloat(s, 64); err == nil && !math.IsInf(n, 0) && !math.IsNaN(n) {
			return n, nil
		}
	case "BOOLEAN":
		switch strings.ToLower(s) {
		case "1", "true":
			return int64(1), nil
		case "0", "false":
			return int64(0), nil
		}
	case "DATE", "DATETIME":
		return convertImportDate(s, typ)
	}
	return nil, fmt.Errorf("值 %q 无法转换为 %s", s, typ)
}

// PreviewStructuredImport uses the same parser and header validation as the final import.
func PreviewStructuredImport(ctx context.Context, content []byte, format string) ([]management.ImportTable, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if format == "csv" || format == "tsv" {
		err = importDelimited(ctx, db, bufio.NewReader(bytes.NewReader(content)), format)
	} else {
		err = importJSON(ctx, db, bytes.NewReader(content), format)
	}
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return DefaultImportSchema(ctx, tx, "main", []string{"data"}, map[string]bool{})
}

func convertImportDate(s, typ string) (any, error) {
	layouts := []string{"2006-01-02"}
	if typ == "DATETIME" {
		layouts = []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05"}
	}
	for _, layout := range layouts {
		if _, err := time.Parse(layout, s); err == nil {
			return s, nil
		}
	}
	return nil, fmt.Errorf("值 %q 无法转换为 %s，请使用 ISO 日期或日期时间", s, typ)
}

// applyDelimitedSchema runs after building the original editable workbook, so
// conversions never rewrite its source headers or strip its leading zeros.
func applyDelimitedSchema(ctx context.Context, db *sql.DB, mapping []management.ImportTable) error {
	if len(mapping) != 1 || mapping[0].Source != "data" {
		return errors.New("文本导入映射与源表不一致")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `ALTER TABLE main.data RENAME TO __datascope_import_source`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT * FROM main.__datascope_import_source`)
	if err != nil {
		return err
	}
	defer rows.Close()
	headers, err := rows.Columns()
	if err != nil {
		return err
	}
	stmt, err := createMappedImportTable(ctx, tx, "main", mapping[0], headers)
	if err != nil {
		return err
	}
	defer stmt.Close()
	row := 1
	for rows.Next() {
		row++
		values := make([]any, len(headers))
		dest := make([]any, len(headers))
		for i := range values {
			dest[i] = &values[i]
		}
		if err = rows.Scan(dest...); err != nil {
			return err
		}
		if err = convertImportValues(values, mapping[0], row); err != nil {
			return err
		}
		if _, err = stmt.ExecContext(ctx, values...); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	stmt.Close()
	if _, err = tx.ExecContext(ctx, `DROP TABLE main.__datascope_import_source`); err != nil {
		return err
	}
	return tx.Commit()
}
