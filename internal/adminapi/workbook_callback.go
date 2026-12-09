package adminapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"datascope-server/internal/catalog"
	"github.com/golang-jwt/jwt/v5"
)

type officeCallback struct {
	Key    string `json:"key"`
	Status int    `json:"status"`
	URL    string `json:"url"`
	Token  string `json:"token"`
}

func (o *workbookOffice) authenticatedCallback(r *http.Request, key string) (officeCallback, bool) {
	var body officeCallback
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body) != nil || body.Key != key {
		return body, false
	}
	raw := body.Token
	if raw == "" {
		raw = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	token, err := jwt.Parse(raw, func(*jwt.Token) (any, error) { return o.secret, nil }, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !token.Valid {
		return body, false
	}
	claims := token.Claims.(jwt.MapClaims)
	if nested, ok := claims["payload"].(map[string]any); ok {
		claims = nested
	}
	status, ok := claims["status"].(float64)
	if !ok || status != float64(body.Status) || claims["key"] != body.Key {
		return body, false
	}
	if body.Status == 2 || body.Status == 6 {
		return body, body.URL != "" && claims["url"] == body.URL
	}
	return body, true
}

func (o *workbookOffice) service(w http.ResponseWriter, r *http.Request) {
	reply := func(status int) {
		value := 1
		if status == 200 {
			value = 0
		}
		writeJSON(w, status, map[string]int{"error": value})
	}
	exp := r.URL.Query().Get("expires")
	expires, err := strconv.ParseInt(exp, 10, 64)
	if !o.ready() || err != nil || expires <= time.Now().Unix() || !hmac.Equal([]byte(r.URL.Query().Get("sig")), []byte(o.signature(r.URL.Path, exp))) {
		reply(403)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, workbookServicePath), "/")
	if len(parts) != 3 {
		reply(404)
		return
	}
	id := parts[0]
	generation, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || generation < 1 {
		reply(400)
		return
	}
	ctx := r.Context()
	if strings.HasPrefix(id, "source-") {
		var active bool
		err = o.store.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM SOURCE_WORKBOOK S JOIN SOURCE_REGISTRY R ON S.SOURCE_=R.DATABASE_ID_ WHERE S.BOOK_=? AND R.STATE_='ACTIVE')", id).Scan(&active)
		if err != nil || !active {
			reply(404)
			return
		}
	}
	if parts[2] == "file" && r.Method == http.MethodGet {
		var data []byte
		var tables, prefix, mapping string
		err = o.store.DB.QueryRowContext(ctx, `SELECT B.CONTENT_, COALESCE(S.SHEETS_,''), COALESCE(S.PREFIX_,''), COALESCE(S.IMPORT_SCHEMA_,'[]')
            FROM PERSONAL_WORKBOOK B LEFT JOIN SOURCE_WORKBOOK S ON S.BOOK_=B.ID_ WHERE B.ID_=? AND B.GENERATION_=?`, id, generation).Scan(&data, &tables, &prefix, &mapping)
		if err != nil {
			reply(404)
			return
		}
		if strings.HasPrefix(id, "source-") {
			var linked []string
			linked, err = catalog.WorkbookSheetNames(tables, prefix, mapping)
			if err == nil {
				data, err = editorWorkbook(data, o.signature("protected-editor/"+id, "v1"), linked...)
			}
			if err != nil {
				reply(500)
				return
			}
		}
		if strings.HasPrefix(id, "source-") && !o.markEditor(ctx, id, generation) {
			reply(409)
			return
		}
		w.Header().Set("Content-Type", sheetMime)
		w.Write(data)
		return
	}
	if parts[2] != "save" || r.Method != http.MethodPost {
		reply(405)
		return
	}
	cb, ok := o.authenticatedCallback(r, id+"-"+parts[1])
	if !ok {
		reply(403)
		return
	}
	switch cb.Status {
	case 1:
		if strings.HasPrefix(id, "source-") && !o.markEditor(ctx, id, generation) {
			reply(409)
			return
		}
		reply(200)
	case 4:
		// No changes remain in the editor. The next open must get a fresh cache key.
		err = o.closeUnchanged(ctx, id, generation)
		if err != nil {
			reply(500)
			return
		}
		reply(200)
	case 2, 6:
		if err := o.save(ctx, id, generation, cb); err != nil {
			reply(502)
			return
		}
		reply(200)
	default:
		reply(400)
	}
}

