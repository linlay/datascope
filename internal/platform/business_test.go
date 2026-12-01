package platform_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
		account, e := seedSourceIdentity(f.m, f.ctx, management.BusinessAccount{DatabaseID: database, Username: "E0001", Name: "Employee", BusinessUserID: id, Active: true, Permissions: []string{"query", "knowledge.read"}}, 0)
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

// seedSourceIdentity represents a pre-existing grant for isolation and revocation tests.
func seedSourceIdentity(m *management.Store, ctx context.Context, a management.BusinessAccount, revision int64) (management.BusinessAccount, error) {
	if err := m.MigrateOrganizations(ctx); err != nil {
		return a, err
	}
	org, err := m.SourceOrganization(ctx, a.DatabaseID)
	if err != nil {
		return a, err
	}
	tx, err := m.DB.BeginTx(ctx, nil)
	if err != nil {
		return a, err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO SPACE_ACCOUNT(ORG_,USERNAME_,NAME_,HASH_,ACTIVE_) VALUES(?,?,?,'!',?) ON CONFLICT(ORG_,USERNAME_) DO UPDATE SET NAME_=excluded.NAME_,ACTIVE_=excluded.ACTIVE_ RETURNING ID_`, org, a.Username, a.Name, a.Active).Scan(&id)
	if err != nil {
		return a, err
	}
	permissions, err := json.Marshal(a.Permissions)
	if err != nil {
		return a, err
	}
	if revision == 0 {
		_, err = tx.ExecContext(ctx, "INSERT INTO SPACE_SOURCE_GRANT(ACCOUNT_,SOURCE_,SUBJECT_,PERMISSIONS_) VALUES(?,?,?,?)", id, a.DatabaseID, a.BusinessUserID, string(permissions))
	} else {
		var result sql.Result
		result, err = tx.ExecContext(ctx, "UPDATE SPACE_SOURCE_GRANT SET SUBJECT_=?,PERMISSIONS_=?,VERSION_=VERSION_+1 WHERE ACCOUNT_=? AND SOURCE_=? AND VERSION_=?", a.BusinessUserID, string(permissions), id, a.DatabaseID, revision)
		if err == nil {
			n, e := result.RowsAffected()
			if e != nil || n != 1 {
				return a, fmt.Errorf("stale fixture grant")
			}
		}
	}
	if err != nil {
		return a, err
	}
	if err = tx.Commit(); err != nil {
		return a, err
	}
	return m.BusinessAccount(ctx, a.DatabaseID, a.Username)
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
		_, e = seedSourceIdentity(f.m, f.ctx, account, 0)
		must(t, e)
	}
	d, e := f.c.Get("default")
	must(t, e)
	if !d.LocalAuthentication() || !d.Authentication.EmployeeDirectory {
		t.Fatal("demo realm not migrated")
	}
	a, e := f.m.BusinessAccount(f.ctx, "default", "E0001")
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
	_, e = seedSourceIdentity(f.m, f.ctx, a, a.AuthVersion)
	must(t, e)
	_, e = f.m.BusinessAccount(f.ctx, "default", "E0001")
	must(t, e)
	_, e = db.Exec("UPDATE employees SET status='resigned' WHERE employee_id=1")
	must(t, e)
	if _, e = f.c.BusinessAccount(f.ctx, d, "E0001"); e == nil {
		t.Fatal("employee resignation not applied live")
	}
}

func TestRetiredDatabaseRealmRejectsCredentials(t *testing.T) {
	env := setupRealms(t)
	for _, route := range []string{"register", "authorize", "token"} {
		code, _, _ := formRequest(t, http.DefaultClient, "POST", env.issuer+"/auth/databases/default/oauth/"+route, url.Values{"username": {"E0001"}, "password": {"employee-default-password"}})
		if code != 404 {
			t.Fatalf("%s returned %d", route, code)
		}
	}
}
