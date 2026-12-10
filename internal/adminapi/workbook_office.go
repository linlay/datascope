package adminapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"datascope-server/internal/audit"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"github.com/golang-jwt/jwt/v5"
	"github.com/xuri/excelize/v2"
)

const workbookServicePath = "/api/workbook-service/"
const sheetMime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

type workbookOffice struct {
	store                          *management.Store
	public, internal, callbackBase string
	secret                         []byte
	client                         *http.Client
}

func newWorkbookOffice(m *management.Store) *workbookOffice {
	raw := strings.TrimSpace(os.Getenv("DOCUMENTSERVER_PUBLIC_ORIGIN"))
	if raw == "" {
		return nil
	}
	office := &workbookOffice{store: m, public: hubOrigin(raw), client: &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	office.internal = office.public
	if v := os.Getenv("DOCUMENTSERVER_INTERNAL_ORIGIN"); v != "" {
		office.internal = hubOrigin(v)
	}
	base, err := url.Parse(strings.TrimRight(os.Getenv("DATASCOPE_OFFICE_CALLBACK_BASE_URL"), "/"))
	if err == nil && base.User == nil && base.Host != "" && (base.Scheme == "http" || base.Scheme == "https") && base.RawQuery == "" && base.Fragment == "" {
		office.callbackBase = base.String()
	}
	if secret := strings.TrimSpace(os.Getenv("ONLYOFFICE_JWT_SECRET")); secret != "" {
		office.secret = []byte(secret)
	} else if key, err := os.ReadFile(os.Getenv("ONLYOFFICE_JWT_SECRET_FILE")); err == nil {
		office.secret = bytes.TrimSpace(key)
	}
	return office
}

func (o *workbookOffice) ready() bool {
	return o.public != "" && o.internal != "" && o.callbackBase != "" && len(o.secret) > 0
}

type workbookInfo struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Updated    string `json:"updatedAt"`
	Revision   int64  `json:"revision"`
	Generation int64  `json:"-"`
}

func validWorkbook(data []byte) bool {
	book, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 8 << 20})
	if err != nil {
		return false
	}
	defer book.Close()
	return len(book.GetSheetList()) > 0
}

func (o *workbookOffice) personal(w http.ResponseWriter, r *http.Request, user management.User) {
	err := o.workbooks(w, r, user)
	if err == nil {
		return
	}
	var failure hubStatus
	switch {
	case errors.As(err, &failure):
		writeJSON(w, failure.code, map[string]string{"error": failure.text})
	case errors.Is(err, sql.ErrNoRows):
		writeJSON(w, 404, map[string]string{"error": "找不到文件"})
	default:
		writeJSON(w, 500, map[string]string{"error": "工作簿操作失败"})
	}
}

