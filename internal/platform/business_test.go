package platform_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"datascope-server/internal/application"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"datascope-server/internal/managementmcp"
	"datascope-server/internal/mcpserver"
	"datascope-server/internal/oauth"
	"datascope-server/internal/rewrite"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type realmEnv struct {
	f                *fixture
	as               *httptest.Server
	ms               *httptest.Server
	issuer, resource string
	accounts         map[string]management.BusinessAccount
}

func setupRealms(t *testing.T) *realmEnv {
	t.Helper()
	f := setup(t)
	d, e := f.c.Get("default")
	must(t, e)
	d.Authentication = &catalog.Authentication{Type: "local", Label: "证券测试员工认证"}
	must(t, f.c.Save(f.ctx, *d))
	must(t, f.c.Add(f.ctx, catalog.Database{ID: "second", Name: "Second", Driver: "sqlite", Path: f.st.Path()}))
	other, e := f.c.Get("second")
	must(t, e)
	other.Config = d.Config
	other.MCPEnabled = true
	other.Tools = []string{"query", "list_tables", "raw_query", "search_knowledge", "read_knowledge"}
	must(t, f.c.Save(f.ctx, *other))
	d, e = f.c.Get("default")
	must(t, e)
	d.Tools = other.Tools
	must(t, f.c.Save(f.ctx, *d))
	secondSpace, err := f.m.CreateTeam(f.ctx, "Second team", f.admin.ID)
	must(t, err)
	_, err = f.m.DB.Exec("INSERT INTO ORG_SOURCE VALUES(?,?,?)", "second", secondSpace.ID, f.admin.ID)
	must(t, err)
	accounts := map[string]management.BusinessAccount{}
	for database, id := range map[string]int64{"default": 10, "second": 20} {
		account, e := f.m.SaveBusinessAccount(f.ctx, management.BusinessAccount{DatabaseID: database, Username: "E0001", Name: "Employee", BusinessUserID: id, Active: true, Permissions: []string{"query", "knowledge.read"}}, "employee-"+database+"-password", 0)
		must(t, e)
		accounts[database] = account
	}
	a := httptest.NewUnstartedServer(nil)
	m := httptest.NewUnstartedServer(nil)
	issuer := "http://" + a.Listener.Addr().String()
	resource := "http://" + m.Listener.Addr().String() + "/mcp"
	adminResource := issuer + "/mcp/admin"
	as, e := oauth.New(oauth.Config{Management: f.m, Catalog: f.c, Issuer: issuer, Resource: resource, KeyPath: filepath.Join(f.dir, "realm-key.pem"), ResourceAllowed: func(r string) bool { return r == adminResource || f.c.AllowsMCPResource(resource, r) }, DatabaseForResource: func(r string) (string, error) {
		if r == adminResource {
			return "", nil
		}
		for _, id := range []string{"default", "second"} {
			if r == resource+"/"+id {
				return id, nil
			}
		}
		return "", fmt.Errorf("unknown resource")
	}}, f.st)
	must(t, e)
	f.app.MCPBase = resource
	adminHandler, e := mcpserver.HTTPHandlerWithManagement(managementmcp.New(f.app), nil, "oauth", issuer, adminResource, "/mcp/admin", true, f.m, "")
	must(t, e)
	a.Config.Handler = as.Handler(adminHandler)
	a.Start()
	h, e := mcpserver.ManagedHTTPHandler(f.c, f.st, mcpserver.Options{Management: f.m, Application: f.app, AuthMode: "oauth"}, "oauth", issuer, resource, "/mcp")
	must(t, e)
	m.Config.Handler = h
	m.Start()
	t.Cleanup(func() { m.Close(); a.Close(); as.Close() })
	return &realmEnv{f: f, as: a, ms: m, issuer: issuer, resource: resource, accounts: accounts}
}
func formRequest(t *testing.T, client *http.Client, method, endpoint string, values url.Values) (int, http.Header, string) {
	t.Helper()
	var body io.Reader
	if values != nil {
		body = strings.NewReader(values.Encode())
	}
	req, e := http.NewRequest(method, endpoint, body)
	must(t, e)
	if values != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, e := client.Do(req)
	must(t, e)
	defer resp.Body.Close()
	b, e := io.ReadAll(resp.Body)
	must(t, e)
	return resp.StatusCode, resp.Header, string(b)
}
func employeeTokens(t *testing.T, env *realmEnv, database, password string) (map[string]string, string, url.Values) {
	t.Helper()
	return employeeResourceTokens(t, env, database, password, env.resource+"/"+database)
}
func employeeResourceTokens(t *testing.T, env *realmEnv, database, password, resource string) (map[string]string, string, url.Values) {
	t.Helper()
	realm := env.issuer + "/auth/databases/" + database
	status, b := request(t, http.DefaultClient, "POST", realm+"/oauth/register", map[string]any{"client_name": "Employee test", "redirect_uris": []string{"http://127.0.0.1/callback"}})
	if status != 201 {
		t.Fatalf("register %d: %s", status, b)
	}
	// redirect_uris is an array; only extract client_id.
	var registration struct {
		ID string `json:"client_id"`
	}
	must(t, json.Unmarshal(b, &registration))
	verifier := strings.Repeat("v", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	params := url.Values{"client_id": {registration.ID}, "redirect_uri": {"http://127.0.0.1/callback"}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {challenge}, "resource": {resource}, "state": {"employee-state"}}
	jar, e := cookiejar.New(nil)
	must(t, e)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	status, headers, body := formRequest(t, client, "GET", realm+"/oauth/authorize?"+params.Encode(), nil)
	if status != 200 || !strings.Contains(body, "登录并授权") {
		t.Fatalf("authorize %d: %s", status, body)
	}
	var nonce string
	endpoint, _ := url.Parse(realm + "/oauth/authorize")
	for _, cookie := range jar.Cookies(endpoint) {
		if strings.HasPrefix(cookie.Name, "oauth_login_") {
			nonce = cookie.Value
		}
	}
	if password == "employee-"+database+"-password" {
		// A failed submission must keep the same database authorization usable.
		status, headers, body = formRequest(t, client, "POST", realm+"/oauth/authorize", url.Values{"nonce": {nonce}, "emp_no": {"E0001"}, "password": {"incorrect-password"}})
		for _, want := range []string{`action="/auth/databases/` + database + `/oauth/authorize"`, `name="nonce" value="` + nonce + `"`, `value="E0001"`, "用户名或密码错误，请重新输入。"} {
			if !strings.Contains(body, want) {
				t.Fatalf("missing realm retry content %q: %s", want, body)
			}
		}
		if status != 401 || headers.Get("Location") != "" || headers.Get("Cache-Control") != "no-store" || strings.Contains(body, "incorrect-password") {
			t.Fatalf("invalid realm retry response: %d %s", status, body)
		}
	}
	status, headers, body = formRequest(t, client, "POST", realm+"/oauth/authorize", url.Values{"nonce": {nonce}, "emp_no": {"E0001"}, "password": {password}})
	if password != "employee-"+database+"-password" {
		if status != 401 {
			t.Fatalf("wrong realm credentials accepted: %d %s", status, body)
		}
		return nil, "", nil
	}
	if status != 303 {
		t.Fatalf("login %d: %s", status, body)
	}
	callback, e := url.Parse(headers.Get("Location"))
	must(t, e)
	if callback.Query().Get("iss") != realm || callback.Query().Get("state") != "employee-state" {
		t.Fatalf("wrong issuer/state: %s", callback)
	}
	exchange := url.Values{"client_id": {registration.ID}, "redirect_uri": {"http://127.0.0.1/callback"}, "grant_type": {"authorization_code"}, "code": {callback.Query().Get("code")}, "code_verifier": {verifier}, "resource": {resource}}
	status, _, body = formRequest(t, client, "POST", realm+"/oauth/token", exchange)
	if status != 200 {
		t.Fatalf("token %d: %s", status, body)
	}
	var tokens map[string]any
	must(t, json.Unmarshal([]byte(body), &tokens))
	result := map[string]string{"access": tokens["access_token"].(string), "refresh": tokens["refresh_token"].(string), "client": registration.ID}
	return result, realm, exchange
}
func directoryTestToken(t *testing.T, f *fixture, db, username string) string {
	t.Helper()
	org, err := f.m.SourceOrganization(f.ctx, db)
	must(t, err)
	if !f.m.Member(f.ctx, org, f.reader.ID) {
		must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "add_member"))
	}
	a, err := f.m.BusinessAccount(f.ctx, db, username)
	must(t, err)
	var perms []string
	for _, p := range a.Permissions {
		if p == "action" {
			p = "action.execute"
		}
		perms = append(perms, p)
	}
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: db, BusinessUserID: a.BusinessUserID, Permissions: perms}))
	token, err := f.m.IssueDirectoryToken(f.ctx, org, f.reader, "MCP client", 3600)
	must(t, err)
	return token
}
func spaceSession(t *testing.T, env *realmEnv, database string) *mcp.ClientSession {
	t.Helper()
	org, err := env.f.m.SourceOrganization(env.f.ctx, database)
	must(t, err)
	token := directoryTestToken(t, env.f, database, "E0001")
	return connectMCP(t, env.resource+"/spaces/"+org, token)
}

