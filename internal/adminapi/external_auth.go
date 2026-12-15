package adminapi

import (
	"crypto/sha256"
	"datascope-server/internal/application"
	"datascope-server/internal/audit"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type externalFlow struct {
	Policy                              management.ResolvedAuth
	Database, Token, Verifier, Redirect string
	Nonce                               string
	OIDC                                management.OIDCEndpoints
	OIDCRevision                        int
	Expires                             time.Time
}
type externalIdentity struct {
	AccessToken string
	Account     management.BusinessAccount
	Fingerprint string
	Expires     time.Time
}
type externalAuth struct {
	app        *application.Service
	mu         sync.Mutex
	flows      map[string]externalFlow
	identities map[string]externalIdentity
}

func newExternalAuth(app *application.Service) *externalAuth {
	return &externalAuth{app: app, flows: map[string]externalFlow{}, identities: map[string]externalIdentity{}}
}
func (s *externalAuth) withIdentity(r *http.Request) *http.Request {
	c, e := r.Cookie("enterprise_action")
	if e != nil {
		return r
	}
	s.mu.Lock()
	identity, ok := s.identities[c.Value]
	s.mu.Unlock()
	if !ok || time.Now().After(identity.Expires) {
		return r
	}
	p, e := s.app.Management.ResolveAuth(r.Context(), "DATABASE", identity.Account.DatabaseID)
	if e != nil || p.Fingerprint() != identity.Fingerprint {
		return r
	}
	a, e := p.VerifyBearer(r.Context(), identity.Account.DatabaseID, identity.AccessToken)
	if e != nil || a.ID != identity.Account.ID {
		return r
	}
	return r.WithContext(guard.WithBusiness(r.Context(), a))
}
func (s *externalAuth) handle(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	oidc := path == "/api/auth/oidc/start" || path == "/api/auth/oidc/callback"
	if !oidc && path != "/api/auth/method" && path != "/api/auth/enterprise/start" && path != "/api/auth/enterprise/callback" && path != "/actions/auth/start" {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != "GET" {
		http.Error(w, "method not allowed", 405)
		return true
	}
	m := s.app.Management
	var config management.PlatformOIDCConfig
	if oidc || path == "/api/auth/method" {
		var err error
		config, err = m.PlatformOIDC(r.Context())
		if err != nil {
			platformError(w, err)
			return true
		}
	}
	if oidc && !config.Enabled {
		http.NotFound(w, r)
		return true
	}
	if strings.HasSuffix(path, "/callback") {
		s.callback(w, r, config, oidc)
		return true
	}
	p, err := m.ResolveAuth(r.Context(), "API", "platform")
	if err != nil {
		platformError(w, err)
		return true
	}
	if path == "/api/auth/method" {
		writeJSON(w, 200, map[string]any{"mode": p.Policy.Mode, "name": p.Provider.Name, "type": p.Provider.Type, "oidc_enabled": config.Enabled})
	} else {
		s.start(w, r, p, config, oidc)
	}
	return true
}

func (s *externalAuth) start(w http.ResponseWriter, r *http.Request, p management.ResolvedAuth, config management.PlatformOIDCConfig, oidc bool) {
	m := s.app.Management
	var err error
	database, token := "", ""
	if r.URL.Path == "/actions/auth/start" {
		token = r.URL.Query().Get("token")
		rec, tokenErr := m.ActionToken(r.Context(), token)
		if tokenErr != nil || rec.State != "pending" || rec.Expires <= time.Now().Unix() {
			http.Error(w, "确认已失效", 400)
			return
		}
		database = rec.DatabaseID
		p, err = m.ResolveAuth(r.Context(), "DATABASE", database)
	}
	if err != nil || !oidc && p.Provider.Type != "ENTERPRISE_OAUTH" {
		http.Error(w, "未配置企业 OAuth", 400)
		return
	}
	// The public origin comes from server configuration, never forwarded headers.
	base := strings.TrimSuffix(s.app.ManagementMCPURL, "/mcp/admin")
	if database == "" && s.app.WebURL != "" {
		base = strings.TrimRight(s.app.WebURL, "/") + s.app.APIPrefix
	}
	baseURL, err := url.Parse(base)
	if err != nil || baseURL.Host == "" || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.User != nil || baseURL.RawQuery != "" || baseURL.Fragment != "" {
		http.Error(w, "需要配置有效的公开地址 WEB_PUBLIC_URL 或 OAUTH_ISSUER", 503)
		return
	}
	redirect := base + "/api/auth/enterprise/callback"
	authorize, clientID := p.Provider.AuthorizeURL, p.Provider.ClientID
	flow := externalFlow{Policy: p, Database: database, Token: token}
	if oidc {
		flow.OIDC, err = config.Endpoints(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		authorize, clientID = flow.OIDC.AuthorizeURL, config.ClientID
		redirect = base + "/api/auth/oidc/callback"
		flow.Nonce = audit.ID()
		flow.OIDCRevision = config.Revision
	}
	state, verifier := audit.ID()+audit.ID(), audit.ID()+audit.ID()
	challenge := sha256.Sum256([]byte(verifier))
	s.mu.Lock()
	for k, v := range s.flows {
		if time.Now().After(v.Expires) {
			delete(s.flows, k)
		}
	}
	for k, v := range s.identities {
		if time.Now().After(v.Expires) {
			delete(s.identities, k)
		}
	}
	if len(s.flows) >= 2048 {
		s.mu.Unlock()
		http.Error(w, "请稍后重试", 429)
		return
	}
	flow.Verifier, flow.Redirect, flow.Expires = verifier, redirect, time.Now().Add(5*time.Minute)
	s.flows[state] = flow
	s.mu.Unlock()
	callbackURL, _ := url.Parse(redirect)
	http.SetCookie(w, &http.Cookie{Name: "enterprise_state_" + state[:16], Value: state, Path: callbackURL.EscapedPath(), HttpOnly: true, Secure: s.app.SecureCookies || r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: 300})
	u, _ := url.Parse(authorize)
	q := u.Query()
	if oidc {
		q.Set("nonce", flow.Nonce)
	}
	for k, v := range map[string]string{"response_type": "code", "client_id": clientID, "redirect_uri": redirect, "state": state, "scope": "openid profile", "code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256"} {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), 303)
}

func (s *externalAuth) callback(w http.ResponseWriter, r *http.Request, config management.PlatformOIDCConfig, oidc bool) {
	m := s.app.Management
	state := r.URL.Query().Get("state")
	if len(state) != 64 {
		http.Error(w, "认证会话失效", 403)
		return
	}
	cookie, err := r.Cookie("enterprise_state_" + state[:16])
	if err != nil || cookie.Value != state {
		http.Error(w, "认证会话失效", 403)
		return
	}
	s.mu.Lock()
	flow, ok := s.flows[state]
	ok = ok && oidc == (flow.Nonce != "")
	if ok {
		delete(s.flows, state)
	}
	s.mu.Unlock()
	if !ok || time.Now().After(flow.Expires) {
		http.Error(w, "认证会话失效", 403)
		return
	}
	var loginEvent *audit.Event
	if flow.Database == "" {
		channel := "enterprise"
		if oidc {
			channel = "oidc"
		}
		loginCtx := audit.With(r.Context(), audit.Metadata{Source: "web", Tool: channel})
		loginEvent, err = m.Audit.Start(loginCtx, "auth.login", "")
		if err != nil {
			platformError(w, err)
			return
		}
		defer func() {
			var failure error
			if loginEvent != nil && loginEvent.ActorID == 0 {
				failure = errors.New("平台认证回调未完成")
			}
			if err := m.Audit.Finish(loginEvent, failure); err != nil {
				slog.Error("写入登录审计失败", "error", err)
			}
		}()
	}
	callbackURL, _ := url.Parse(flow.Redirect)
	http.SetCookie(w, &http.Cookie{Name: cookie.Name, Path: callbackURL.EscapedPath(), MaxAge: -1, HttpOnly: true, Secure: s.app.SecureCookies || r.TLS != nil, SameSite: http.SameSiteLaxMode})
	kind, id := "API", "platform"
	if flow.Database != "" {
		kind, id = "DATABASE", flow.Database
	}
	current, err := m.ResolveAuth(r.Context(), kind, id)
	if err != nil || current.Fingerprint() != flow.Policy.Fingerprint() || oidc && config.Revision != flow.OIDCRevision {
		http.Error(w, "认证配置或会话已变化", 403)
		return
	}
	issuer := current.Provider.Issuer
	if oidc {
		issuer = flow.OIDC.Issuer
	}
	if iss := r.URL.Query().Get("iss"); iss != "" && iss != issuer {
		http.Error(w, "认证来源不匹配", 403)
		return
	}
	var a management.BusinessAccount
	var accessToken, idToken string
	var u management.User
	code := r.URL.Query().Get("code")
	if oidc {
		if r.URL.Query().Has("error") {
			http.Error(w, "OIDC 授权未完成，请返回登录页重试", 401)
			return
		}
		identity, exchangeErr := config.Exchange(r.Context(), flow.OIDC, code, flow.Verifier, flow.Redirect, flow.Nonce)
		if exchangeErr != nil {
			slog.WarnContext(r.Context(), "OIDC 登录回调失败", "reason", exchangeErr.Error())
			http.Error(w, exchangeErr.Error(), http.StatusUnauthorized)
			return
		}
		accessToken, idToken = identity.AccessToken, identity.IDToken
		u, err = m.ResolveOIDCUser(r.Context(), config, identity)
		if errors.Is(err, management.ErrUsernameConflict) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if errors.Is(err, management.ErrOIDCUsername) {
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		if err != nil && !errors.Is(err, management.ErrDenied) {
			slog.ErrorContext(r.Context(), "读取或创建 OIDC 账号失败", "error", err)
			http.Error(w, "暂时无法读取或保存平台账号", http.StatusInternalServerError)
			return
		}
	} else {
		a, accessToken, err = current.ExchangeCode(r.Context(), flow.Database, code, flow.Verifier, flow.Redirect)
		if err != nil {
			http.Error(w, "企业认证失败", 401)
			return
		}
		if flow.Database == "" {
			u, err = m.PlatformIdentity(r.Context(), current, a)
		}
	}
	if flow.Database == "" {
		if err != nil {
			http.Error(w, "企业身份尚未获得平台访问权限", 403)
			return
		}
		if err := setWebSession(w, r, s.app, u, current, flow.OIDCRevision, management.SessionCredentials{AccessToken: accessToken, IDToken: idToken}); err != nil {
			platformError(w, err)
			return
		}
		if loginEvent != nil {
			loginEvent.ActorID = u.ID
		}
		returnTo := s.app.WebURL
		if returnTo == "" {
			returnTo = "/"
		}
		if u.SystemAdmin {
			base, _, _ := strings.Cut(returnTo, "#")
			returnTo = base + "#/platform"
		}
		http.Redirect(w, r, returnTo, 303)
	} else {
		token := audit.ID() + audit.ID()
		s.mu.Lock()
		s.identities[token] = externalIdentity{accessToken, a, current.Fingerprint(), time.Now().Add(10 * time.Minute)}
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "enterprise_action", Value: token, Path: actionPath(s.app), HttpOnly: true, Secure: s.app.SecureCookies || r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: 600})
		http.Redirect(w, r, actionPath(s.app)+"confirm?token="+url.QueryEscape(flow.Token), 303)
	}
}
