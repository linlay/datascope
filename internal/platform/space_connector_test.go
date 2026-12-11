package platform_test

import (
	"datascope-server/internal/adminapi"
	"datascope-server/internal/application"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"datascope-server/internal/mcpserver"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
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
	api := httptest.NewServer(adminapi.PlatformHandler(f.app, http.NotFoundHandler()))
	defer api.Close()
	code, body := request(t, http.DefaultClient, "POST", api.URL+"/api/spaces/"+org+"/token", map[string]any{"username": "retired", "password": "space-password", "expires_in": 3600})
	if code != 410 {
		t.Fatalf("retired credential issuer: %d %s", code, body)
	}
	for db, row := range map[string]int64{"default": 10, "other": 20} {
		must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: db, BusinessUserID: row, Permissions: []string{"query"}}))
	}
	token, err := f.m.IssueDirectoryToken(f.ctx, org, f.reader, "client", 3600)
	must(t, err)
	h, err := mcpserver.ManagedHTTPHandler(f.c, f.st, mcpserver.Options{Management: f.m, Application: f.app}, "none", "", "", "/mcp")
	must(t, err)
	srv := httptest.NewServer(h)
	defer srv.Close()
	session := connectMCP(t, srv.URL+"/mcp/spaces/"+org, token)
	defer session.Close()
	for id, want := range map[string]string{"default": `"row_count":2`, "other": `"row_count":1`} {
		out, e := callMCP(t, session, "query", map[string]any{"source_id": id, "sql": "SELECT id FROM items ORDER BY id"})
		must(t, e)
		raw, _ := json.Marshal(out)
		if !strings.Contains(string(raw), want) {
			t.Fatalf("%s: %s", id, raw)
		}
	}
	if _, err = f.m.DirectoryTokenGrants(f.ctx, "another-space", token); err == nil {
		t.Fatal("cross-space token accepted")
	}
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: "default"}))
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
	must(t, f.m.DisableUser(f.ctx, f.reader.ID))
	if _, err = session.ListTools(f.ctx, nil); err == nil {
		t.Fatal("disabled account retained access")
	}
}