func TestIndependentSpaceAccounts(t *testing.T) {
	env := setupRealms(t)
	for db, want := range map[string]string{"default": `"row_count":2`, "second": `"row_count":1`} {
		session := spaceSession(t, env, db)
		out, err := callMCP(t, session, "query", map[string]any{"sql": "SELECT id FROM items ORDER BY id"})
		must(t, err)
		raw, _ := json.Marshal(out)
		if !strings.Contains(string(raw), want) {
			t.Fatal(string(raw))
		}
	}
	org, err := env.f.m.SourceOrganization(env.f.ctx, "second")
	must(t, err)
	if _, err = env.f.m.DirectoryTokenGrants(env.f.ctx, org, directoryTestToken(t, env.f, "default", "E0001")); err == nil {
		t.Fatal("credentials crossed spaces")
	}
}
func TestBusinessAccountManagementAndKnowledge(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	_, e := f.app.Call(f.readerContext(), "save_space_account", application.Input{OrganizationID: management.LegacyOrganization, Account: &management.BusinessAccount{DatabaseID: "default", Username: "evil", Name: "evil", BusinessUserID: 20}, Password: "a-long-password"})
	if e == nil {
		t.Fatal("reader created business identity")
	}
	knowledgeDescription1 := "员工业务知识"
	_, e = f.app.Call(f.ctx, "save_knowledge", application.Input{DatabaseID: "default", ID: "business-guide", Name: "查询指南", Description: &knowledgeDescription1, Content: "员工独立认证知识正文", Published: true})
	must(t, e)
	session := spaceSession(t, env, "default")
	defer session.Close()
	out, e := readKnowledgeMCP(t, session, "business-guide")
	must(t, e)
	raw, _ := json.Marshal(out)
	if !strings.Contains(string(raw), "员工独立认证知识正文") {
		t.Fatalf("knowledge unavailable: %s", raw)
	}
}