func (o *workbookOffice) workbooks(w http.ResponseWriter, r *http.Request, user management.User) error {
	ctx := r.Context()
	org, err := o.store.EnsurePersonal(ctx, user.ID)
	if err != nil {
		return err
	}
	tail := strings.TrimPrefix(r.URL.Path, personalFilesPath)
	if tail == "" {
		switch r.Method {
		case http.MethodGet:
			rows, err := o.store.DB.QueryContext(ctx, "SELECT ID_,TITLE_,UPDATED_,REVISION_ FROM PERSONAL_WORKBOOK WHERE ORG_=? AND ID_ NOT LIKE 'source-%' ORDER BY UPDATED_ DESC,ID_", org)
			if err != nil {
				return err
			}
			defer rows.Close()
			items := []workbookInfo{}
			for rows.Next() {
				var book workbookInfo
				if err := rows.Scan(&book.ID, &book.Title, &book.Updated, &book.Revision); err != nil {
					return err
				}
				items = append(items, book)
			}
			if err := rows.Err(); err != nil {
				return err
			}
			writeJSON(w, 200, map[string]any{"items": items})
			return nil
		case http.MethodPost, http.MethodPut:
			if r.Method == http.MethodPost && !o.ready() {
				return hubStatus{503, "在线编辑服务配置不完整"}
			}
			name := strings.TrimSpace(r.URL.Query().Get("name"))
			if len([]rune(name)) <= 5 || len([]rune(name)) > 160 || !strings.HasSuffix(strings.ToLower(name), ".xlsx") || strings.ContainsAny(name, "/\\\r\n\x00") {
				return hubStatus{400, "请提供有效的 .xlsx 文件名"}
			}
			var data []byte
			if r.Method == http.MethodPut {
				data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, catalog.MaxImportFileBytes))
				if err != nil {
					return hubStatus{400, "请选择不超过 20 MiB 的 .xlsx 文件"}
				}
				if !validWorkbook(data) {
					return hubStatus{400, "工作簿格式无效"}
				}
			} else {
				book := excelize.NewFile()
				defer book.Close()
				buf, err := book.WriteToBuffer()
				if err != nil {
					return err
				}
				data = buf.Bytes()
			}
			file := workbookInfo{ID: audit.ID(), Title: name[:len(name)-5], Updated: time.Now().UTC().Format(time.RFC3339Nano), Revision: 1}
			_, err = o.store.DB.ExecContext(ctx, "INSERT INTO PERSONAL_WORKBOOK(ID_,ORG_,TITLE_,UPDATED_,CONTENT_) VALUES(?,?,?,?,?)", file.ID, org, file.Title, file.Updated, data)
			if err != nil {
				return err
			}
			writeJSON(w, 201, struct {
				workbookInfo
				EditorConfigured bool `json:"editorConfigured"`
			}{file, o.ready()})
			return nil
		default:
			return hubStatus{405, "请求方式无效"}
		}
	}
	parts := strings.Split(strings.TrimPrefix(tail, "/"), "/")
	if len(parts) != 2 {
		return hubStatus{404, "找不到文件"}
	}
	var file workbookInfo
	err = o.store.DB.QueryRowContext(ctx, "SELECT ID_,TITLE_,UPDATED_,REVISION_,GENERATION_ FROM PERSONAL_WORKBOOK WHERE ID_=? AND ORG_=? AND ID_ NOT LIKE 'source-%'", parts[0], org).Scan(&file.ID, &file.Title, &file.Updated, &file.Revision, &file.Generation)
	if err != nil {
		return err
	}
	switch {
	case parts[1] == "open" && r.Method == http.MethodGet:
		writeJSON(w, 200, file)
	case parts[1] == "download" && r.Method == http.MethodGet:
		var data []byte
		if err := o.store.DB.QueryRowContext(ctx, "SELECT CONTENT_ FROM PERSONAL_WORKBOOK WHERE ID_=? AND ORG_=?", file.ID, org).Scan(&data); err != nil {
			return err
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Title + ".xlsx"}))
		w.Header().Set("Content-Type", sheetMime)
		_, err = w.Write(data)
	case parts[1] == "editor-config" && r.Method == http.MethodPost:
		if !o.ready() {
			return hubStatus{503, "在线编辑服务配置不完整"}
		}
		return o.editor(w, file, user, r.URL.Query().Get("lang"))
	default:
		return hubStatus{404, "找不到文件"}
	}
	return err
}

func (o *workbookOffice) signature(path, expiry string) string {
	mac := hmac.New(sha256.New, o.secret)
	mac.Write([]byte("datascope-workbook\n" + path + "\n" + expiry))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (o *workbookOffice) serviceURL(path string, ttl time.Duration) string {
	expiry := strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	return o.callbackBase + path + "?expires=" + expiry + "&sig=" + o.signature(path, expiry)
}

func (o *workbookOffice) editor(w http.ResponseWriter, file workbookInfo, user management.User, language string) error {
	lang := "zh"
	if language == "en" {
		lang = "en"
	}
	generation := strconv.FormatInt(file.Generation, 10)
	base := workbookServicePath + file.ID + "/" + generation + "/"
	title := file.Title
	if !strings.HasSuffix(strings.ToLower(title), ".xlsx") {
		title += ".xlsx"
	}
	displayName := strings.TrimSpace(user.Name)
	if displayName == "" {
		displayName = user.Username
	}
	config := jwt.MapClaims{
		"documentType": "cell", "type": "desktop", "height": "100%", "width": "100%",
		"document": map[string]any{
			"title": title, "fileType": "xlsx", "key": file.ID + "-" + generation,
			"url":         o.serviceURL(base+"file", 30*time.Minute),
			"permissions": map[string]bool{"edit": true, "download": true},
		},
		"editorConfig": map[string]any{
			"lang":          lang,
			"mode":          "edit",
			"callbackUrl":   o.serviceURL(base+"save", 7*24*time.Hour),
			"user":          map[string]string{"id": strconv.FormatInt(user.ID, 10), "name": displayName},
			"customization": map[string]bool{"forcesave": true},
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, config).SignedString(o.secret)
	if err != nil {
		return err
	}
	config["token"] = token
	config["sessionId"] = audit.ID()
	config["documentServerApiUrl"] = o.public + "/web-apps/apps/api/documents/api.js"
	writeJSON(w, 200, config)
	return nil
}
