package platform_test

import (
	"datascope-server/internal/adminapi"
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