func TestBusinessRealmRevocationAndManagementBoundary(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	// The same name may also be a platform administrator's managed user, with
	// independent credentials and no implicit business credential fallback.
	_, e := f.m.CreateUser(f.ctx, "E0001", "Platform employee alias", "platform-alias-password")
	must(t, e)
	employeeTokens(t, env, "default", "platform-alias-password")
	tokens, realm, _ := employeeTokens(t, env, "default", "employee-default-password")
	a := env.accounts["default"]
	input := application.Input{OrganizationID: management.LegacyOrganization, DatabaseID: "default", Account: &a, Revision: int(a.AuthVersion)}
	a.DatabaseID = "second"
	if _, e = f.app.Call(f.ctx, "save_space_source_grant", input); e == nil {
		t.Fatal("cross-database account save accepted")
	}
	a = env.accounts["default"]
	a.Active = false
	_, e = f.m.SaveBusinessAccount(f.ctx, a, "", a.AuthVersion)
	must(t, e)
	code, _, _ := formRequest(t, &http.Client{Transport: bearer{token: tokens["access"]}}, "POST", env.resource+"/default", nil)
	if code != 404 {
		t.Fatal("retired source endpoint accepted token")
	}
	code, _, _ = formRequest(t, http.DefaultClient, "POST", realm+"/oauth/token", url.Values{"client_id": {tokens["client"]}, "grant_type": {"refresh_token"}, "refresh_token": {tokens["refresh"]}, "resource": {env.resource + "/default"}})
	if code != 400 {
		t.Fatal("disabled account retained refresh")
	}
	// Stale updates cannot overwrite a concurrent reset or permission change.
	if _, e = f.m.SaveBusinessAccount(f.ctx, a, "", a.AuthVersion); e == nil {
		t.Fatal("stale account revision accepted")
	}
}

