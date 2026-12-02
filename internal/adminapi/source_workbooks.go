package adminapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"datascope-server/internal/audit"
	"datascope-server/internal/catalog"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
)

func readWorkbookUploads(w http.ResponseWriter, r *http.Request) ([]management.ImportedWorkbook, error) {
	r.Body = http.MaxBytesReader(w, r.Body, (80<<20)+(1<<20))
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	var books []management.ImportedWorkbook
	total := 0
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		title := part.FileName()
		ext := filepath.Ext(title)
		stem := strings.TrimSpace(strings.TrimSuffix(title, ext))
		format := strings.ToLower(strings.TrimPrefix(ext, "."))
		if part.FormName() != "files" || !catalog.WorkbookImportFormat(format) || stem == "" {
			return nil, errors.New("请选择 XLSX、CSV 或 TSV 文件")
		}
		data, err := io.ReadAll(io.LimitReader(part, catalog.MaxImportFileBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > catalog.MaxImportFileBytes {
			return nil, errors.New("文件不能超过 20 MiB")
		}
		total += len(data)
		if total > 80<<20 || len(books) >= 32 {
			return nil, errors.New("每批最多 32 个工作簿，共 80 MiB")
		}
		delimited := format != "xlsx"
		if delimited {
			data, err = catalog.NormalizeDelimitedWorkbook(r.Context(), data, format)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", title, err)
			}
		}
		books = append(books, management.ImportedWorkbook{Title: title, Prefix: stem + "__", Content: data, Delimited: delimited})
	}
	if len(books) == 0 {
		return nil, errors.New("请选择文件")
	}
	return books, nil
}

type sourceBook struct {
	Prefix    string   `json:"prefix"`
	ID        string   `json:"id,omitempty"`
	Title     string   `json:"title"`
	Sheets    []string `json:"tables"`
	Revision  int64    `json:"revision,omitempty"`
	SyncError string   `json:"sync_error,omitempty"`
}

func previewWorkbooks(ctx context.Context, w http.ResponseWriter, books []management.ImportedWorkbook) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		platformError(w, err)
		return
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		platformError(w, err)
		return
	}
	defer tx.Rollback()
	var result []sourceBook
	for _, book := range books {
		names, err := catalog.ImportNamedWorkbook(ctx, tx, "main", book)
		if err != nil {
			platformError(w, err)
			return
		}
		result = append(result, sourceBook{Title: book.Title, Prefix: book.Prefix, Sheets: names})
	}
	writeJSON(w, 200, result)
}

func handleSourceWorkbooks(w http.ResponseWriter, r *http.Request, m *management.Store, source, suffix string) {
	ctx := r.Context()
	if err := guard.Require(ctx, m, source, "raw_query"); err != nil {
		platformError(w, err)
		return
	}
	if r.Method == "GET" && suffix == "" {
		rows, err := m.DB.QueryContext(ctx, `SELECT B.ID_,B.TITLE_,S.SHEETS_,B.REVISION_,S.SYNC_ERROR_,S.PREFIX_ FROM main.SOURCE_WORKBOOK S JOIN main.PERSONAL_WORKBOOK B ON S.BOOK_=B.ID_ JOIN main.SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ WHERE S.SOURCE_=? AND R.STATE_='ACTIVE' ORDER BY S.rowid`, source)
		if err != nil {
			platformError(w, err)
			return
		}
		defer rows.Close()
		result := []sourceBook{}
		for rows.Next() {
			var b sourceBook
			var sheets string
			if err = rows.Scan(&b.ID, &b.Title, &sheets, &b.Revision, &b.SyncError, &b.Prefix); err == nil {
				err = json.Unmarshal([]byte(sheets), &b.Sheets)
			}
			if err != nil {
				platformError(w, err)
				return
			}
			result = append(result, b)
		}
		if err = rows.Err(); err != nil {
			platformError(w, err)
			return
		}
		writeJSON(w, 200, result)
		return
	}
	if !(r.Method == "POST" && suffix == "" || r.Method == "PUT" && len(suffix) > 1 && strings.Count(suffix, "/") == 1) {
		http.NotFound(w, r)
		return
	}
	if err := guard.Require(ctx, m, source, "config.write"); err != nil {
		platformError(w, err)
		return
	}
	books, err := readWorkbookUploads(w, r)
	if err == nil {
		err = changeWorkbooks(ctx, m, source, strings.TrimPrefix(suffix, "/"), books)
	}
	if err != nil {
		platformError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"saved": true})
}

func changeWorkbooks(ctx context.Context, m *management.Store, source, id string, books []management.ImportedWorkbook) error {
	var path, org string
	const lookup = `SELECT S.PATH_,O.ORG_ FROM main.SOURCE_WORKBOOK S JOIN main.ORG_SOURCE O ON O.SOURCE_=S.SOURCE_ JOIN main.SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ WHERE S.SOURCE_=? AND R.STATE_='ACTIVE' AND (?='' OR S.BOOK_=?) LIMIT 1`
	if err := m.DB.QueryRowContext(ctx, lookup, source, id, id).Scan(&path, &org); err != nil {
		return err
	}
	db, err := openWorkbookProjection(ctx, m.Path, path)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, lookup, source, id, id).Scan(&path, &org); err != nil {
		return err
	}
	if id != "" {
		if len(books) != 1 {
			return errors.New("请选择一个替换工作簿")
		}
		data, err := catalog.SyncUploadedWorkbook(ctx, tx, id, books[0])
		if err != nil {
			return err
		}
		var problem string
		if err = tx.QueryRowContext(ctx, "SELECT SYNC_ERROR_ FROM main.SOURCE_WORKBOOK WHERE BOOK_=?", id).Scan(&problem); err != nil {
			return err
		}
		if problem != "" {
			return errors.New(problem)
		}
		if _, err = tx.ExecContext(ctx, "UPDATE main.PERSONAL_WORKBOOK SET CONTENT_=?,REVISION_=REVISION_+1,GENERATION_=GENERATION_+1,UPDATED_=CURRENT_TIMESTAMP WHERE ID_=?", data, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM main.WORKBOOK_SAVE_EVENT WHERE BOOK_=?", id); err != nil {
			return err
		}
	} else {
		for _, b := range books {
			b.Sheets, err = catalog.ImportNamedWorkbook(ctx, tx, "projection", b)
			if err != nil {
				return err
			}
			if err = management.InsertSourceWorkbook(ctx, tx, source, org, "source-"+audit.ID(), path, b); err != nil {
				return err
			}
		}
	}
	if err = updateWorkbookStorage(ctx, tx, source); err != nil {
		return err
	}
	return tx.Commit()
}

func updateWorkbookStorage(ctx context.Context, tx *sql.Tx, source string) error {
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
