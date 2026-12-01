package platform_test

import (
	"datascope-server/internal/adminapi"
	"datascope-server/internal/application"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"datascope-server/internal/mcpserver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSpaceConnector(t *testing.T) {
	f := setup(t)
	d, err := f.c.Get("default")
	must(t, err)
	d.MCPEnabled = true
	d.Tools = []string{"query", "raw_query"}
	must(t, f.c.Save(f.ctx, *d))
	must(t, f.c.Add(f.ctx, catalog.Database{ID: "other", Name: "Other", Driver: "sqlite", Path: f.st.Path()}))
	other, err := f.c.Get("other")
	must(t, err)
	other.Config = d.Config
	other.MCPEnabled = true
	other.Tools = d.Tools
	must(t, f.c.Save(f.ctx, *other))
	must(t, f.m.MigrateOrganizations(f.ctx))
	org := management.LegacyOrganization
	a := management.SpaceAccount{Username: "shared", Name: "Shared", Active: true}
	must(t, f.m.SaveSpaceAccount(f.ctx, org, a, "space-password"))
	for id, subject := range map[string]int64{"default": 10, "other": 20} {
		must(t, f.m.SaveSourceGrant(f.ctx, org, management.BusinessAccount{Username: a.Username, DatabaseID: id, BusinessUserID: subject, Permissions: []string{"query"}}, 0))
	}
	api := httptest.NewServer(adminapi.PlatformHandler(f.app, http.NotFoundHandler()))
	defer api.Close()
	code, body := request(t, http.DefaultClient, "POST", api.URL+"/api/spaces/"+org+"/token", map[string]any{"username": a.Username, "password": "space-password", "expires_in": 3600})
	if code != 200 {
		t.Fatalf("login %d: %s", code, body)
	}
	var issued struct {
		Token string `json:"access_token"`
	}
	must(t, json.Unmarshal(body, &issued))
	h, err := mcpserver.ManagedHTTPHandler(f.c, f.st, mcpserver.Options{Management: f.m, Application: f.app}, "none", "", "", "/mcp")
	must(t, err)
	srv := httptest.NewServer(h)
	defer srv.Close()
	session := connectMCP(t, srv.URL+"/mcp/spaces/"+org, issued.Token)
	defer session.Close()
	for id, want := range map[string]string{"default": `"row_count":2`, "other": `"row_count":1`} {
		out, e := callMCP(t, session, "query", map[string]any{"source_id": id, "sql": "SELECT id FROM items ORDER BY id"})
		must(t, e)
		raw, _ := json.Marshal(out)
		if !strings.Contains(string(raw), want) {
			t.Fatalf("%s: %s", id, raw)
		}
	}
	if _, err = f.m.SpacePrincipal(f.ctx, "another-space", issued.Token); err == nil {
		t.Fatal("cross-space token accepted")
	}
	aGrant, err := f.m.BusinessAccount(f.ctx, "default", a.Username)
	must(t, err)
	aGrant.Permissions = nil
	must(t, f.m.SaveSourceGrant(f.ctx, org, aGrant, aGrant.AuthVersion))
	out, err := callMCP(t, session, "list_sources", map[string]any{})
	must(t, err)
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "default") || !strings.Contains(string(raw), "other") {
		t.Fatal(string(raw))
	}
	out, err = callMCP(t, session, "query", map[string]any{"source_id": "default", "sql": "SELECT id FROM items"})
	if err == nil && !out.IsError {
		t.Fatal("revoked grant still usable")
	}
	a.Active = false
	a.Revision = 1
	must(t, f.m.SaveSpaceAccount(f.ctx, org, a, ""))
	if _, err = session.ListTools(f.ctx, nil); err == nil {
		t.Fatal("disabled account retained access")
	}
}

