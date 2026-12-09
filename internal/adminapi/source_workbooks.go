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

func readWorkbookUploads(w http.ResponseWriter, r *http.Request, allowJSON ...bool) ([]management.ImportedWorkbook, error) {
	r.Body = http.MaxBytesReader(w, r.Body, (80<<20)+(1<<20))
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	var books []management.ImportedWorkbook
	var mappings [][]management.ImportTable
	hasMapping := false
	total := 0
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if part.FormName() == "schema" && part.FileName() == "" {
			if hasMapping {
				return nil, errors.New("重复的导入映射")
			}
			hasMapping = true
			data, e := io.ReadAll(io.LimitReader(part, (1<<20)+1))
			if e != nil {
				return nil, e
			}
			if len(data) > 1<<20 {
				return nil, errors.New("导入映射超过大小限制")
			}
			if e = json.Unmarshal(data, &mappings); e != nil {
				return nil, errors.New("导入映射格式无效")
			}
			continue
		}
		title := part.FileName()
		ext := filepath.Ext(title)
		stem := strings.TrimSpace(strings.TrimSuffix(title, ext))
		format := strings.ToLower(strings.TrimPrefix(ext, "."))
		jsonFile := len(allowJSON) > 0 && allowJSON[0] && (format == "json" || format == "jsonl" || format == "ndjson" || format == "jsonld")
		draft := part.FormName() == "worksheet_tsv" && format == "xlsx" && r.Method == http.MethodPost
		if (!draft && part.FormName() != "files") || (!catalog.WorkbookImportFormat(format) && !jsonFile) || stem == "" {
			return nil, errors.New("请选择 XLSX、CSV 或 TSV 文件")
		}
		data, err := io.ReadAll(io.LimitReader(part, catalog.MaxImportFileBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > catalog.MaxImportFileBytes {
			return nil, errors.New("文件不能超过 20 MiB")
		}
		if draft {
			data, err = catalog.NormalizeDelimitedWorkbook(r.Context(), data, "tsv")
			if err != nil {
				return nil, err
			}
		}
		total += len(data)
		if total > 80<<20 || len(books) >= 32 {
			return nil, errors.New("每批最多 32 个工作簿，共 80 MiB")
		}
		delimited := format == "csv" || format == "tsv"

		books = append(books, management.ImportedWorkbook{Format: format, Title: title, Prefix: stem + "__", Content: data, Delimited: delimited})
	}
	if len(books) == 0 {
		return nil, errors.New("请选择文件")
	}
	for _, b := range books {
		if !catalog.WorkbookImportFormat(b.Format) && len(books) != 1 {
			return nil, errors.New("多选仅支持 XLSX、CSV、TSV")
		}
	}
	for i := range books {
		b := &books[i]
		if b.Delimited {
			if len(books) == 1 && len(allowJSON) > 0 && allowJSON[0] {
				b.Raw = true
				continue
			}
			b.Content, err = catalog.NormalizeDelimitedWorkbook(r.Context(), b.Content, b.Format)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", b.Title, err)
			}
		}
	}
	if hasMapping {
		if len(mappings) != len(books) {
			return nil, errors.New("导入映射与文件数量不一致")
		}
		for i := range books {
			if len(mappings[i]) == 0 {
				return nil, errors.New("缺少导入映射")
			}
			books[i].Schema = mappings[i]
		}
	}
	return books, nil
}

type sourceBook struct {
	Prefix    string                   `json:"prefix"`
	ID        string                   `json:"id,omitempty"`
	Title     string                   `json:"title"`
	Sheets    []string                 `json:"tables"`
	Revision  int64                    `json:"revision,omitempty"`
	SyncedAt  string                   `json:"synced_at,omitempty"`
	SyncError string                   `json:"sync_error,omitempty"`
	Schema    []management.ImportTable `json:"schema,omitempty"`
}

