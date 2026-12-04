package adminapi

import (
	"bytes"
	"database/sql"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const xiaojunPrefix = "/api/xiaojun/"

var xiaojunRoutes = map[string]*regexp.Regexp{
	"GET":   regexp.MustCompile("^(connectors/datascope-[a-z0-9._-]+|connector-(operations|auth-sessions)/[A-Za-z0-9_-]+)$"),
	"PUT":   regexp.MustCompile("^connectors/datascope-[a-z0-9._-]+/installation$"),
	"PATCH": regexp.MustCompile("^connectors/datascope-[a-z0-9._-]+$"),
	"POST":  regexp.MustCompile("^(connector-packages|connectors/datascope-[a-z0-9._-]+/auth-sessions|connector-auth-sessions/[A-Za-z0-9_-]+/(credentials|member-credentials|cancel))$"),
}
var xiaojunClient = &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type xiaojunConfig struct {
	ChatURL string `json:"chatURL"`
}

func validChatURL(raw string) bool {
	u, err := url.ParseRequestURI(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, " \\")
}

func xiaojun(w http.ResponseWriter, r *http.Request, session management.SessionCredentials, store *management.Store, admin bool) {
	token := session.IDToken
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"error": msg}) }
	path := strings.TrimPrefix(r.URL.Path, xiaojunPrefix)
	if path == "settings" || path == "config" {
		if path == "settings" && !admin {
			platformError(w, management.ErrDenied)
			return
		}
		if path == "config" && token == "" {
			fail(403, "请使用企业 OIDC 重新登录 DataScope 以获取 ID Token")
			return
		}
		var config xiaojunConfig
		switch {
		case r.Method == http.MethodGet:
			err := store.DB.QueryRowContext(r.Context(), "SELECT CHAT_URL_ FROM XIAOJUN_SETTING WHERE ID_=1").Scan(&config.ChatURL)
			if errors.Is(err, sql.ErrNoRows) {
				config.ChatURL = strings.TrimSpace(os.Getenv("XIAOJUN_CHAT_URL"))
			} else if err != nil {
				platformError(w, err)
				return
			}
			if path == "config" && !validChatURL(config.ChatURL) {
				fail(503, "请管理员在系统设置中配置小君 AI 聊天页地址")
				return
			}
		case path == "settings" && r.Method == http.MethodPut:
			if !decode(w, r, &config) {
				return
			}
			config.ChatURL = strings.TrimSpace(config.ChatURL)
			if !validChatURL(config.ChatURL) {
				fail(400, "请输入完整的 HTTP 或 HTTPS 聊天页地址")
				return
			}
			_, err := store.DB.ExecContext(r.Context(), "INSERT INTO XIAOJUN_SETTING(ID_,CHAT_URL_) VALUES(1,?) ON CONFLICT(ID_) DO UPDATE SET CHAT_URL_=excluded.CHAT_URL_", config.ChatURL)
			if err != nil {
				platformError(w, err)
				return
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, 200, config)
		return
	}
	if token == "" {
		fail(403, "请使用企业 OIDC 重新登录 DataScope 以获取 ID Token")
		return
	}
	route := xiaojunRoutes[r.Method]
	if route == nil || !route.MatchString(path) || r.Header.Get("X-DataScope-Client") != "xiaojun" {
		http.NotFound(w, r)
		return
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("XIAOJUN_API_BASE_URL")), "/")
	if base == "" {
		base = "http://gen-agent-backend:80/api/design"
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, 129<<20)
	length := r.ContentLength
	contentType := r.Header.Get("Content-Type")
	if strings.HasSuffix(path, "/member-credentials") {
		var in struct {
			OrganizationID string `json:"organization_id"`
		}
		if !decode(w, r, &in) {
			return
		}
		user, ok := guard.User(r.Context())
		if !ok {
			platformError(w, management.ErrDenied)
			return
		}
		cfg, err := store.SpaceAuthentication(r.Context(), in.OrganizationID)
		if err != nil {
			platformError(w, err)
			return
		}
		var credential string
		if cfg.Mode == "OAUTH" {
			credential, err = store.ChatOAuthCredential(r.Context(), in.OrganizationID, *cfg, user, session)
		} else {
			credential, err = store.DefaultPersonalToken(r.Context(), in.OrganizationID, user)
		}
		if err != nil {
			platformError(w, err)
			return
		}
		payload, err := json.Marshal(map[string]any{"values": map[string]string{"BUSINESS_TOKEN": credential}})
		if err != nil {
			platformError(w, err)
			return
		}
		body = bytes.NewReader(payload)
		length = int64(len(payload))
		contentType = "application/json"
		path = strings.TrimSuffix(path, "/member-credentials") + "/credentials"
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, base+"/"+path, body)
	if err != nil {
		fail(503, "小君 AI API 地址配置无效")
		return
	}
	req.ContentLength = length
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", contentType)
	if key := r.Header.Get("Idempotency-Key"); key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, err := xiaojunClient.Do(req)
	if err != nil {
		fail(502, "无法连接小君 AI 服务")
		return
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		fail(401, "小君 AI 拒绝了企业 JWT。请重新登录 DataScope；若仍失败，请管理员核对 ID Token 的公钥、用户字段和受众。")
		return
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		fail(502, "小君 AI API 返回了意外响应，请检查服务地址")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
}