func TestSpaceOneIDUsesBoundPlatformGrants(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	org := management.LegacyOrganization
	provider, sign := oneIDFixture(t)
	var err error
	in := application.Input{OrganizationID: org, SpaceAuthentication: &management.SpaceAuthentication{Mode: "ONEID", AuthProvider: provider}}
	if _, err = f.app.Call(f.readerContext(), "configure_space_authentication", in); err == nil {
		t.Fatal("reader changed space authentication")
	}
	_, err = f.app.Call(f.ctx, "configure_space_authentication", in)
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
	_, err = f.m.DB.Exec("INSERT INTO OIDC_ACCOUNT(ISSUER_,SUBJECT_,USER_ID_) VALUES(?,?,?)", provider.Issuer, "stable-employee", f.reader.ID)
	must(t, err)
	probe(endpoint, sign(map[string]any{"aud": "other"}, "RS256"), 401)
	oldToken := "retired-space-credential"
	probe(endpoint, oldToken, 401)
	probe(endpoint+"/auth/source", token, 404)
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
	in.SpaceAuthentication = &management.SpaceAuthentication{Mode: "ACCOUNT", AuthProvider: management.AuthProvider{ID: "personal", Name: "personal", Type: "BUSINESS_ACCOUNT", Enabled: true}}
	_, err = f.app.Call(f.ctx, "configure_space_authentication", in)
	must(t, err)
	probe(endpoint, token, 401)
	probe(endpoint, oldToken, 401)
}
func TestIndependentSpaceAuthentication(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	org := management.LegacyOrganization
	endpoint := env.resource + "/spaces/" + org
	apply := func(cfg management.SpaceAuthentication) management.SpaceAuthentication {
		t.Helper()
		input := application.Input{OrganizationID: org, SpaceAuthentication: &cfg}
		if _, err := f.app.Call(f.readerContext(), "configure_space_authentication", input); err == nil {
			t.Fatal("reader configured authentication")
		}
		_, err := f.app.Call(f.ctx, "configure_space_authentication", input)
		must(t, err)
		saved, err := f.m.SpaceAuthentication(f.ctx, org)
		must(t, err)
		return *saved
	}
	sources := func(token string, want bool) {
		t.Helper()
		session := connectMCP(t, endpoint, token)
		defer session.Close()
		out, err := callMCP(t, session, "list_sources", map[string]any{})
		must(t, err)
		raw, _ := json.Marshal(out)
		if strings.Contains(string(raw), "default") != want || strings.Contains(string(raw), "second") {
			t.Fatalf("unexpected sources %s", raw)
		}
	}
	anonymous := apply(management.SpaceAuthentication{Mode: "NONE"})
	sources("", false)
	accounts, err := f.m.SpaceAccounts(f.ctx, org)
	must(t, err)
	var name string
	for _, a := range accounts {
		if a.ID == anonymous.ServiceAccountID && a.Service {
			name = a.Username
			if err := func() error {
				_, err := f.app.Call(f.ctx, "save_space_account", application.Input{OrganizationID: org, Password: "new-password"})
				return err
			}(); err == nil {
				t.Fatal("set a service password")
			}
		}
	}
	if name == "" {
		t.Fatal("missing dedicated principal")
	}
	must(t, f.m.SaveSourceGrant(f.ctx, org, management.BusinessAccount{Username: name, DatabaseID: "default", Permissions: []string{"query"}, BusinessUserID: 10}, 0))
	sources("", true)
	cfg := apply(management.SpaceAuthentication{Mode: "TOKEN", ServiceAccountID: anonymous.ServiceAccountID, AuthProvider: management.AuthProvider{ID: "key", Type: "STATIC_TOKEN", Name: "Key", Enabled: true}})
	if cfg.ServiceAccountID == anonymous.ServiceAccountID {
		t.Fatal("shared anonymous principal")
	}
	key, err := f.m.SpaceAPIKey(f.ctx, org, true)
	must(t, err)
	sources(key, false)
	keys, err := f.m.SpaceAccounts(f.ctx, org)
	must(t, err)
	for _, a := range keys {
		if a.ID == cfg.ServiceAccountID {
			must(t, f.m.SaveSourceGrant(f.ctx, org, management.BusinessAccount{Username: a.Username, DatabaseID: "default", Permissions: []string{"query"}, BusinessUserID: 20}, 0))
		}
	}
	sources(key, true)
	next, err := f.m.SpaceAPIKey(f.ctx, org, true)
	must(t, err)
	if _, err = f.m.SpaceConnectorGrants(f.ctx, org, cfg, key); err == nil {
		t.Fatal("rotated key accepted")
	}
	key = next
	_, err = f.m.SpaceAPIKey(f.ctx, org, false)
	must(t, err)
	if _, err = f.m.SpaceConnectorGrants(f.ctx, org, cfg, key); err == nil {
		t.Fatal("revoked key accepted")
	}
	apply(management.SpaceAuthentication{Mode: "ACCOUNT", AuthProvider: management.AuthProvider{ID: "personal", Type: "BUSINESS_ACCOUNT", Name: "Personal", Enabled: true}})
	oldToken := "retired-space-credential"
	if _, err = f.m.SpaceConnectorGrants(f.ctx, org, management.SpaceAuthentication{Mode: "ACCOUNT"}, oldToken); err == nil {
		t.Fatal("legacy token accepted by directory mode")
	}
	token, err := f.m.IssueDirectoryToken(f.ctx, org, f.reader, "test", 3600)
	must(t, err)
	sources(token, true)
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/userinfo" || r.Header.Get("Authorization") != "Bearer external-token" {
			http.Error(w, "denied", 401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"sub": "employee-sub", "employee_id": 10})
	}))
	defer idp.Close()
	apply(management.SpaceAuthentication{Mode: "OAUTH", AuthProvider: management.AuthProvider{ID: "sso", Name: "Enterprise", Type: "ENTERPRISE_OAUTH", Enabled: true, Issuer: idp.URL, AuthorizeURL: idp.URL + "/authorize", TokenURL: idp.URL + "/token", UserInfoURL: idp.URL + "/userinfo", ClientID: "client"}})
	_, err = f.m.DB.Exec("INSERT INTO OIDC_ACCOUNT(ISSUER_,SUBJECT_,USER_ID_) VALUES(?,?,?)", idp.URL, "employee-sub", f.reader.ID)
	must(t, err)
	meta := strings.Replace(endpoint, "/mcp/", "/.well-known/oauth-protected-resource/mcp/", 1)
	status, data := request(t, http.DefaultClient, "GET", meta, nil)
	if status != 200 || !strings.Contains(string(data), idp.URL) {
		t.Fatalf("metadata %d %s", status, data)
	}
	sources("external-token", true)
}
func TestDefaultSpaceToken(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	org, err := f.m.SourceOrganization(f.ctx, "second")
	must(t, err)
	must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "add_member"))
	token, err := f.m.DefaultPersonalToken(f.ctx, org, f.reader)
	must(t, err)
	same, err := f.m.DefaultPersonalToken(f.ctx, org, f.reader)
	must(t, err)
	rows, err := f.m.SpaceCredentials(f.ctx, org, f.reader)
	must(t, err)
	if same != token || len(rows) != 1 || rows[0].Expires != 0 {
		t.Fatal("expected one reusable permanent token")
	}
	_, err = f.m.DirectoryTokenGrants(f.ctx, org, token)
	must(t, err)
	must(t, f.m.RevokeSpaceCredential(f.ctx, org, f.reader, rows[0].ID))
	replacement, err := f.m.DefaultPersonalToken(f.ctx, org, f.reader)
	must(t, err)
	if _, err = f.m.DirectoryTokenGrants(f.ctx, org, token); err == nil || replacement == token {
		t.Fatal("revoked token accepted")
	}
}

