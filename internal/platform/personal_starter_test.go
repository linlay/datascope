package platform_test

import (
	"bytes"
	"datascope-server/internal/management"
	"datascope-server/internal/mcpserver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"datascope-server/internal/application"
)

func TestPersonalStarterWorkspace(t *testing.T) {
	f := setup(t)
	srv := api(t, f)
	ensure := func(client *http.Client) *application.DatabaseView {
		t.Helper()
		status, body := request(t, client, "POST", srv.URL+"/api/management/call", map[string]any{"action": "ensure_personal_database", "arguments": map[string]any{}})
		if status != 200 {
			t.Fatalf("ensure: %d %s", status, body)
		}
		var d *application.DatabaseView
		must(t, json.Unmarshal(body, &d))
		return d
	}
	if ensure(login(t, srv.URL, "reader", "reader-test-password")) != nil {
		t.Fatal("provisioned despite existing access")
	}
	handler, err := mcpserver.ManagedHTTPHandler(f.c, f.st, mcpserver.Options{Management: f.m, Application: f.app}, "none", "", "", "/mcp")
	must(t, err)
	mcp := httptest.NewServer(handler)
	defer mcp.Close()
	var first string
	for _, name := range []string{"starter1", "starter2"} {
		_, err := f.m.CreateUser(f.ctx, name, name, "new-user-password")
		must(t, err)
		client := login(t, srv.URL, name, "new-user-password")
		d := ensure(client)
		if d == nil || d.ID == first || d.ID == "" || ensure(client) != nil {
			t.Fatal("expected a single independent database")
		}
		if !d.MCPEnabled {
			t.Fatal("new starter database should enable MCP")
		}
		if len(d.Config.Tables) != 1 || !*d.Config.Tables[0].Enabled {
			t.Fatal("starter table must be queryable")
		}
		org, err := f.m.SourceOrganization(f.ctx, d.ID)
		must(t, err)
		status, body := request(t, client, "POST", srv.URL+"/api/management/call", map[string]any{"action": "open_space_credentials", "arguments": map[string]any{"organization_id": org}})
		if status != 200 {
			t.Fatalf("open credentials: %d", status)
		}
		var credentials struct {
			Token string `json:"default_token"`
		}
		must(t, json.Unmarshal(body, &credentials))
		session := connectMCP(t, mcp.URL+"/mcp/spaces/"+org, credentials.Token)
		result, err := callMCP(t, session, "query", map[string]any{"sql": "SELECT id, note FROM data"})
		session.Close()
		must(t, err)
		raw, err := json.Marshal(result)
		must(t, err)
		if !bytes.Contains(raw, []byte("我的第一条记录")) {
			t.Fatalf("unexpected starter query result: %s", raw)
		}
		for _, p := range []string{"mcp.write", "policy.write", "action.write", "source.write", "view.write", "knowledge.write", "knowledge.read", "audit.read"} {
			if !slices.Contains(d.Permissions, p) {
				t.Fatalf("missing menu permission %q", p)
			}
		}
		status, body = request(t, client, "POST", srv.URL+"/api/management/call", map[string]any{"action": "configure_mcp", "arguments": map[string]any{"database_id": d.ID, "database": map[string]any{"id": d.ID, "revision": d.Revision, "mcp_enabled": true, "mcp_path": d.ID, "tools": []string{"query"}}}})
		var configured application.DatabaseView
		if status != 200 {
			t.Fatalf("configure MCP: %d %s", status, body)
		}
		must(t, json.Unmarshal(body, &configured))
		if !configured.MCPEnabled {
			t.Fatal("owner could not enable MCP")
		}
		base := srv.URL + "/api/databases/" + d.ID
		status, body = request(t, client, "GET", base+"/tables/data/rows", nil)
		if status != 200 || !bytes.Contains(body, []byte("我的第一条记录")) {
			t.Fatalf("rows: %d %s", status, body)
		}
		status, body = request(t, client, "POST", base+"/query", map[string]any{"sql": "SELECT id, note FROM data"})
		if status != 200 || !bytes.Contains(body, []byte("我的第一条记录")) {
			t.Fatalf("query: %d %s", status, body)
		}
		if first == "" {
			first = d.ID
			continue
		}
		status, _ = request(t, client, "GET", srv.URL+"/api/databases/"+first+"/tables/data/rows", nil)
		if status != 403 {
			t.Fatalf("cross-user access: %d", status)
		}
		status, body = request(t, client, "POST", srv.URL+"/api/management/call", map[string]any{"action": "remove_database", "arguments": map[string]any{"database_id": d.ID}})
		if status != 200 || ensure(client) != nil {
			t.Fatalf("deleted starter: %d %s", status, body)
		}
	}
}

func TestUpgradePersonalStarterGrants(t *testing.T) {
	f := setup(t)
	user, err := f.m.CreateUser(f.ctx, "legacy-starter", "Legacy starter", "legacy-starter-password")
	must(t, err)
	srv := api(t, f)
	client := login(t, srv.URL, user.Username, "legacy-starter-password")
	status, body := request(t, client, "POST", srv.URL+"/api/management/call", map[string]any{"action": "ensure_personal_database", "arguments": map[string]any{}})
	if status != 200 {
		t.Fatalf("create starter: %d %s", status, body)
	}
	var d application.DatabaseView
	must(t, json.Unmarshal(body, &d))
	d.MCPEnabled = false
	must(t, f.c.Save(f.ctx, d.Database))
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: user.ID, DatabaseID: d.ID, Permissions: []string{"config.read", "config.write", "query", "raw_query", "connection.maintain"}, BusinessUserID: 10}))
	_, err = f.m.DB.Exec("DELETE FROM SCHEMA_VERSION WHERE VERSION_=4")
	must(t, err)
	upgraded, err := management.Open(f.m.Path, f.a)
	must(t, err)
	defer upgraded.Close()
	g, err := upgraded.Grant(f.ctx, user.ID, d.ID)
	must(t, err)
	if !slices.Equal(g.Permissions, management.Permissions) || g.BusinessUserID != 10 || upgraded.Can(f.ctx, f.reader.ID, d.ID, "mcp.write") {
		t.Fatalf("unexpected migrated grant: %+v", g)
	}
	if upgraded.Can(f.ctx, f.reader.ID, "default", "mcp.write") {
		t.Fatal("unrelated grant changed")
	}
	current, err := f.c.Get(d.ID)
	must(t, err)
	if current.MCPEnabled {
		t.Fatal("upgrade enabled MCP")
	}
}
