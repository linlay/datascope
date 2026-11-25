package platform_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"datascope-server/internal/adminapi"
	"datascope-server/internal/application"
	"datascope-server/internal/management"
)

func TestPlatformOIDCLoginSwitch(t *testing.T) {
	f := setup(t)
	keys, sign := oneIDFixture(t)
	t.Setenv("DATASCOPE_AUTH_OIDC_CLIENT_SECRET", "test-secret")
	var grants sync.Map
	var issuer string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tenant/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": keys.JWKSURL})
		case "/tenant/token":
			code := r.PostFormValue("code")
			value, ok := grants.LoadAndDelete(code)
			if !ok {
				http.Error(w, "unknown code", 400)
				return
			}
			params := value.(url.Values)
			id, secret, basic := r.BasicAuth()
			if params.Get("post") == "true" {
				if basic {
					t.Error("token endpoint received two client authentication methods")
				}
				id, secret = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
			} else if !basic {
				t.Error("discovery should default to HTTP Basic")
			}
			hash := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
			if id != "console" || secret != "test-secret" || r.PostFormValue("redirect_uri") != params.Get("redirect_uri") || base64.RawURLEncoding.EncodeToString(hash[:]) != params.Get("code_challenge") {
				t.Error("invalid token exchange")
				http.Error(w, "invalid exchange", 400)
				return
			}
			if params.Get("account") == "reject-client" {
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client", "error_description": "upstream-sensitive-detail"})
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"id_token": sign(map[string]any{"iss": issuer, "aud": "console", "sub": "opaque-subject", "staffuserid": params.Get("account"), "nonce": params.Get("nonce")}, "RS256")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	issuer = provider.URL + "/tenant"

	h := adminapi.PlatformHandler(f.app, http.NotFoundHandler())
	server := httptest.NewServer(http.StripPrefix("/datascope", h))
	defer server.Close()
	base := server.URL + "/datascope"
	f.app.WebURL = base + "/"
	browser := func() *http.Client {
		jar, err := cookiejar.New(nil)
		must(t, err)
		return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	local, oidc := browser(), browser()
	check := func(client *http.Client, path string, want int) []byte {
		t.Helper()
		got, body := request(t, client, http.MethodGet, base+path, nil)
		if got != want {
			t.Fatalf("%s: got %d, want %d: %s", path, got, want, body)
		}
		return body
	}
	method := func(enabled bool) {
		t.Helper()
		var info struct {
			Type    string `json:"type"`
			Enabled bool   `json:"oidc_enabled"`
		}
		must(t, json.Unmarshal(check(local, "/api/auth/method", 200), &info))
		if info.Type != "PLATFORM_ACCOUNT" || info.Enabled != enabled {
			t.Fatal(info)
		}
	}
	method(false)
	check(oidc, "/api/auth/oidc/start", 404)
	check(oidc, "/api/auth/oidc/callback", 404)
	if status, _ := request(t, local, "POST", base+"/api/auth/login", map[string]string{"username": "reader", "password": "reader-test-password"}); status != 200 {
		t.Fatal("password login", status)
	}
	cfg := management.PlatformOIDCConfig{Enabled: true, Issuer: issuer, ClientID: "console", UsernameClaim: "staffuserid"}
	if _, err := f.app.Call(f.readerContext(), "save_platform_oidc", application.Input{PlatformOIDC: &cfg}); err == nil {
		t.Fatal("ordinary user changed OIDC settings")
	}
	save := func() {
		t.Helper()
		out, err := f.app.Call(f.ctx, "save_platform_oidc", application.Input{PlatformOIDC: &cfg})
		must(t, err)
		cfg = out.(management.PlatformOIDCConfig)
	}
	save()
	method(true)
	check(local, "/api/auth/me", 200)
	begin := func(account string, validNonce bool) string {
		t.Helper()
		resp, err := oidc.Get(base + "/api/auth/oidc/start")
		must(t, err)
		resp.Body.Close()
		location, err := resp.Location()
		must(t, err)
		q := location.Query()
		if resp.StatusCode != 303 || location.Path != "/tenant/authorize" || q.Get("client_id") != "console" || q.Get("redirect_uri") != base+"/api/auth/oidc/callback" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" || !strings.Contains(q.Get("scope"), "openid") {
			t.Fatalf("invalid authorization redirect %s", location)
		}
		q.Set("account", account)
		if cfg.TokenAuthMethod == "client_secret_post" || cfg.PublicJWK != "" && cfg.TokenAuthMethod == "" {
			q.Set("post", "true")
		}
		if !validNonce {
			q.Set("nonce", "different")
		}
		state := q.Get("state")
		grants.Store(state, q)
		return "/api/auth/oidc/callback?code=" + state + "&state=" + state
	}
	callback := begin("reader", true)
	check(browser(), callback, 403)
	check(oidc, callback, 303)
	check(oidc, callback, 403)
	var user management.User
	must(t, json.Unmarshal(check(oidc, "/api/auth/me", 200), &user))
	if user.ID != f.reader.ID || user.SystemAdmin {
		t.Fatal(user)
	}
	if status, _ := request(t, oidc, "POST", base+"/api/auth/logout", map[string]any{}); status != 200 {
		t.Fatal("OIDC logout", status)
	}
	check(oidc, "/api/auth/me", 401)
	if body := string(check(oidc, begin("reader", false), 401)); !strings.Contains(body, "nonce") {
		t.Fatal("missing nonce diagnostic", body)
	}
	if body := string(check(oidc, begin("reject-client", true), 401)); !strings.Contains(body, "HTTP 401（invalid_client）") || strings.Contains(body, "upstream-sensitive-detail") {
		t.Fatal("invalid or unsafe token exchange diagnostic", body)
	}
	check(oidc, begin("unprovisioned", true), 403)
	check(oidc, "/api/auth/me", 401)

	pending := begin("reader", true)
	cfg.TokenAuthMethod = "client_secret_post"
	save()
	check(oidc, pending, 403)
	check(oidc, begin("reader", true), 303)
	pending = begin("reader", true)
	var jwks struct {
		Keys []json.RawMessage `json:"keys"`
	}
	status, raw := request(t, local, "GET", keys.JWKSURL, nil)
	if status != 200 {
		t.Fatal(status)
	}
	must(t, json.Unmarshal(raw, &jwks))
	cfg.AuthorizeURL, cfg.TokenURL, cfg.PublicJWK = issuer+"/authorize", issuer+"/token", string(jwks.Keys[0])
	cfg.TokenAuthMethod = ""
	save()
	check(oidc, pending, 403)
	check(oidc, begin("reader", true), 303)
	check(oidc, "/api/auth/me", 200)
	pending = begin("reader", true)
	cfg.Enabled = false
	save()
	method(false)
	check(oidc, pending, 404)
	check(oidc, "/api/auth/me", 401)
	check(local, "/api/auth/me", 200)
	cfg.Enabled = true
	save()
	check(oidc, pending, 403)
	must(t, f.m.DisableUser(f.ctx, f.reader.ID))
	check(oidc, begin("reader", true), 403)
}