func TestPublishedSpaceProfiles(t *testing.T) {
	f := setup(t)
	must(t, f.m.MigrateOrganizations(f.ctx))
	org := management.LegacyOrganization
	provider, sign := oneIDFixture(t)
	h, err := mcpserver.ManagedHTTPHandler(f.c, f.st, mcpserver.Options{Management: f.m, Application: f.app}, "none", "", "", "/mcp")
	must(t, err)
	server := httptest.NewServer(h)
	defer server.Close()
	publish := func(p management.ResolvedAuth, enabled bool) string {
		t.Helper()
		input := application.Input{OrganizationID: org, DatabaseID: "default", ID: p.SpaceProfile("default"), Enabled: &enabled}
		if _, e := f.app.Call(f.readerContext(), "publish_space_auth", input); e == nil {
			t.Fatal("reader changed publication")
		}
		_, e := f.app.Call(f.ctx, "publish_space_auth", input)
		must(t, e)
		return server.URL + "/mcp/spaces/" + org + "/auth/" + input.ID
	}
	configure := func(mode string, provider *management.AuthProvider) management.ResolvedAuth {
		t.Helper()
		d, e := f.c.Get("default")
		must(t, e)
		a := &catalog.Authentication{Type: "local", Access: &management.AuthPolicy{ID: "profile", Name: "Profile", Mode: mode, Permissions: []string{"query"}, BusinessUserID: 10}}
		if provider != nil {
			a.Source = "DATABASE"
			a.Provider = provider
			a.Access.ProviderID = provider.ID
		}
		d.Authentication = a
		d.MCPEnabled = true
		must(t, f.c.Save(f.ctx, *d))
		p, e := f.m.ResolveAuth(f.ctx, "DATABASE", d.ID)
		must(t, e)
		return p
	}
	probe := func(url, token string, want int) {
		t.Helper()
		r, e := http.NewRequest("POST", url, nil)
		must(t, e)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		res, e := http.DefaultClient.Do(r)
		must(t, e)
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("status %d want %d", res.StatusCode, want)
		}
	}
	assertSource := func(url, token string, visible bool) {
		t.Helper()
		session := connectMCP(t, url, token)
		defer session.Close()
		out, e := callMCP(t, session, "list_sources", map[string]any{})
		must(t, e)
		raw, _ := json.Marshal(out)
		if strings.Contains(string(raw), "default") != visible {
			t.Fatal(string(raw))
		}
	}
	p := configure("ONEID", &provider)
	url := publish(p, true)
	probe(url, sign(map[string]any{"aud": "wrong"}, "RS256"), 401)
	token := sign(nil, "RS256")
	assertSource(url, token, false)
	_, err = f.m.SaveBusinessAccount(f.ctx, management.BusinessAccount{DatabaseID: "default", Username: "employee", Name: "Employee", Active: true, BusinessUserID: 10, Permissions: []string{"query"}}, "employee-password", 0)
	must(t, err)
	assertSource(url, token, true)
	// Publishing a second source with the same provider must reuse the endpoint
	// while still requiring a separate, matching grant.
	original, err := f.c.Get("default")
	must(t, err)
	second := *original
	second.ID = "second"
	second.Name = "Second"
	second.MCPPath = "second"
	secondAuth := *original.Authentication
	secondProvider := *secondAuth.Provider
	secondProvider.ID = "second-oneid"
	secondProvider.Name = "Second database business authentication"
	secondPolicy := *secondAuth.Access
	secondPolicy.ProviderID = secondProvider.ID
	secondAuth.Provider = &secondProvider
	secondAuth.Access = &secondPolicy
	second.Authentication = &secondAuth
	created, err := f.c.Create(f.ctx, second, "")
	must(t, err)
	created.MCPEnabled = true
	created.Tools = append(created.Tools, "raw_query")
	must(t, f.c.Save(f.ctx, *created))
	must(t, f.m.MigrateOrganizations(f.ctx))
	p2, err := f.m.ResolveAuth(f.ctx, "DATABASE", "second")
	must(t, err)
	if p2.SpaceProfile("second") != p.SpaceProfile("default") {
		t.Fatal("matching providers must share a profile")
	}
	must(t, f.m.PublishSpaceAuth(f.ctx, org, "second", p2.SpaceProfile("second"), true))
	session := connectMCP(t, url, token)
	defer session.Close()
	listSecond := func(want bool) {
		t.Helper()
		out, e := callMCP(t, session, "list_sources", map[string]any{})
		must(t, e)
		raw, _ := json.Marshal(out)
		if strings.Contains(string(raw), "second") != want {
			t.Fatalf("second source visibility: %s", raw)
		}
	}
	listSecond(false)
	must(t, f.m.SaveSourceGrant(f.ctx, org, management.BusinessAccount{DatabaseID: "second", Username: "employee", BusinessUserID: 10, Permissions: []string{"query", "raw_query"}}, 0))
	listSecond(true)
	out, e := callMCP(t, session, "raw_query", map[string]any{"source_id": "second", "sql": "SELECT id FROM items"})
	if e == nil && !out.IsError {
		t.Fatal("source policy permission exceeded")
	}
	must(t, f.m.PublishSpaceAuth(f.ctx, org, "second", p2.SpaceProfile("second"), false))
	listSecond(false)
	assertSource(url, sign(map[string]any{"employee_id": 20}, "RS256"), false)
	probe(strings.Replace(url, "/spaces/"+org+"/", "/spaces/other/", 1), token, 404)
	publish(p, false)
	probe(url, token, 404)
	anonymous := configure("NONE", nil)
	anonURL := publish(anonymous, true)
	assertSource(anonURL, "", true)
	const secret = "test-profile-key-with-16-characters"
	t.Setenv("DATASCOPE_AUTH_PROFILE_KEY", secret)
	key := management.AuthProvider{ID: "key", Name: "API key", Type: "STATIC_TOKEN", Enabled: true, SecretEnv: "DATASCOPE_AUTH_PROFILE_KEY"}
	p = configure("TOKEN", &key)
	probe(anonURL, "", 404)
	url = publish(p, true)
	probe(url, "", 401)
	assertSource(url, secret, true)
	sso := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/userinfo" || r.Header.Get("Authorization") != "Bearer staff-login" {
			http.Error(w, "unauthorized", 401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"sub": "staff-10", "username": "employee", "employee_id": 10})
	}))
	defer sso.Close()
	cfg := enterpriseConfig(t, f, "OAUTH", sso.URL)
	enterprise := cfg.Providers[len(cfg.Providers)-1]
	p = configure("OAUTH", &enterprise)
	url = publish(p, true)
	probe(url, "wrong", 401)
	assertSource(url, "staff-login", true)
}