func previewWorkbooks(ctx context.Context, w http.ResponseWriter, books []management.ImportedWorkbook, used ...map[string]bool) {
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
	namesUsed := map[string]bool{}
	if len(used) > 0 {
		namesUsed = used[0]
	}
	var result []sourceBook
	for _, book := range books {
		if book.Raw || !catalog.WorkbookImportFormat(book.Format) && book.Format != "" {
			mapping, err := catalog.PreviewStructuredImport(ctx, book.Content, book.Format)
			if err != nil {
				platformError(w, err)
				return
			}
			writeJSON(w, 200, []sourceBook{{Title: book.Title, Sheets: []string{"data"}, Schema: mapping}})
			return
		}
		names, err := catalog.ImportNamedWorkbook(ctx, tx, "main", book)
		if err != nil {
			platformError(w, err)
			return
		}
		mapping, err := catalog.DefaultImportSchema(ctx, tx, "main", names, namesUsed)
		if err != nil {
			platformError(w, err)
			return
		}
		result = append(result, sourceBook{Title: book.Title, Prefix: book.Prefix, Sheets: names, Schema: mapping})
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
		rows, err := m.DB.QueryContext(ctx, `SELECT B.ID_,B.TITLE_,S.SHEETS_,B.REVISION_,S.SYNC_ERROR_,S.PREFIX_,COALESCE(T.synced_at,'') FROM main.SOURCE_WORKBOOK S JOIN main.PERSONAL_WORKBOOK B ON S.BOOK_=B.ID_ JOIN main.SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ LEFT JOIN main.workbook_sync_time T ON T.book=B.ID_ WHERE S.SOURCE_=? AND R.STATE_='ACTIVE' ORDER BY S.rowid`, source)
		if err != nil {
			platformError(w, err)
			return
		}
		defer rows.Close()
		result := []sourceBook{}
		for rows.Next() {
			var b sourceBook
			var sheets string
			if err = rows.Scan(&b.ID, &b.Title, &sheets, &b.Revision, &b.SyncError, &b.Prefix, &b.SyncedAt); err == nil {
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
	addSheet := r.Method == http.MethodPost && strings.HasSuffix(suffix, "/sheets") && strings.Count(suffix, "/") == 2
	if !(addSheet || r.Method == "POST" && suffix == "" || r.Method == "PUT" && len(suffix) > 1 && strings.Count(suffix, "/") == 1) {
		http.NotFound(w, r)
		return
	}
	if err := guard.Require(ctx, m, source, "config.write"); err != nil {
		platformError(w, err)
		return
	}
	if addSheet {
		var input struct {
			Name string `json:"name"`
		}
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input)
		if err == nil {
			err = appendAuxiliarySheet(ctx, m, source, strings.TrimSuffix(strings.TrimPrefix(suffix, "/"), "/sheets"), strings.TrimSpace(input.Name))
		}
		if err != nil {
			platformError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]bool{"saved": true})
		return
	}
	books, err := readWorkbookUploads(w, r)
	if err == nil && r.URL.Query().Get("preview") == "1" && r.Method == "POST" {
		var path string
		err = m.DB.QueryRowContext(ctx, "SELECT S.PATH_ FROM main.SOURCE_WORKBOOK S JOIN main.SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ WHERE S.SOURCE_=? AND R.STATE_='ACTIVE' LIMIT 1", source).Scan(&path)
		if err != nil {
			platformError(w, err)
			return
		}
		db, e := sql.Open("sqlite", path)
		if e != nil {
			platformError(w, e)
			return
		}
		defer db.Close()
		rows, e := db.QueryContext(ctx, "SELECT lower(name) FROM sqlite_master WHERE type IN ('table','view')")
		if e != nil {
			platformError(w, e)
			return
		}
		used := map[string]bool{}
		for rows.Next() {
			var name string
			if e = rows.Scan(&name); e != nil {
				rows.Close()
				platformError(w, e)
				return
			}
			used[name] = true
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			platformError(w, e)
			return
		}
		previewWorkbooks(ctx, w, books, used)
		return
	}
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
