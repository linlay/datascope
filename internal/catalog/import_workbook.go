package catalog

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"datascope-server/internal/management"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"
)

func ImportNamedWorkbook(ctx context.Context, tx *sql.Tx, schema string, b management.ImportedWorkbook) ([]string, error) {
	names, err := importWorkbook(ctx, tx, bytes.NewReader(b.Content), schema, b.Prefix, b.Delimited, b.Schema, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", b.Title, err)
	}
	return names, nil
}

// NormalizeDelimitedWorkbook reuses the strict text importer before generating
// the editable XLSX representation used by source workbooks.
func NormalizeDelimitedWorkbook(ctx context.Context, content []byte, format string) ([]byte, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if err := importDelimited(ctx, db, bufio.NewReader(bytes.NewReader(content)), format); err != nil {
		return nil, err
	}
	data, err := delimitedWorkbook(ctx, db)
	if err == nil && data == nil {
		err = errors.New("文件超出可编辑工作簿限制，无法追加或替换")
	}
	return data, err
}

// SyncUploadedWorkbook maps a single text table to the existing worksheet so
// replacing a file does not rename its SQL table or discard its policies.
func SyncUploadedWorkbook(ctx context.Context, tx *sql.Tx, id string, b management.ImportedWorkbook) ([]byte, error) {
	if b.Delimited {
		var previous, prefix, mappingJSON string
		if err := tx.QueryRowContext(ctx, "SELECT SHEETS_,PREFIX_,IMPORT_SCHEMA_ FROM main.SOURCE_WORKBOOK WHERE BOOK_=?", id).Scan(&previous, &prefix, &mappingJSON); err != nil {
			return nil, err
		}
		var owned []string
		if err := json.Unmarshal([]byte(previous), &owned); err != nil {
			return nil, err
		}
		if len(owned) != 1 {
			return nil, errors.New("CSV、TSV 只能替换单工作表工作簿")
		}
		book, err := excelize.OpenReader(bytes.NewReader(b.Content))
		if err != nil {
			return nil, err
		}
		defer book.Close()
		var mapping []management.ImportTable
		if err = json.Unmarshal([]byte(mappingJSON), &mapping); err != nil {
			return nil, err
		}
		source := owned[0]
		if len(mapping) == 1 {
			source = mapping[0].Source
		}
		if err = book.SetSheetName("data", strings.TrimPrefix(source, prefix)); err != nil {
			return nil, err
		}
		buf, err := book.WriteToBuffer()
		if err != nil {
			return nil, err
		}
		b.Content = buf.Bytes()
	}
	if _, err := tx.ExecContext(ctx, "UPDATE main.SOURCE_WORKBOOK SET DELIMITED_=? WHERE BOOK_=?", b.Delimited, id); err != nil {
		return nil, err
	}
	return b.Content, SyncWorkbook(ctx, tx, id, b.Content)
}

