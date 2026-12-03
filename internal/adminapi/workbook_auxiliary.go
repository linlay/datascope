package adminapi

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"

	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"github.com/xuri/excelize/v2"
)

// Sheet requests share the editor generation's event lifetime. A concurrent
// force-save or final save may still contain the workbook from before the append.
const auxiliaryEventPrefix = "add-sheet:"

func appendAuxiliarySheet(ctx context.Context, store *management.Store, source, id, name string) error {
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var data []byte
	err = tx.QueryRowContext(ctx, `SELECT B.CONTENT_ FROM PERSONAL_WORKBOOK B JOIN SOURCE_WORKBOOK S ON S.BOOK_=B.ID_
        JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ WHERE S.SOURCE_=? AND B.ID_=? AND R.STATE_='ACTIVE'`, source, id).Scan(&data)
	if err != nil {
		return err
	}
	data, err = appendSheets(data, []string{name}, false)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE PERSONAL_WORKBOOK SET CONTENT_=?,REVISION_=REVISION_+1,UPDATED_=CURRENT_TIMESTAMP WHERE ID_=?", data, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO WORKBOOK_SAVE_EVENT VALUES(?,?)", id, auxiliaryEventPrefix+name); err != nil {
		return err
	}
	return tx.Commit()
}

func restorePendingSheets(ctx context.Context, tx *sql.Tx, id string, data []byte) ([]byte, error) {
	rows, err := tx.QueryContext(ctx, "SELECT EVENT_ FROM WORKBOOK_SAVE_EVENT WHERE BOOK_=? AND EVENT_ LIKE ? ORDER BY rowid", id, auxiliaryEventPrefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var event string
		if err := rows.Scan(&event); err != nil {
			return nil, err
		}
		names = append(names, strings.TrimPrefix(event, auxiliaryEventPrefix))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return data, nil
	}
	return appendSheets(data, names, true)
}

func appendSheets(data []byte, names []string, allowExisting bool) ([]byte, error) {
	book, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 8 << 20})
	if err != nil {
		return nil, err
	}
	defer book.Close()
	changed := false
	for _, name := range names {
		index, err := book.GetSheetIndex(name)
		if err != nil {
			return nil, err
		}
		if index >= 0 {
			if allowExisting {
				continue
			}
			return nil, errors.New("工作表名称已存在")
		}
		if _, err = book.NewSheet(name); err != nil {
			return nil, err
		}
		changed = true
	}
	if !changed {
		return data, nil
	}
	buffer, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	if buffer.Len() > catalog.MaxImportFileBytes {
		return nil, errors.New("工作簿超过大小限制")
	}
	return buffer.Bytes(), nil
}