func TestAuthenticationSettingsDoNotResurrectBusinessTokens(t *testing.T) {
	env := setupRealms(t)
	tokens, _, _ := employeeTokens(t, env, "default", "employee-default-password")
	d, e := env.f.c.Get("default")
	must(t, e)
	original := *d.Authentication
	d.Authentication.Label = "Temporary login label"
	must(t, env.f.c.Save(env.f.ctx, *d))
	d, e = env.f.c.Get("default")
	must(t, e)
	d.Authentication = &original
	must(t, env.f.c.Save(env.f.ctx, *d))
	code, _, _ := formRequest(t, &http.Client{Transport: bearer{token: tokens["access"]}}, "POST", env.resource+"/default", nil)
	if code != 404 {
		t.Fatal("retired source endpoint accepted token")
	}
}

func TestBusinessMCPRejectsPlatformAuthentication(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	d, e := f.c.Get("default")
	must(t, e)
	d.Authentication = &catalog.Authentication{Type: "platform"}
	if e = f.c.Save(f.ctx, *d); e == nil {
		t.Fatal("platform authentication configuration accepted")
	}
	if e = f.c.Add(f.ctx, catalog.Database{ID: "legacy", Name: "Legacy", Driver: "sqlite", Path: f.st.Path(), Authentication: d.Authentication}); e == nil {
		t.Fatal("new database accepted platform authentication")
	}
	// Omitting optional settings still uses business accounts and OAuth.
	d.Authentication = nil
	must(t, f.c.Save(f.ctx, *d))
	d, e = f.c.Get("default")
	must(t, e)
	if !d.LocalAuthentication() {
		t.Fatal("absent settings fell back to platform authentication")
	}
	session := spaceSession(t, env, "default")
	if _, e = session.ListTools(f.ctx, nil); e != nil {
		t.Fatal(e)
	}
	// Simulate a previously issued platform JWT with the correct key, issuer
	// and audience. It must be rejected even when the platform user has grants.
	issuer := d.AuthorizationIssuer(env.issuer)
	resource := env.resource + "/default"
	old, e := oauth.New(oauth.Config{Management: f.m, Issuer: issuer, Resource: resource, KeyPath: filepath.Join(f.dir, "realm-key.pem"), DatabaseForResource: func(string) (string, error) { return "", nil }}, nil)
	must(t, e)
	defer old.Close()
	token, e := old.SignEmployeeForResource(f.ctx, f.admin.ID, resource)
	must(t, e)
	for _, c := range []*catalog.Catalog{f.c, nil} {
		verifier := &oauth.Verifier{Management: f.m, Catalog: c, Issuer: issuer, Resource: resource, DatabaseID: d.ID}
		if _, e = verifier.Verify(f.ctx, token, nil); e == nil {
			t.Fatal("platform token accepted by business MCP")
		}
	}
}