func importWorkbook(ctx context.Context, tx *sql.Tx, src io.Reader, schema, prefix string, delimited bool, mapping []management.ImportTable, linked []string) ([]string, error) {
	book, err := excelize.OpenReader(src, excelize.Options{UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 8 << 20})
	if err != nil {
		return nil, fmt.Errorf("读取 XLSX 工作簿：%w", err)
	}
	defer book.Close()
	if linked != nil {
		names := book.GetSheetList()
		if len(linked) == 0 {
			return nil, ErrSheetStructure
		}
		primary := linked[0]
		if !slices.Contains(names, primary) {
			return nil, fmt.Errorf("%w：请恢复已删除或更名的关联工作表：%s", ErrSheetStructure, primary)
		}
		visible, err := book.GetSheetVisible(primary)
		if err != nil {
			return nil, err
		}
		if !visible {
			return nil, fmt.Errorf("%w：请取消隐藏首个关联工作表：%s", ErrSheetStructure, primary)
		}
		if names[0] != primary {
			return nil, fmt.Errorf("%w：请将关联工作表移回首位：%s", ErrSheetStructure, primary)
		}
		for _, name := range linked[1:] {
			if !slices.Contains(names, name) {
				return nil, fmt.Errorf("%w：请恢复已删除或更名的关联工作表：%s", ErrSheetStructure, name)
			}
		}
	}
	used := map[string]bool{}
	var sheets []string
	for _, name := range book.GetSheetList() {
		if linked != nil && !slices.Contains(linked, name) {
			continue
		}
		visible, err := book.GetSheetVisible(name)
		if err != nil {
			return nil, err
		}
		if !visible && linked == nil {
			continue
		}
		rows, err := book.Rows(name)
		if err != nil {
			return nil, err
		}
		var plan *management.ImportTable
		if len(mapping) > 0 {
			for i := range mapping {
				if mapping[i].Source == prefix+name {
					if plan != nil {
						rows.Close()
						return nil, errors.New("重复的工作表映射")
					}
					plan = &mapping[i]
				}
			}
			if plan != nil {
				used[plan.Source] = true
			}
		}
		imported, err := importSheet(ctx, tx, schema, prefix+name, rows, delimited, plan)
		closeErr := rows.Close()
		if err != nil {
			return nil, fmt.Errorf("工作表 %q：%w", name, err)
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if imported {
			if len(mapping) > 0 && plan == nil {
				return nil, fmt.Errorf("工作表 %q 缺少导入映射", name)
			}
			target := prefix + name
			if plan != nil {
				target = plan.Name
			}
			sheets = append(sheets, target)
		}
	}
	if len(mapping) > 0 && len(used) != len(mapping) {
		return nil, errors.New("工作表映射与源文件不一致")
	}
	if len(sheets) == 0 {
		return nil, errors.New("工作簿没有可导入的可见工作表")
	}
	return sheets, nil
}

func importSheet(ctx context.Context, tx *sql.Tx, schema, name string, rows *excelize.Rows, textRows bool, plan *management.ImportTable) (bool, error) {
	var stmt *sql.Stmt
	var width int
	for line := 1; rows.Next(); line++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		cells, err := rows.Columns()
		if err != nil {
			return false, err
		}
		empty := true
		for _, cell := range cells {
			if strings.TrimSpace(cell) != "" {
				empty = false
				break
			}
		}
		if empty && !(textRows && stmt != nil) {
			continue
		}
		if stmt == nil {
			width = len(cells)
			if plan != nil {
				stmt, err = createMappedImportTable(ctx, tx, schema, *plan, cells)
			} else {
				stmt, err = createImportTableIn(ctx, tx, schema, name, cells, " TEXT")
			}
			if err != nil {
				return false, err
			}
			defer stmt.Close()
			continue
		}
		if len(cells) > width {
			return false, fmt.Errorf("第 %d 行超出表头列数", line)
		}
		values := make([]any, width)
		if textRows {
			for i := range values {
				values[i] = ""
			}
		}
		for i, cell := range cells {
			values[i] = cell
		}
		if plan != nil {
			if err := convertImportValues(values, *plan, line); err != nil {
				return false, err
			}
		}
		if _, err := stmt.ExecContext(ctx, values...); err != nil {
			return false, err
		}
	}
	return stmt != nil, rows.Error()
}

var ErrSheetStructure = errors.New("工作簿未保存")

// WorkbookSheetNames resolves SQL table names back to their worksheet names in import order.
func WorkbookSheetNames(tablesJSON, prefix, mappingJSON string) ([]string, error) {
	var tables []string
	var mapping []management.ImportTable
	if err := json.Unmarshal([]byte(tablesJSON), &tables); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(mappingJSON), &mapping); err != nil {
		return nil, err
	}
	sources := make(map[string]string, len(mapping))
	for _, item := range mapping {
		sources[item.Name] = item.Source
	}
	for i, table := range tables {
		if source, ok := sources[table]; ok {
			table = source
		}
		tables[i] = strings.TrimPrefix(table, prefix)
	}
	if len(tables) == 0 {
		return nil, ErrSheetStructure
	}
	return tables, nil
}

