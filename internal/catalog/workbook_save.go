package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"datascope-server/internal/management"
	"github.com/xuri/excelize/v2"
)

func SaveWorkbookContent(ctx context.Context, tx *sql.Tx, id string, data []byte, next int64) error {
	_, err := tx.ExecContext(ctx, "UPDATE main.PERSONAL_WORKBOOK SET CONTENT_=?,REVISION_=REVISION_+1,GENERATION_=?,UPDATED_=? WHERE ID_=?", data, next, time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}

func OpenWorkbookProjection(ctx context.Context, storePath, path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: storePath, RawQuery: "mode=rw&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	target := (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw"}).String()
	if _, err = db.ExecContext(ctx, "ATTACH DATABASE ? AS projection", target); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func UpdateWorkbookStorage(ctx context.Context, tx *sql.Tx, source string) error {
	var size, count int64
	if err := tx.QueryRowContext(ctx, "PRAGMA projection.page_size").Scan(&size); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA projection.page_count").Scan(&count); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE main.ORG_REGISTRATION SET BYTES_=?+(SELECT SUM(length(B.CONTENT_)) FROM main.PERSONAL_WORKBOOK B JOIN main.SOURCE_WORKBOOK S ON B.ID_=S.BOOK_ WHERE S.SOURCE_=?) WHERE SOURCE_=?`, size*count, source, source)
	if err != nil {
		return err
	}
	for _, limit := range []struct {
		column, key string
		fallback    int
	}{{"ORG_", "DATASCOPE_ORG_SOURCE_LIMIT", 100}, {"CREATOR_", "DATASCOPE_USER_SOURCE_LIMIT", 50}} {
		_, capacity, err := management.RegistrationLimits(limit.key, limit.fallback)
		if err != nil {
			return err
		}
		var stored int64
		query := fmt.Sprintf("SELECT COALESCE(SUM(BYTES_),0) FROM main.ORG_REGISTRATION WHERE %[1]s=(SELECT %[1]s FROM main.ORG_REGISTRATION WHERE SOURCE_=?)", limit.column)
		if err = tx.QueryRowContext(ctx, query, source).Scan(&stored); err != nil {
			return err
		}
		if stored > capacity {
			return errors.New("登记文件累计容量已达上限")
		}
	}
	return nil
}

func WorkbookHeader(book *excelize.File, name string) (int, int, error) {
	rows, err := book.Rows(name)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for line := 1; rows.Next(); line++ {
		cells, err := rows.Columns()
		if err != nil {
			return 0, 0, err
		}
		for _, cell := range cells {
			if strings.TrimSpace(cell) != "" {
				return line, len(cells), nil
			}
		}
	}
	return 0, 0, rows.Error()
}