func TestBusinessEmployeeDirectoryValidation(t *testing.T) {
	f := setup(t)
	db, e := sql.Open("sqlite", f.st.Path())
	must(t, e)
	defer db.Close()
	_, e = db.Exec(`CREATE TABLE roles(id INTEGER PRIMARY KEY,code TEXT,name TEXT);
 CREATE TABLE employees(employee_id INTEGER PRIMARY KEY,emp_no TEXT,name TEXT,role_id INTEGER,branch_code TEXT,department_code TEXT,status TEXT);
 INSERT INTO roles VALUES(1,'MANAGER','客户经理');
 INSERT INTO employees VALUES(1,'E0001','在职员工',1,NULL,NULL,'active'),(2,'E0002','离职员工',1,NULL,NULL,'resigned');`)
	must(t, e)
	configured, e := f.c.Get("default")
	must(t, e)
	configured.Config.Tables = append(configured.Config.Tables, &rewrite.Policy{Table: "roles", Scheme: "CUSTOM", Passthrough: true}, &rewrite.Policy{Table: "employees", Scheme: "CUSTOM", Passthrough: true})
	configured.Authentication = &catalog.Authentication{Type: "local", EmployeeDirectory: true}
	must(t, f.c.Save(f.ctx, *configured))
	for _, account := range []management.BusinessAccount{
		{DatabaseID: "default", Username: "E0001", Name: "在职员工", BusinessUserID: 1, Active: true, Permissions: []string{"query"}},
		{DatabaseID: "default", Username: "E0002", Name: "离职员工", BusinessUserID: 2, Active: false, Permissions: []string{"query"}},
	} {
		_, e = f.m.SaveBusinessAccount(f.ctx, account, "initial-employee-password", 0)
		must(t, e)
	}
	d, e := f.c.Get("default")
	must(t, e)
	if !d.LocalAuthentication() || !d.Authentication.EmployeeDirectory {
		t.Fatal("demo realm not migrated")
	}
	a, e := f.m.AuthenticateBusiness(f.ctx, "default", "E0001", "initial-employee-password")
	must(t, e)
	if a.BusinessUserID != 1 {
		t.Fatal("wrong employee mapping")
	}
	d.Config = nil
	if _, e = f.c.BusinessAccount(f.ctx, d, "E0001"); e != nil {
		t.Fatal("employee authentication depends on query configuration", e)
	}
	if _, e = f.m.ByUsername(f.ctx, "E0001"); e == nil {
		t.Fatal("demo employee imported into platform users")
	}
	if _, e = f.c.BusinessAccount(f.ctx, d, "E0002"); e == nil {
		t.Fatal("resigned employee accepted")
	}
	_, e = f.m.SaveBusinessAccount(f.ctx, a, "changed-employee-password", a.AuthVersion)
	must(t, e)
	_, e = f.m.AuthenticateBusiness(f.ctx, "default", "E0001", "changed-employee-password")
	must(t, e)
	_, e = db.Exec("UPDATE employees SET status='resigned' WHERE employee_id=1")
	must(t, e)
	if _, e = f.c.BusinessAccount(f.ctx, d, "E0001"); e == nil {
		t.Fatal("employee resignation not applied live")
	}
}

func TestRootAuthorizationRoutesToConfiguredDatabaseRealm(t *testing.T) {
	env := setupRealms(t)
	status, body := request(t, http.DefaultClient, "POST", env.issuer+"/oauth/register", map[string]any{"redirect_uris": []string{"http://127.0.0.1/callback"}})
	if status != 201 {
		t.Fatalf("register: %d %s", status, body)
	}
	var client struct {
		ID string `json:"client_id"`
	}
	must(t, json.Unmarshal(body, &client))
	params := url.Values{"client_id": {client.ID}, "redirect_uri": {"http://127.0.0.1/callback"}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {strings.Repeat("a", 43)}, "resource": {env.resource + "/default"}, "state": {"preserve-state"}}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	status, headers, _ := formRequest(t, noRedirect, "GET", env.issuer+"/oauth/authorize?"+params.Encode(), nil)
	if status != 303 {
		t.Fatalf("root did not route employee login: %d", status)
	}
	target, e := url.Parse(headers.Get("Location"))
	must(t, e)
	if target.Scheme+"://"+target.Host+target.Path != env.issuer+"/auth/databases/default/oauth/authorize" || target.RawQuery != params.Encode() {
		t.Fatalf("wrong realm or lost parameters: %s", target)
	}
	status, _, _ = formRequest(t, noRedirect, "GET", env.issuer+"/auth/databases/second/oauth/authorize?"+params.Encode(), nil)
	if status != 400 {
		t.Fatalf("realm accepted another database resource: %d", status)
	}
}