func (o *workbookOffice) closeUnchanged(ctx context.Context, id string, generation int64) error {
	tx, err := o.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE PERSONAL_WORKBOOK SET GENERATION_=GENERATION_+1 WHERE ID_=? AND GENERATION_=?", id, generation)
	if err != nil {
		return err
	}
	changed, err := res.RowsAffected()
	if err != nil || changed == 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM WORKBOOK_SAVE_EVENT WHERE BOOK_=?", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (o *workbookOffice) result(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" || !strings.HasPrefix(u.Path, "/cache/files/") || strings.Contains(u.Path, "..") {
		return nil, errors.New("invalid result URL")
	}
	origin := u.Scheme + "://" + u.Host
	if origin != o.public && origin != o.internal {
		return nil, errors.New("unexpected result origin")
	}
	internal, _ := url.Parse(o.internal)
	u.Scheme = internal.Scheme
	u.Host = internal.Host
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := o.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("result unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, catalog.MaxImportFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > catalog.MaxImportFileBytes || !validWorkbook(data) {
		return nil, errors.New("invalid saved workbook")
	}
	return data, nil
}

func (o *workbookOffice) save(ctx context.Context, id string, generation int64, cb officeCallback) error {
	digest := sha256.Sum256([]byte(cb.Key + "\n" + strconv.Itoa(cb.Status) + "\n" + cb.URL))
	event := hex.EncodeToString(digest[:])
	var active bool
	err := o.store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM PERSONAL_WORKBOOK WHERE ID_=? AND GENERATION_=?)
 AND NOT EXISTS(SELECT 1 FROM main.WORKBOOK_SAVE_EVENT WHERE BOOK_=? AND EVENT_=?)`, id, generation, id, event).Scan(&active)
	if err != nil || !active {
		return err
	}
	data, err := o.result(ctx, cb.URL)
	if err != nil {
		return err
	}
	db := o.store.DB
	linked := strings.HasPrefix(id, "source-")
	if linked {
		// Keep attachments private to this save and discard them with the connection.
		var path string
		err = db.QueryRowContext(ctx, "SELECT PATH_ FROM SOURCE_WORKBOOK WHERE BOOK_=?", id).Scan(&path)
		if err != nil {
			return err
		}
		db, err = catalog.OpenWorkbookProjection(ctx, o.store.Path, path)
		if err != nil {
			return err
		}
		defer db.Close()
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current int64
	if err = tx.QueryRowContext(ctx, "SELECT GENERATION_ FROM PERSONAL_WORKBOOK WHERE ID_=?", id).Scan(&current); errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || current != generation {
		return err
	}
	if linked {
		if _, err := tx.ExecContext(ctx, "SAVEPOINT workbook_edit"); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO WORKBOOK_SAVE_EVENT VALUES(?,?)", id, event)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if linked {
		data, err = restorePendingSheets(ctx, tx, id, data)
		if err != nil {
			return err
		}
		if err = catalog.SyncWorkbook(ctx, tx, id, data); err != nil {
			if !errors.Is(err, catalog.ErrSheetStructure) {
				return err
			}
			rejection := err
			// Publish only the rejection, keeping the last saved bytes, projection and revision.
			if _, err = tx.ExecContext(ctx, "ROLLBACK TO workbook_edit"); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE SOURCE_WORKBOOK SET SYNC_ERROR_=? WHERE BOOK_=?", rejection.Error(), id); err != nil {
				return err
			}
			if cb.Status == 2 {
				// A final callback ended this editing session; reopen from the last accepted file.
				if _, err = tx.ExecContext(ctx, "UPDATE PERSONAL_WORKBOOK SET GENERATION_=GENERATION_+1 WHERE ID_=?", id); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "DELETE FROM WORKBOOK_SAVE_EVENT WHERE BOOK_=?", id); err != nil {
					return err
				}
			}
			if err = tx.Commit(); err != nil {
				return err
			}
			return rejection
		}
	}
	next := generation
	if cb.Status == 2 {
		next++
		if _, err = tx.ExecContext(ctx, "DELETE FROM main.WORKBOOK_SAVE_EVENT WHERE BOOK_=?", id); err != nil {
			return err
		}
	}
	err = catalog.SaveWorkbookContent(ctx, tx, id, data, next)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Final callbacks retire the generation. An abandoned lease expires after
// the signed editor callback's maximum lifetime.
func (o *workbookOffice) markEditor(ctx context.Context, id string, generation int64) bool {
	res, err := o.store.DB.ExecContext(ctx, `INSERT INTO WORKBOOK_EDITOR_LEASE(BOOK_,GENERATION_,EXPIRES_)
 SELECT ID_,GENERATION_,? FROM PERSONAL_WORKBOOK WHERE ID_=? AND GENERATION_=?
 ON CONFLICT(BOOK_) DO UPDATE SET GENERATION_=excluded.GENERATION_, EXPIRES_=excluded.EXPIRES_`, time.Now().Add(7*24*time.Hour).Unix(), id, generation)
	if err != nil {
		return false
	}
	n, err := res.RowsAffected()
	return err == nil && n == 1
}
