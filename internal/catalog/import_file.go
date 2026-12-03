package catalog

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"datascope-server/internal/management"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

const MaxImportFileBytes = 20 << 20

var ImportFormats = []string{"csv", "tsv", "xlsx", "json", "jsonl", "ndjson", "jsonld", "sqlite"}

func SupportsImportFormat(format string) bool { return slices.Contains(ImportFormats, format) }

func WorkbookImportFormat(format string) bool {
	return format == "csv" || format == "tsv" || format == "xlsx"
}

// ImportFile materializes a private copy before exposing it through normal source registration.
func (c *Catalog) ImportFile(ctx context.Context, name, format string, src io.Reader) (*Database, error) {
	return c.importFiles(ctx, name, format, src, nil)
}

func (c *Catalog) ImportWorkbooks(ctx context.Context, name string, books []management.ImportedWorkbook) (*Database, error) {
	if len(books) == 0 || !management.WantsUploadWorkbook(ctx) {
		return nil, errors.New("需要登记工作簿")
	}
	return c.importFiles(ctx, name, "xlsx", nil, books)
}

func (c *Catalog) importFiles(ctx context.Context, name, format string, src io.Reader, books []management.ImportedWorkbook) (*Database, error) {
	if name == "" {
		return nil, errors.New("需要数据源名称")
	}
	if !SupportsImportFormat(format) {
		return nil, fmt.Errorf("支持的文件格式：%s", strings.Join(ImportFormats, ", "))
	}
	root, err := c.managedSQLiteDirectory()
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(root, "upload-*.sqlite")
	if err != nil {
		return nil, err
	}
	path := file.Name()
	keep := false
	defer func() {
		if !keep {
			os.Remove(path)
		}
	}()
	reader := bufio.NewReader(src)
	if format == "sqlite" {
		header, e := reader.Peek(16)
		if e != nil || !bytes.Equal(header, []byte("SQLite format 3\x00")) {
			file.Close()
			return nil, errors.New("无效的 SQLite 文件头")
		}
		_, err = io.Copy(file, reader)
	}
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	switch format {
	case "csv", "tsv":
		err = importDelimited(ctx, db, reader, format)
		var content []byte
		if err == nil && management.WantsUploadWorkbook(ctx) {
			content, err = delimitedWorkbook(ctx, db)
		}
		mapping := management.ImportSchema(ctx)
		if err == nil && len(mapping) > 0 {
			err = applyDelimitedSchema(ctx, db, mapping)
		}
		if err == nil && content != nil {
			if len(mapping) > 0 {
				ctx = management.WithImportedWorkbooks(ctx, path, []management.ImportedWorkbook{{Title: name, Content: content, Sheets: []string{mapping[0].Name}, Delimited: true, Schema: mapping}})
			} else {
				ctx = management.WithWorkbook(ctx, path, content, []string{"data"}, true)
			}
		}
	case "xlsx":
		if len(books) > 0 {
			var tx *sql.Tx
			tx, err = db.BeginTx(ctx, nil)
			if err == nil {
				for i := range books {
					books[i].Sheets, err = ImportNamedWorkbook(ctx, tx, "main", books[i])
					if err != nil {
						break
					}
				}
				if err == nil {
					err = tx.Commit()
				} else {
					tx.Rollback()
				}
				ctx = management.WithImportedWorkbooks(ctx, path, books)
			}
			break
		}
		var content []byte
		content, err = io.ReadAll(io.LimitReader(reader, MaxImportFileBytes+1))
		if err == nil && len(content) > MaxImportFileBytes {
			err = errors.New("文件不能超过 20 MiB")
		}
		if err == nil {
			var tx *sql.Tx
			tx, err = db.BeginTx(ctx, nil)
			if err == nil {
				defer tx.Rollback()
				var sheets []string
				sheets, err = importWorkbook(ctx, tx, bytes.NewReader(content), "main", "", false, nil, nil)
				if err == nil {
					err = tx.Commit()
					ctx = management.WithWorkbook(ctx, path, content, sheets, false)
				}
			}
		}
	case "json", "jsonl", "ndjson", "jsonld":
		err = importJSON(ctx, db, reader, format)
	case "sqlite":
		var check string
		err = db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&check)
		if err == nil && check != "ok" {
			err = errors.New("SQLite 文件完整性检查失败")
		}
	}
	closeErr = db.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	created, err := c.Create(ctx, Database{Name: name, Driver: "sqlite", Path: path}, "")
	keep = err == nil || errors.Is(err, management.ErrCommitPending)
	return created, err
}

func importDelimited(ctx context.Context, db *sql.DB, src *bufio.Reader, format string) error {
	if bom, _ := src.Peek(3); bytes.Equal(bom, []byte{0xef, 0xbb, 0xbf}) {
		src.Discard(3)
	}
	reader := csv.NewReader(src)
	if format == "tsv" {
		reader.Comma = '\t'
	}
	headers, err := reader.Read()
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("%s 文件缺少表头", strings.ToUpper(format))
	}
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := createImportTable(ctx, tx, "data", headers, " TEXT")
	if err != nil {
		return err
	}
	defer stmt.Close()
	values := make([]any, len(headers))
	for {
		record, e := reader.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		for i, v := range record {
			if !utf8.ValidString(v) {
				line, _ := reader.FieldPos(i)
				return fmt.Errorf("%s 第 %d 行不是有效的 UTF-8 文本", strings.ToUpper(format), line)
			}
			values[i] = v
		}
		if _, e = stmt.ExecContext(ctx, values...); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func quoteImportName(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// affinity is TEXT for delimited files and empty for typed SQLite values.
func createImportTable(ctx context.Context, tx *sql.Tx, name string, headers []string, affinity string) (*sql.Stmt, error) {
	return createImportTableIn(ctx, tx, "main", name, headers, affinity)
}

func createImportTableIn(ctx context.Context, tx *sql.Tx, schema, name string, headers []string, affinity string) (*sql.Stmt, error) {
	if len(headers) == 0 || len(headers) > 2000 {
		return nil, errors.New("表必须有 1 至 2000 列")
	}
	cols := make([]string, len(headers))
	seen := map[string]bool{}
	for i, h := range headers {
		h = strings.TrimSpace(h)
		key := strings.ToLower(h)
		if h == "" || !utf8.ValidString(h) || strings.ContainsRune(h, 0) || seen[key] {
			return nil, fmt.Errorf("第 %d 列的表头为空、重复或编码无效", i+1)
		}
		seen[key] = true
		cols[i] = quoteImportName(h) + affinity
	}
	table := quoteImportName(schema) + "." + quoteImportName(name)
	if _, err := tx.ExecContext(ctx, "CREATE TABLE "+table+" ("+strings.Join(cols, ",")+")"); err != nil {
		return nil, err
	}
	return tx.PrepareContext(ctx, "INSERT INTO "+table+" VALUES (?"+strings.Repeat(",?", len(cols)-1)+")")
}