func TestDirectoryTokenLifecycleAndSpaceDelegation(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	org, err := f.m.SourceOrganization(f.ctx, "second")
	must(t, err)
	must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "add_member"))
	grant := management.Grant{DatabaseID: "second", UserID: f.reader.ID, BusinessUserID: 20, Permissions: []string{"query", "grant", "action.write"}}
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, grant))
	issue := func(name string) string {
		t.Helper()
		v, err := f.app.Call(f.readerContext(), "issue_personal_token", application.Input{OrganizationID: org, Name: name})
		must(t, err)
		return v.(map[string]string)["access_token"]
	}
	first, second := issue("client-a"), issue("client-b")
	session := connectMCP(t, env.resource+"/spaces/"+org, second)
	out, err := callMCP(t, session, "list_sources", map[string]any{})
	must(t, err)
	raw, _ := json.Marshal(out)
	if !strings.Contains(string(raw), "second") || strings.Contains(string(raw), "default") {
		t.Fatal(string(raw))
	}
	rows, err := f.m.SpaceCredentials(f.ctx, org, f.reader)
	must(t, err)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	for _, row := range rows {
		if row.Name == "client-a" {
			if row.Expires-row.Created != 3600 {
				t.Fatal(row)
			}
			must(t, f.m.RevokeSpaceCredential(f.ctx, org, f.reader, row.ID))
		}
	}
	if _, err = f.m.DirectoryTokenGrants(f.ctx, org, first); err == nil {
		t.Fatal("revoked token accepted")
	}
	if _, err = f.m.DirectoryTokenGrants(f.ctx, management.LegacyOrganization, second); err == nil {
		t.Fatal("cross-space token accepted")
	}
	active, err := f.m.DirectoryTokenGrants(f.ctx, org, second)
	must(t, err)
	if len(active) != 1 || active[0].BusinessUserID != 20 {
		t.Fatal(active)
	}
	diag := application.Input{DatabaseID: "second", OrganizationID: org, UserID: f.reader.ID}
	v, err := f.app.Call(f.ctx, "check_space_access", diag)
	must(t, err)
	if !strings.Contains(strings.Join(v.([]string), " "), "可列出") {
		t.Fatal(v)
	}
	if _, err = f.app.Call(f.readerContext(), "check_space_access", diag); err == nil {
		t.Fatal("member ran admin diagnosis")
	}
	grant.Permissions = []string{"grant", "action.write"}
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, grant))
	active, err = f.m.DirectoryTokenGrants(f.ctx, org, second)
	must(t, err)
	if len(active) != 0 {
		t.Fatal(active)
	}
	must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "transfer_organization"))
	if !f.m.Can(f.ctx, f.reader.ID, "second", "action.execute") || f.m.Can(f.ctx, f.reader.ID, "default", "action.execute") {
		t.Fatal("owner permissions escaped space")
	}
	config := application.Input{OrganizationID: org, SpaceAuthentication: &management.SpaceAuthentication{Mode: "TOKEN", AuthProvider: management.AuthProvider{ID: "key", Name: "Key", Enabled: true, Type: "STATIC_TOKEN"}}}
	_, err = f.app.Call(f.readerContext(), "configure_space_authentication", config)
	must(t, err)
	_, err = f.app.Call(f.readerContext(), "rotate_space_api_key", config)
	must(t, err)
	accounts, err := f.m.SpaceAccounts(f.ctx, org)
	must(t, err)
	if len(accounts) != 1 {
		t.Fatal(accounts)
	}
	in := application.Input{OrganizationID: org, DatabaseID: "second", Account: &management.BusinessAccount{Username: accounts[0].Username, DatabaseID: "second", Permissions: []string{"action"}}}
	config.OrganizationID = management.LegacyOrganization
	if _, err = f.app.Call(f.readerContext(), "configure_space_authentication", config); err == nil {
		t.Fatal("changed another space")
	}
	config.OrganizationID = org
	config.SpaceAuthentication = &management.SpaceAuthentication{Mode: "ACCOUNT", AuthProvider: management.AuthProvider{ID: "personal", Name: "Personal", Enabled: true, Type: "BUSINESS_ACCOUNT"}}
	_, err = f.app.Call(f.readerContext(), "configure_space_authentication", config)
	must(t, err)
	_, err = f.app.Call(f.readerContext(), "save_space_source_grant", in)
	must(t, err)
	ownerGrants, err := f.m.DirectoryTokenGrants(f.ctx, org, second)
	must(t, err)
	if len(ownerGrants) != 1 || !slices.Contains(ownerGrants[0].Permissions, "action") {
		t.Fatal("owner did not inherit business capabilities", ownerGrants)
	}
	must(t, f.m.ChangeMember(f.ctx, org, f.reader, f.admin.Username, "transfer_organization"))
	if _, err = f.app.Call(f.readerContext(), "configure_space_authentication", config); err == nil {
		t.Fatal("former owner managed space")
	}
	if f.m.Can(f.ctx, f.reader.ID, "second", "action.execute") {
		t.Fatal("former owner retained implicit permission")
	}
	must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "remove_member"))
	must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "add_member"))
	if _, err = f.m.DirectoryTokenGrants(f.ctx, org, second); err == nil {
		t.Fatal("token resurrected after rejoining")
	}
	third := issue("post-rejoin")
	must(t, f.m.DisableUser(f.ctx, f.reader.ID))
	if _, err = f.m.DirectoryTokenGrants(f.ctx, org, third); err == nil {
		t.Fatal("disabled user retained token")
	}
}