func TestSpaceOAuthAndAccountRealms(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	publish := func() string {
		t.Helper()
		p, e := f.m.ResolveAuth(f.ctx, "DATABASE", "default")
		must(t, e)
		key := p.SpaceProfile("default")
		must(t, f.m.PublishSpaceAuth(f.ctx, "legacy", "default", key, true))
		return env.resource + "/spaces/legacy/auth/" + key
	}
	verify := func(url, token string) {
		t.Helper()
		session := connectMCP(t, url, token)
		defer session.Close()
		out, e := callMCP(t, session, "query", map[string]any{"sql": "SELECT id FROM items ORDER BY id"})
		must(t, e)
		raw, _ := json.Marshal(out)
		if out.IsError || !strings.Contains(string(raw), `"row_count":2`) {
			t.Fatal(string(raw))
		}
	}
	url := publish()
	req, e := http.NewRequest("POST", url, nil)
	must(t, e)
	res, e := http.DefaultClient.Do(req)
	must(t, e)
	res.Body.Close()
	if res.StatusCode != 401 || !strings.Contains(res.Header.Get("WWW-Authenticate"), "oauth-protected-resource") {
		t.Fatal(res.Status, res.Header)
	}
	code, b := request(t, http.DefaultClient, "GET", strings.Replace(url, "/mcp/spaces/", "/.well-known/oauth-protected-resource/mcp/spaces/", 1), nil)
	if code != 200 || !strings.Contains(string(b), env.issuer+"/auth/databases/default") {
		t.Fatalf("metadata %d %s", code, b)
	}
	tokens, _, _ := employeeResourceTokens(t, env, "default", "employee-default-password", url)
	verify(url, tokens["access"])
	d, e := f.c.Get("default")
	must(t, e)
	d.Authentication = &catalog.Authentication{Type: "local", Access: &management.AuthPolicy{ID: "account", Name: "Account", Mode: "ACCOUNT", ProviderID: "business-account", Permissions: []string{"query"}}}
	must(t, f.c.Save(f.ctx, *d))
	url = publish()
	code, b = request(t, http.DefaultClient, "GET", env.issuer+"/auth/databases/default/login-info?space=legacy", nil)
	if code != 200 || !strings.Contains(string(b), url) {
		t.Fatalf("login info %d %s", code, b)
	}
	code, b = request(t, http.DefaultClient, "POST", env.issuer+"/auth/databases/default/token", map[string]string{"username": "E0001", "password": "employee-default-password", "resource": url})
	if code != 200 {
		t.Fatalf("login %d %s", code, b)
	}
	var token struct {
		Access string `json:"access_token"`
	}
	must(t, json.Unmarshal(b, &token))
	verify(url, token.Access)
}