// SyncWorkbook preserves the saved workbook when its new structure cannot be
// projected. In that case queries keep the last complete set of tables.
func SyncWorkbook(ctx context.Context, tx *sql.Tx, id string, data []byte) error {
	var previous, prefix, mappingJSON string
	var delimited bool
	if err := tx.QueryRowContext(ctx, "SELECT SHEETS_,PREFIX_,DELIMITED_,IMPORT_SCHEMA_ FROM main.SOURCE_WORKBOOK WHERE BOOK_=?", id).Scan(&previous, &prefix, &delimited, &mappingJSON); err != nil {
		return err
	}
	var owned []string
	if err := json.Unmarshal([]byte(previous), &owned); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT sync_sheets"); err != nil {
		return err
	}
	var mapping []management.ImportTable
	if err := json.Unmarshal([]byte(mappingJSON), &mapping); err != nil {
		return err
	}
	linked, err := WorkbookSheetNames(previous, prefix, mappingJSON)
	if err != nil {
		return err
	}
	names, err := importWorkbook(ctx, tx, bytes.NewReader(data), "temp", prefix, delimited, mapping, linked)
	if errors.Is(err, ErrSheetStructure) {
		return err
	}
	if err == nil {
		err = publishSheets(ctx, tx, owned, names)
	}
	message := ""
	if err != nil {
		message = err.Error()
		if _, err = tx.ExecContext(ctx, "ROLLBACK TO sync_sheets"); err != nil {
			return err
		}
	} else {
		encoded, err := json.Marshal(names)
		if err != nil {
			return err
		}
		previous = string(encoded)
	}
	if _, err = tx.ExecContext(ctx, "RELEASE sync_sheets"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE main.SOURCE_WORKBOOK SET SYNC_ERROR_=?,SHEETS_=? WHERE BOOK_=?", message, previous, id)
	return err
}

func publishSheets(ctx context.Context, tx *sql.Tx, owned, names []string) error {
	for _, name := range owned {
		if !slices.Contains(names, name) {
			return fmt.Errorf("已同步的工作表 %q 被移除或改名", name)
		}
	}
	for _, name := range names {
		target := "projection." + quoteImportName(name)
		source := "temp." + quoteImportName(name)
		if !slices.Contains(owned, name) {
			if _, err := tx.ExecContext(ctx, "CREATE TABLE "+target+" AS SELECT * FROM "+source); err != nil {
				return err
			}
			continue
		}
		var matches bool
		err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS (
SELECT cid,name FROM pragma_table_info(?, 'temp') EXCEPT SELECT cid,name FROM pragma_table_info(?, 'projection')
) AND NOT EXISTS (
SELECT cid,name FROM pragma_table_info(?, 'projection') EXCEPT SELECT cid,name FROM pragma_table_info(?, 'temp')
)`, name, name, name, name).Scan(&matches)
		if err != nil {
			return err
		}
		if !matches {
			return fmt.Errorf("工作表 %q 的表头与数据库不一致", name)
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM "+target); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO "+target+" SELECT * FROM "+source); err != nil {
			return err
		}
	}
	return nil
}

// delimitedWorkbook renders the validated SQLite rows as literal text cells.
// Files exceeding workbook limits keep their full SQLite representation.
func delimitedWorkbook(ctx context.Context, db *sql.DB) ([]byte, error) {
	rows, err := db.QueryContext(ctx, "SELECT * FROM data")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	headers, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	book := excelize.NewFile()
	defer book.Close()
	if err = book.SetSheetName("Sheet1", "data"); err != nil {
		return nil, err
	}
	writer, err := book.NewStreamWriter("data")
	if err != nil {
		return nil, err
	}
	fields := slices.Clone(headers)
	dest := make([]any, len(fields))
	cells := make([]any, len(fields))
	for i := range fields {
		dest[i] = &fields[i]
	}
	const unpackLimit = 64 << 20
	minimumBytes := 0
	for row := 1; ; row++ {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if row > excelize.TotalRows {
			return nil, nil
		}
		for i, value := range fields {
			// XML markup alone costs more than 16 bytes per serialized cell.
			minimumBytes += 16 + len(value)
			if minimumBytes > unpackLimit {
				return nil, nil
			}
			if len(value) > excelize.TotalCellChars {
				units := 0
				for _, r := range value {
					units += utf16.RuneLen(r)
					if units > excelize.TotalCellChars {
						return nil, nil
					}
				}
			}
			cells[i] = value
		}
		axis, err := excelize.CoordinatesToCellName(1, row)
		if err != nil {
			return nil, err
		}
		if err = writer.SetRow(axis, cells); err != nil {
			return nil, err
		}
		if !rows.Next() {
			break
		}
		if err = rows.Scan(dest...); err != nil {
			return nil, err
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = writer.Flush(); err != nil {
		return nil, err
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	if buf.Len() > MaxImportFileBytes {
		return nil, nil
	}
	archive, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		return nil, err
	}
	var size uint64
	for _, file := range archive.File {
		size += file.UncompressedSize64
	}
	if size > unpackLimit {
		return nil, nil
	}
	return buf.Bytes(), nil
}