func TestChatConnectorMemberAccess(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	org := management.LegacyOrganization
	in := application.Input{OrganizationID: org}
	endpoint := fmt.Sprintf("%s/spaces/%s/member/%d", env.resource, org, f.reader.ID)
	other, err := f.m.SourceOrganization(f.ctx, "second")
	must(t, err)
	if _, err = f.app.Call(f.readerContext(), "space_chat_connector", application.Input{OrganizationID: other}); err == nil {
		t.Fatal("nonmember received connector details")
	}
	for _, mode := range []string{"NONE", "TOKEN"} {
		cfg := management.SpaceAuthentication{Mode: mode}
		if mode == "TOKEN" {
			cfg.AuthProvider = management.AuthProvider{ID: "key", Name: "Key", Type: "STATIC_TOKEN", Enabled: true}
		}
		must(t, f.m.SaveSpaceAuthentication(f.ctx, org, &cfg))
		details, err := f.app.Call(f.readerContext(), "space_chat_connector", in)
		must(t, err)
		info := details.(map[string]string)
		if info["mode"] != "ACCOUNT" || info["mcp_endpoint"] != endpoint || info["auto_authorize_space"] != org {
			t.Fatal(info)
		}
		code, _ := request(t, http.DefaultClient, "POST", endpoint, nil)
		if code != 401 {
			t.Fatalf("%s anonymous access: %d", mode, code)
		}
		token, err := f.m.DefaultPersonalToken(f.ctx, org, f.reader)
		must(t, err)
		otherToken, err := f.m.DefaultPersonalToken(f.ctx, org, f.admin)
		must(t, err)
		req, err := http.NewRequest("POST", endpoint, nil)
		must(t, err)
		req.Header.Set("Authorization", "Bearer "+otherToken)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		res.Body.Close()
		if res.StatusCode != 401 {
			t.Fatalf("another member token returned %d", res.StatusCode)
		}
		must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: "default", BusinessUserID: 10, Permissions: []string{"query"}}))
		session := connectMCP(t, endpoint, token)
		out, err := callMCP(t, session, "query", map[string]any{"source_id": "default", "sql": "SELECT id FROM items ORDER BY id"})
		must(t, err)
		raw, _ := json.Marshal(out)
		if out.IsError || !strings.Contains(string(raw), `"row_count":2`) {
			t.Fatal(string(raw))
		}
		must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: "default"}))
		out, err = callMCP(t, session, "list_sources", map[string]any{})
		must(t, err)
		raw, _ = json.Marshal(out)
		if strings.Contains(string(raw), "default") {
			t.Fatal(string(raw))
		}
		session.Close()
	}
}

