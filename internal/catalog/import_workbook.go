package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/xuri/excelize/v2"
)

func importWorkbook(ctx context.Context, tx *sql.Tx, src io.Reader, schema string) ([]string, error) {
	book, err := excelize.OpenReader(src, excelize.Options{UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 8 << 20})
	if err != nil {
		return nil, fmt.Errorf("读取 XLSX 工作簿：%w", err)
	}
	defer book.Close()
	var sheets []string
	for _, name := range book.GetSheetList() {
		visible, err := book.GetSheetVisible(name)
		if err != nil {
			return nil, err
		}
		if !visible {
			continue
		}
		rows, err := book.Rows(name)
		if err != nil {
			return nil, err
		}
		imported, err := importSheet(ctx, tx, schema, name, rows)
		closeErr := rows.Close()
		if err != nil {
			return nil, fmt.Errorf("工作表 %q：%w", name, err)
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if imported {
			sheets = append(sheets, name)
		}
	}
	if len(sheets) == 0 {
		return nil, errors.New("工作簿没有可导入的可见工作表")
	}
	return sheets, nil
}

func importSheet(ctx context.Context, tx *sql.Tx, schema, name string, rows *excelize.Rows) (bool, error) {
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
		if empty {
			continue
		}
		if stmt == nil {
			width = len(cells)
			stmt, err = createImportTableIn(ctx, tx, schema, name, cells, " TEXT")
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
		for i, cell := range cells {
			values[i] = cell
		}
		if _, err := stmt.ExecContext(ctx, values...); err != nil {
			return false, err
		}
	}
	return stmt != nil, rows.Error()
}

// SyncWorkbook preserves the saved workbook when its new structure cannot be
// projected. In that case queries keep the last complete set of tables.
func SyncWorkbook(ctx context.Context, tx *sql.Tx, id string, data []byte) error {
	var previous string
	if err := tx.QueryRowContext(ctx, "SELECT SHEETS_ FROM main.SOURCE_WORKBOOK WHERE BOOK_=?", id).Scan(&previous); err != nil {
		return err
	}
	var owned []string
	if err := json.Unmarshal([]byte(previous), &owned); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT sync_sheets"); err != nil {
		return err
	}
	names, err := importWorkbook(ctx, tx, bytes.NewReader(data), "temp")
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
