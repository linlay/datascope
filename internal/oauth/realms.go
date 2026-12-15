package oauth

import (
	"context"
	"datascope-server/internal/audit"
	"datascope-server/internal/management"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *Server) realmHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/auth/databases/"+r.PathValue("database")+"/oauth/jwks.json" && r.Method == "GET" {
		d, err := s.cfg.Catalog.Get(r.PathValue("database"))
		if err == nil && d.MCPEnabled {
			key, err := s.databaseKey(r.Context(), d.ID)
			if err != nil {
				jsonOut(w, 503, map[string]string{"error": "暂时无法读取数据库公钥"})
				return
			}
			scoped := *s
			scoped.key = key
			jsonOut(w, 200, scoped.JWKS())
			return
		}
	}
	http.NotFound(w, r)
}
func (s *Server) identity() string {
	if s.cfg.Management != nil {
		return "platform"
	}
	return "employee"
}
func (s *Server) authConfig() string {
	if s.cfg.Management != nil {
		p, e := s.cfg.Management.ResolveAuth(context.Background(), "API", "platform")
		if e != nil {
			return "invalid"
		}
		return p.Fingerprint()
	}
	return ""
}
func (s *Server) loginPath() string {
	// The issuer already includes both the public deployment prefix and, for
	// database realms, /auth/databases/<id>. Internal request paths have had
	// these prefixes stripped by the reverse proxy and realm router.
	u, _ := url.Parse(s.cfg.Issuer)
	return strings.TrimRight(u.EscapedPath(), "/") + "/oauth/authorize"
}
func (s *Server) databaseForResource(resource string) string {
	if s.cfg.DatabaseForResource == nil {
		return ""
	}
	database, _ := s.cfg.DatabaseForResource(resource)
	return database
}
func (s *Server) authConfigMatches(g grant) bool {
	return g.Realm == "" && g.AuthConfig == s.authConfig()
}
func databaseIdentity(identity string) bool {
	return strings.HasPrefix(identity, "database:")
}

// accountLoginInfo exposes only the public details needed by the standalone
// business login page. Account/token configuration stays behind management auth.
func (s *Server) accountLoginInfo(w http.ResponseWriter, r *http.Request) {
	d, err := s.cfg.Catalog.Get(r.PathValue("database"))
	if err != nil || !d.MCPEnabled {
		jsonOut(w, 404, map[string]string{"error": "数据库不存在或 MCP 未开启"})
		return
	}
	p, err := s.cfg.Management.ResolveAuth(r.Context(), "DATABASE", d.ID)
	if err != nil {
		jsonOut(w, 503, map[string]string{"error": "暂时无法读取业务认证配置"})
		return
	}
	if p.Policy.Mode != "ACCOUNT" || p.Provider.Type != "ENTERPRISE_ACCOUNT_API" {
		jsonOut(w, 400, map[string]string{"error": "当前数据库未启用账号密码登录，请联系管理员"})
		return
	}
	resource := strings.TrimRight(s.cfg.Resource, "/") + "/" + d.MCPRoute()
	if r.URL.Query().Has("space") {
		http.NotFound(w, r)
		return
	}
	jsonOut(w, 200, map[string]any{
		"database_id": d.ID, "name": d.Name,
		"mcp_endpoint": resource,
		"expires_in":   3600,
	})
}

// accountToken exchanges credentials for a database-bound bearer token. It is
// independent of the OAuth authorization-code endpoints and stores no session.
func (s *Server) accountToken(w http.ResponseWriter, r *http.Request) {
	if !s.loginLimit.Allow() {
		http.Error(w, "登录过于频繁", 429)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var in struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		Resource  string `json:"resource"`
		ExpiresIn *int64 `json:"expires_in"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		jsonOut(w, 400, map[string]string{"error": "无效请求"})
		return
	}
	expiresIn := int64(3600)
	if in.ExpiresIn != nil {
		expiresIn = *in.ExpiresIn
	}
	if expiresIn != 0 && (expiresIn < 60 || expiresIn > 365*24*60*60) {
		jsonOut(w, 400, map[string]string{"error": "Token 有效期须为 1 分钟至 365 天，或选择永久"})
		return
	}
	d, err := s.cfg.Catalog.Get(r.PathValue("database"))
	if err != nil || !d.MCPEnabled {
		http.NotFound(w, r)
		return
	}
	p, err := s.cfg.Management.ResolveAuth(r.Context(), "DATABASE", d.ID)
	if err != nil || p.Policy.Mode != "ACCOUNT" {
		jsonOut(w, 400, map[string]string{"error": "当前数据库未启用账号密码认证"})
		return
	}
	resource := in.Resource
	if resource == "" {
		resource = strings.TrimRight(s.cfg.Resource, "/") + "/" + d.MCPRoute()
	}
	if !s.allowsResource(resource) || s.databaseForResource(resource) != d.ID {
		jsonOut(w, 400, map[string]string{"error": "无效数据库资源"})
		return
	}
	auditor := s.cfg.Management.AuditFor(d.ID)
	ctx := audit.With(r.Context(), audit.Metadata{DatabaseID: d.ID, Source: "business-login", Tool: "account_token"})
	ev, _ := auditor.Start(ctx, "auth.account.login", "")
	result := error(management.ErrDenied)
	defer func() { _ = auditor.Finish(ev, result) }()
	a, err := s.cfg.Management.VerifyAccount(r.Context(), p, d.ID, in.Username, in.Password)
	if err != nil {
		jsonOut(w, 401, map[string]string{"error": "账号或密码错误"})
		return
	}
	claims := map[string]any{"iss": d.AuthorizationIssuer(s.cfg.Issuer), "aud": resource, "sub": a.Username, "iat": time.Now().Unix(), "scope": "sql:query", "jti": random(), "identity": "database:" + d.ID, "auth_config": d.AuthenticationVersion(), "business": a}
	if expiresIn == 0 {
		claims["non_expiring"] = true
	} else {
		claims["exp"] = time.Now().Unix() + expiresIn
	}
	token, err := s.signClaims(claims)
	if err != nil {
		http.Error(w, "signing failed", 500)
		return
	}
	result = nil
	if ev != nil {
		ev.SubjectID, ev.SubjectUsername = a.BusinessUserID, a.Subject().Username
	}
	jsonOut(w, 200, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": expiresIn})
}
func (v *Verifier) accountIdentity(ctx context.Context, a management.BusinessAccount, identity, config string) (management.BusinessAccount, error) {
	if v.Catalog == nil || v.Catalog.Management == nil {
		return a, management.ErrDenied
	}
	d, err := v.Catalog.Get(v.DatabaseID)
	if err != nil || !d.MCPEnabled || identity != "database:"+d.ID || config != d.AuthenticationVersion() || a.DatabaseID != d.ID || !a.Active {
		return a, management.ErrDenied
	}
	p, err := v.Catalog.Management.ResolveAuth(ctx, "DATABASE", d.ID)
	if err != nil || p.Policy.Mode != "ACCOUNT" {
		return a, management.ErrDenied
	}
	if p.Provider.Type != "ENTERPRISE_ACCOUNT_API" {
		return a, management.ErrDenied
	}
	return a, nil
}