func TestChatOAuthReusesLoginAndChecksLivePermissions(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	org := management.LegacyOrganization
	var issuer string
	subject := "employee"
	userInfoCalls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			if r.Header.Get("Authorization") != "" {
				t.Error("discovery received credentials")
			}
			json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "userinfo_endpoint": issuer + "/userinfo"})
		case "/userinfo":
			userInfoCalls++
			if r.Header.Get("Authorization") != "Bearer login-access" {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"sub": subject, "employee_id": 10})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	issuer = provider.URL
	must(t, f.m.SavePlatformOIDC(f.ctx, management.PlatformOIDCConfig{Issuer: issuer, ClientID: "web", Enabled: true}))
	cfg := management.SpaceAuthentication{Mode: "OAUTH", AuthProvider: management.AuthProvider{ID: "enterprise", Name: "Enterprise", Type: "ENTERPRISE_OAUTH", Enabled: true, Issuer: issuer, UserInfoURL: issuer + "/userinfo", AuthorizeURL: issuer + "/authorize", TokenURL: issuer + "/token", ClientID: "space"}}
	must(t, f.m.SaveSpaceAuthentication(f.ctx, org, &cfg))
	_, err := f.m.DB.Exec("INSERT INTO OIDC_ACCOUNT(ISSUER_,SUBJECT_,USER_ID_) VALUES(?,?,?)", issuer, subject, f.reader.ID)
	must(t, err)
	v, err := f.app.Call(f.readerContext(), "space_chat_connector", application.Input{OrganizationID: org})
	must(t, err)
	details := v.(map[string]string)
	if details["session_auth"] != "oauth" || details["mode"] != "ACCOUNT" || details["auto_authorize_space"] != org {
		t.Fatal(details)
	}
	login := management.SessionCredentials{IDToken: "login-id", AccessToken: "login-access", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	altered := cfg
	altered.UserInfoURL = issuer + "/other"
	if _, err = f.m.ChatOAuthCredential(f.ctx, org, altered, f.reader, login); err == nil || userInfoCalls != 0 {
		t.Fatal("untrusted UserInfo accepted")
	}
	bearer, err := f.m.ChatOAuthCredential(f.ctx, org, cfg, f.reader, login)
	must(t, err)
	if bearer == login.AccessToken {
		t.Fatal("raw platform token returned")
	}
	if _, err = f.m.ChatOAuthGrants(f.ctx, org, cfg, f.admin.ID, bearer); err == nil {
		t.Fatal("token crossed member boundary")
	}
	if _, err = f.m.ChatOAuthGrants(f.ctx, org, altered, f.reader.ID, bearer); err == nil {
		t.Fatal("token crossed policy boundary")
	}
	session := connectMCP(t, details["mcp_endpoint"], bearer)
	defer session.Close()
	result, err := callMCP(t, session, "query", map[string]any{"source_id": "default", "sql": "SELECT id FROM items ORDER BY id"})
	must(t, err)
	data, _ := json.Marshal(result)
	if result.IsError || !strings.Contains(string(data), `"row_count":2`) {
		t.Fatal(string(data))
	}
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: "default"}))
	result, err = callMCP(t, session, "list_sources", map[string]any{})
	must(t, err)
	data, _ = json.Marshal(result)
	if strings.Contains(string(data), "default") {
		t.Fatal("revoked grant visible")
	}
	subject = "different-employee"
	if _, err = f.m.ChatOAuthGrants(f.ctx, org, cfg, f.reader.ID, bearer); err == nil {
		t.Fatal("changed UserInfo subject accepted")
	}
}