func TestSpaceOneIDUsesBoundPlatformGrants(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	org := management.LegacyOrganization
	provider, sign := oneIDFixture(t)
	// Configure a global template even though neither source uses that provider.
	cfg, err := f.m.AuthConfig(f.ctx)
	must(t, err)
	cfg.Providers = append(cfg.Providers, provider)
	must(t, f.m.SaveAuthConfig(f.ctx, cfg))
	selected := management.ResolvedAuth{Policy: management.AuthPolicy{Mode: "ONEID"}, Provider: provider}
	enabled := true
	in := application.Input{OrganizationID: org, Enabled: &enabled, Source: "global/" + provider.ID, ID: selected.SpaceProfile("")}
	if _, err = f.app.Call(f.readerContext(), "configure_space_oneid", in); err == nil {
		t.Fatal("reader changed space authentication")
	}
	_, err = f.app.Call(f.ctx, "configure_space_oneid", in)
	must(t, err)
	// An existing platform username or matching employee number cannot bind a token.
	endpoint := env.resource + "/spaces/" + org
	probe := func(target, token string, want int) {
		t.Helper()
		req, e := http.NewRequest("POST", target, nil)
		must(t, e)
		req.Header.Set("Authorization", "Bearer "+token)
		res, e := http.DefaultClient.Do(req)
		must(t, e)
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s: got %d want %d", target, res.StatusCode, want)
		}
	}
	token := sign(map[string]any{"username": f.reader.Username}, "RS256")
	probe(endpoint, token, 401)
	_, err = f.m.DB.Exec("INSERT INTO PLATFORM_OIDC_IDENTITY(ISSUER_,SUBJECT_,USER_ID_,AUTO_CREATED_) VALUES(?,?,?,0)", provider.Issuer, "stable-employee", f.reader.ID)
	must(t, err)
	probe(endpoint, sign(map[string]any{"aud": "other"}, "RS256"), 401)
	oldToken, err := f.m.SpaceLogin(f.ctx, org, "E0001", "employee-default-password", 3600)
	must(t, err)
	probe(endpoint, oldToken, 401)
	probe(endpoint+"/auth/"+selected.SpaceProfile(""), token, 404)
	session := connectMCP(t, endpoint, token)
	defer session.Close()
	list := func(want bool) {
		t.Helper()
		out, e := callMCP(t, session, "list_sources", map[string]any{})
		must(t, e)
		data, _ := json.Marshal(out)
		if strings.Contains(string(data), "default") != want || strings.Contains(string(data), "second") {
			t.Fatal(string(data))
		}
	}
	// Give the same platform user real access in both spaces under the same
	// issuer/key. Their lists and direct tool calls must still be isolated.
	other, err := f.m.SourceOrganization(f.ctx, "second")
	must(t, err)
	err = f.m.ChangeMember(f.ctx, other, f.admin, f.reader.Username, "add_member")
	must(t, err)
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: "second", Permissions: []string{"query"}, BusinessUserID: 10}))
	must(t, f.m.SaveSpaceOneID(f.ctx, other, &provider))
	otherSession := connectMCP(t, env.resource+"/spaces/"+other, token)
	defer otherSession.Close()
	otherList, e := callMCP(t, otherSession, "list_sources", map[string]any{})
	must(t, e)
	otherRaw, _ := json.Marshal(otherList)
	if !strings.Contains(string(otherRaw), "second") || strings.Contains(string(otherRaw), "default") {
		t.Fatal(string(otherRaw))
	}

	list(true)
	out, e := callMCP(t, session, "query", map[string]any{"source_id": "second", "sql": "SELECT id FROM items"})
	if e == nil && !out.IsError {
		t.Fatal("cross-space call accepted")
	}
	out, e = callMCP(t, session, "query", map[string]any{"source_id": "default", "sql": "SELECT id FROM items ORDER BY id"})
	must(t, e)
	raw, _ := json.Marshal(out)
	if out.IsError || !strings.Contains(string(raw), `"row_count":2`) {
		t.Fatalf("row identity: %s", raw)
	}
	g, err := f.m.Grant(f.ctx, f.reader.ID, "default")
	must(t, err)
	g.Permissions = []string{"config.write", "action.write"}
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, g))
	list(false)
	g.Permissions = []string{"query"}
	g.BusinessUserID = 20
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, g))
	list(false)
	enabled = false
	_, err = f.app.Call(f.ctx, "configure_space_oneid", in)
	must(t, err)
	probe(endpoint, token, 401)
	old := connectMCP(t, endpoint, oldToken)
	defer old.Close()
}
