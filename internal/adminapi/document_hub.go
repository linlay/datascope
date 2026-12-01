package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
)

const personalFilesPath = "/api/personal-files"

var hubDocumentID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type documentHub struct {
	base, public string
	client       *http.Client
}

func hubOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}
func newDocumentHub() *documentHub {
	raw := os.Getenv("DOCUMENT_HUB_BASE_URL")
	if raw == "" && os.Getenv("DOCUMENT_HUB_ENABLED") == "true" {
		raw = "https://document.gtjaqh.net"
	}
	base := hubOrigin(raw)
	public := base
	if v := os.Getenv("DOCUMENT_HUB_PUBLIC_ORIGIN"); v != "" {
		public = hubOrigin(v)
	}
	if os.Getenv("DOCUMENT_HUB_ENABLED") == "false" {
		base = ""
	}
	return &documentHub{base: base, public: public, client: &http.Client{Timeout: 120 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (h *documentHub) enabled() bool { return h.base != "" && h.public != "" }

type hubFile struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	FileType string `json:"fileType"`
	Updated  string `json:"updatedAt"`
	Version  string `json:"currentVersionId"`
}
type hubStatus struct {
	code int
	text string
}

func (e hubStatus) Error() string { return e.text }

func (h *documentHub) call(ctx context.Context, token, method, path, ct string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, h.base+"/api/v1/"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, hubStatus{502, "无法连接 document-hub"}
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		var msg struct{ Error struct{ Message string } }
		_ = json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&msg)
		status := resp.StatusCode
		if status == 401 {
			return nil, hubStatus{403, "文档中心未接受当前登录凭据，请重新统一登录或联系管理员检查令牌配置"}
		}
		if status < 400 || status >= 500 {
			status = 502
		}
		if msg.Error.Message == "" {
			msg.Error.Message = "文档服务请求失败"
		}
		return nil, hubStatus{status, msg.Error.Message}
	}
	return resp, nil
}
func (h *documentHub) readJSON(ctx context.Context, token, method, path, ct string, body io.Reader, out any) error {
	resp, err := h.call(ctx, token, method, path, ct, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}
func (h *documentHub) serve(w http.ResponseWriter, r *http.Request, user management.User, m *management.Store, token string) {
	if !h.enabled() {
		writeJSON(w, 503, map[string]string{"error": "尚未配置 document-hub 文档服务"})
		return
	}
	if token == "" {
		writeJSON(w, 403, map[string]string{"error": "请通过统一登录重新登录 DataScope 以访问我的文件", "portal": h.public})
		return
	}
	ctx := r.Context()
	var me struct {
		Anonymous bool
		User      struct{ Issuer, Subject, Username string }
	}
	err := h.readJSON(ctx, token, "GET", "me", "", nil, &me)
	if err == nil {
		matched := me.User.Username == user.Username
		if user.Source == "enterprise" {
			policy, e := m.ResolveAuth(ctx, "API", "platform")
			matched = false
			if e == nil && policy.Provider.Type == "ENTERPRISE_OAUTH" && me.User.Issuer == policy.Provider.Issuer {
				principal, e := m.PlatformIdentity(ctx, policy, management.BusinessAccount{ExternalSubject: me.User.Subject})
				matched = e == nil && principal.ID == user.ID
			}
		} else if user.Source == "oidc" {
			var issuer, subject string
			err = m.DB.QueryRowContext(ctx, "SELECT ISSUER_,SUBJECT_ FROM OIDC_ACCOUNT WHERE USER_ID_=? AND ISSUER_=? AND SUBJECT_=?", user.ID, me.User.Issuer, me.User.Subject).Scan(&issuer, &subject)
			matched = err == nil
		}
		if me.Anonymous || me.User.Subject == "" || !matched {
			err = hubStatus{403, "文档中心身份与当前平台账号不一致"}
		}
	}
	if err == nil {
		err = h.files(w, r, token)
	}
	if err != nil {
		var failure hubStatus
		if !errors.As(err, &failure) {
			failure = hubStatus{502, "文档服务返回无效响应"}
		}
		writeJSON(w, failure.code, map[string]string{"error": failure.text, "portal": h.public})
	}
}
func (h *documentHub) files(w http.ResponseWriter, r *http.Request, token string) error {
	ctx := r.Context()
	tail := strings.TrimPrefix(r.URL.Path, personalFilesPath)
	if tail == "" {
		if r.Method == "GET" {
			var result struct{ Items []hubFile }
			if err := h.readJSON(ctx, token, "GET", "documents?scope=owned", "", nil, &result); err != nil {
				return err
			}
			files := []hubFile{}
			for _, f := range result.Items {
				if f.FileType == "xlsx" && hubDocumentID.MatchString(f.ID) {
					files = append(files, f)
				}
			}
			writeJSON(w, 200, map[string]any{"items": files, "portal": h.public})
			return nil
		}
		if r.Method != "POST" && r.Method != "PUT" {
			return hubStatus{405, "请求方式无效"}
		}
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if !strings.HasSuffix(strings.ToLower(name), ".xlsx") || len([]rune(name)) <= 5 || len([]rune(name)) > 160 || strings.ContainsAny(name, "/\\\r\n\x00") {
			return hubStatus{400, "请提供有效的 .xlsx 文件名"}
		}
		title := name[:len(name)-5]
		endpoint := "documents"
		ct := "application/json"
		var buf bytes.Buffer
		if r.Method == "POST" {
			_ = json.NewEncoder(&buf).Encode(map[string]string{"title": title, "fileType": "xlsx"})
		} else {
			endpoint = "documents/upload"
			mw := multipart.NewWriter(&buf)
			ct = mw.FormDataContentType()
			if err := mw.WriteField("title", title); err != nil {
				return err
			}
			part, err := mw.CreateFormFile("file", name)
			if err != nil {
				return err
			}
			n, err := io.Copy(part, io.LimitReader(r.Body, catalog.MaxImportFileBytes+1))
			if err != nil {
				return err
			}
			if n > catalog.MaxImportFileBytes {
				return hubStatus{413, "文件不能超过 20 MiB"}
			}
			if err = mw.Close(); err != nil {
				return err
			}
		}
		var f hubFile
		if err := h.readJSON(ctx, token, "POST", endpoint, ct, &buf, &f); err != nil {
			return err
		}
		if !hubDocumentID.MatchString(f.ID) || f.FileType != "xlsx" {
			return fmt.Errorf("invalid document")
		}
		writeJSON(w, 201, f)
		return nil
	}
	parts := strings.Split(strings.TrimPrefix(tail, "/"), "/")
	if len(parts) != 2 || !hubDocumentID.MatchString(parts[0]) {
		return hubStatus{404, "找不到文件"}
	}
	path := "documents/" + parts[0]
	if r.Method == http.MethodPost && parts[1] == "editor-config" {
		var config json.RawMessage
		if err := h.readJSON(ctx, token, "POST", path+"/editor-config", "application/json", strings.NewReader("{}"), &config); err != nil {
			return err
		}
		writeJSON(w, 200, config)
		return nil
	}
	if r.Method != http.MethodGet {
		return hubStatus{405, "请求方式无效"}
	}
	switch parts[1] {
	case "open":
		// A version lookup confirms the caller's current ACL before opening the Hub editor.
		var versions struct {
			Items []struct {
				Number int `json:"versionNumber"`
			}
		}
		if err := h.readJSON(ctx, token, "GET", path+"/versions", "", nil, &versions); err != nil {
			return err
		}
		latest := 0
		for _, v := range versions.Items {
			if v.Number > latest {
				latest = v.Number
			}
		}
		writeJSON(w, 200, map[string]any{"url": h.public + "/" + path, "revision": latest})
	case "download":
		resp, err := h.call(ctx, token, "GET", path+"/download", "", nil)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", resp.Header.Get("Content-Disposition"))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.Copy(w, resp.Body)
	default:
		return hubStatus{404, "找不到文件"}
	}
	return nil
}