func TestCuteJMemberEndpoint(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	p, sign := oneIDFixture(t)
	cfg := management.CuteJConfig{Enabled: true, ClientID: p.Audience, Issuer: p.Issuer, JWKSURL: p.JWKSURL}
	input := application.Input{OrganizationID: management.LegacyOrganization, CuteJ: &cfg}
	if _, err := f.app.Call(f.readerContext(), "save_cutej_settings", input); err == nil {
		t.Fatal("member configured cuteJ")
	}
	if _, err := f.app.Call(f.readerContext(), "space_cutej_connector", input); err == nil {
		t.Fatal("unconfigured connector available")
	}
	_, err := f.app.Call(f.ctx, "save_cutej_settings", input)
	must(t, err)
	result, err := f.app.Call(f.readerContext(), "space_cutej_connector", input)
	must(t, err)
	endpoint := result.(map[string]string)["mcp_endpoint"]
	_, err = f.m.DB.Exec("INSERT INTO OIDC_ACCOUNT(ISSUER_,SUBJECT_,USER_ID_) VALUES(?,?,?)", p.Issuer, "stable-employee", f.reader.ID)
	must(t, err)
	token := sign(nil, "RS256")
	if _, err = f.m.CuteJGrants(f.ctx, input.OrganizationID, f.admin.ID, token); err == nil {
		t.Fatal("token accepted for different member")
	}
	if _, err = f.m.CuteJGrants(f.ctx, input.OrganizationID, f.reader.ID, sign(map[string]any{"aud": "web"}, "RS256")); err == nil {
		t.Fatal("unexpected audience accepted")
	}
	session := connectMCP(t, endpoint, token)
	defer session.Close()
	out, err := callMCP(t, session, "query", map[string]any{"source_id": "default", "sql": "SELECT id FROM items ORDER BY id"})
	must(t, err)
	data, _ := json.Marshal(out)
	if out.IsError || !strings.Contains(string(data), `"row_count":2`) {
		t.Fatal(string(data))
	}
	cfg.Enabled = false
	_, err = f.app.Call(f.ctx, "save_cutej_settings", input)
	must(t, err)
	if _, err = session.ListTools(f.ctx, nil); err == nil {
		t.Fatal("disabled connector still accessible")
	}
}
