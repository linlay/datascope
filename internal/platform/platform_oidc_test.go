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
	accessJWT := sign(map[string]any{"sub": "delegated-service", "aud": "document-hub"}, "RS256")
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
			account := params.Get("account")
			json.NewEncoder(w).Encode(map[string]string{"access_token": accessJWT, "id_token": sign(map[string]any{"iss": issuer, "aud": "console", "sub": "subject-" + account, "staffuserid": account, "name": "Employee " + account, "nonce": params.Get("nonce")}, "RS256")})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	issuer = provider.URL + "/tenant"

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+accessJWT || r.Header.Get("Cookie") != "" {
			t.Error("expected only delegated access token at document hub")
		}
		switch r.URL.Path {
		case "/api/v1/me":
			json.NewEncoder(w).Encode(map[string]any{"user": map[string]string{"issuer": issuer, "subject": "subject-oidc-reader", "username": "oidc-reader"}})
		case "/api/v1/documents":
			w.Write([]byte(`{"items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer hub.Close()
	t.Setenv("DOCUMENT_HUB_BASE_URL", hub.URL)
	t.Setenv("DOCUMENT_HUB_ENABLED", "true")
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
	check(oidc, begin("reader", true), 403)
	cfg.AutoCreateUsers = true
	save()
	check(oidc, begin("reader", true), 409)
	callback := begin("oidc-reader", true)
	check(browser(), callback, 403)
	check(oidc, callback, 303)
	check(oidc, callback, 403)
	var user management.User
	must(t, json.Unmarshal(check(oidc, "/api/auth/me", 200), &user))
	if user.ID == f.reader.ID || user.SystemAdmin || user.Source != "oidc" {
		t.Fatal(user)
	}
	t.Setenv("DATASCOPE_AUTH_BEARER_AUDIENCE", "datascope-api")
	t.Setenv("DATASCOPE_AUTH_BEARER_JWKS_URL", keys.JWKSURL)
	bearer := func(claims map[string]any) string { return "Bearer " + sign(claims, "RS256") }
	good := bearer(map[string]any{"iss": issuer, "aud": "datascope-api", "sub": "subject-oidc-reader"})
	for _, test := range []struct {
		header string
		want   int
	}{
		{good, 200},
		{"", 401},
		{"Basic invalid", 401},
		{"Bearer invalid", 401},
		{bearer(map[string]any{"iss": issuer, "aud": "datascope-api", "exp": 1}), 401},
		{bearer(map[string]any{"iss": issuer, "aud": "other"}), 401},
		{bearer(map[string]any{"iss": "other", "aud": "datascope-api"}), 401},
	} {
		req, err := http.NewRequest("GET", base+"/api/auth/me", nil)
		must(t, err)
		req.Header.Set("Authorization", test.header)
		resp, err := local.Do(req) // a different valid Cookie must never take precedence
		must(t, err)
		var got management.User
		err = json.NewDecoder(resp.Body).Decode(&got)
		resp.Body.Close()
		must(t, err)
		if resp.StatusCode != test.want || test.want == 200 && got.ID != user.ID {
			t.Fatalf("Bearer priority: status %d, user %d", resp.StatusCode, got.ID)
		}
	}
	check(browser(), "/api/auth/me", 401)
	check(oidc, "/api/personal-files", 200)
	// The document service accepts a signed access token. Xiaojun expects the
	// signed JWT from the same OIDC exchange, with the user's staff identity.
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		parts := strings.Split(bearer, ".")
		if !ok || len(parts) != 3 {
			t.Error("missing signed OIDC bearer")
			http.Error(w, "unauthorized", 401)
			return
		}
		payload, err := base64.RawURLEncoding.DecodeString(parts[1])
		var claims map[string]any
		if err != nil || json.Unmarshal(payload, &claims) != nil || claims["staffuserid"] != "oidc-reader" || claims["iss"] != issuer {
			t.Error("wrong OIDC identity")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer agent.Close()
	t.Setenv("XIAOJUN_API_BASE_URL", agent.URL)
	req, err := http.NewRequest("GET", base+"/api/xiaojun/connectors/datascope-test", nil)
	must(t, err)
	req.Header.Set("X-DataScope-Client", "xiaojun")
	res, err := oidc.Do(req)
	must(t, err)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("Xiaojun authorization status %d", res.StatusCode)
	}

	check(local, "/api/personal-files", 403)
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
	cfg.AutoCreateUsers = false
	save()
	check(oidc, begin("unprovisioned", true), 403)
	check(oidc, "/api/auth/me", 401)

	cfg.AutoCreateUsers = true
	save()
	check(oidc, begin("bad-nonce", false), 401)
	check(oidc, begin("unprovisioned", true), 303)
	var created management.User
	must(t, json.Unmarshal(check(oidc, "/api/auth/me", 200), &created))
	if !created.Active || created.SystemAdmin || created.Source != "oidc" || created.Username != "unprovisioned" || created.Name != "Employee unprovisioned" {
		t.Fatal("unexpected provisioned user", created)
	}
	if _, err := f.m.Authenticate(f.ctx, created.Username, ""); err == nil {
		t.Fatal("OIDC account accepted an empty password")
	}
	var databases []application.DatabaseView
	must(t, json.Unmarshal(check(oidc, "/api/databases", 200), &databases))
	if len(databases) != 0 || f.m.Can(f.ctx, created.ID, "", "users.manage") {
		t.Fatal("new account inherited access")
	}
	out, err := f.app.Call(f.ctx, "list_users", application.Input{})
	must(t, err)
	users := out.([]management.User)
	if len(users) != 4 || users[0].Source != "platform" || users[1].Source != "platform" || users[2] != user || users[3] != created {
		t.Fatalf("user management returned unexpected accounts: %+v", users)
	}
	cfg.AutoCreateUsers = false
	save()
	check(oidc, begin("unprovisioned", true), 303)
	var returning management.User
	must(t, json.Unmarshal(check(oidc, "/api/auth/me", 200), &returning))
	if returning.ID != created.ID {
		t.Fatal("returning user lost their account")
	}
	check(oidc, begin("new-staff", true), 403)
	must(t, f.m.DisableUser(f.ctx, created.ID))
	cfg.AutoCreateUsers = true
	save()
	check(oidc, begin("unprovisioned", true), 403)
	check(oidc, "/api/auth/me", 401)

	pending := begin("oidc-reader", true)
	cfg.TokenAuthMethod = "client_secret_post"
	save()
	check(oidc, pending, 403)
	check(oidc, begin("oidc-reader", true), 303)
	pending = begin("oidc-reader", true)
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
	check(oidc, begin("oidc-reader", true), 303)
	check(oidc, "/api/auth/me", 200)
	pending = begin("oidc-reader", true)
	cfg.Enabled = false
	save()
	method(false)
	check(oidc, pending, 404)
	check(oidc, "/api/auth/me", 401)
	check(local, "/api/auth/me", 200)
	cfg.Enabled = true
	save()
	check(oidc, pending, 403)
	must(t, f.m.DisableUser(f.ctx, user.ID))
	check(oidc, begin("oidc-reader", true), 403)
	check(oidc, begin("admin", true), 409)
	if _, err := f.m.CreateUser(f.ctx, created.Username, "duplicate", "sample-password"); err != management.ErrUsernameConflict {
		t.Fatalf("expected username conflict, got %v", err)
	}
	if err := f.m.ResetPassword(f.ctx, created.ID, "new-password"); err == nil {
		t.Fatal("reset OIDC password")
	}
}
