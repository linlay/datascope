package platform_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"datascope-server/internal/audit"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
)

func TestSharedResourceWorkflow(t *testing.T) {
	f := setup(t)
	must(t, f.m.MigrateOrganizations(f.ctx))
	org, e := f.m.SourceOrganization(f.ctx, "default")
	must(t, e)
	t.Setenv("ONLYOFFICE_JWT_SECRET", "share-config-test-secret")
	t.Setenv("DOCUMENTSERVER_PUBLIC_ORIGIN", "https://office.example")
	t.Setenv("DATASCOPE_OFFICE_CALLBACK_BASE_URL", "https://app.example")
	parts := []management.ImportedWorkbook{}
	for _, title := range []string{"first", "second"} {
		data, e := catalog.NormalizeDelimitedWorkbook(f.ctx, []byte("region,amount\nEast,100\n"), "csv")
		must(t, e)
		parts = append(parts, management.ImportedWorkbook{Title: title + ".xlsx", Format: "xlsx", Prefix: title + "__", Content: data})
	}
	db, e := f.c.ImportWorkbooks(management.WithRegistration(f.ctx, org, f.admin.ID, "sharing-test"), "books", parts)
	must(t, e)
	srv := api(t, f)
	owner := login(t, srv.URL, "admin", "admin-test-password")
	reader := login(t, srv.URL, "reader", "reader-test-password")
	check := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		code, b := request(t, c, method, srv.URL+path, body)
		if code != want {
			t.Fatalf("%s %s = %d, expected %d: %s", method, path, code, want, b)
		}
		return b
	}
	base := "/api/databases/" + db.ID
	var books []struct{ ID string }
	must(t, json.Unmarshal(check(owner, "GET", base+"/workbooks", nil, 200), &books))
	if len(books) != 2 {
		t.Fatal(books)
	}
	share := base + "/sharing/"
	getID := func(b []byte) string {
		t.Helper()
		var v struct{ ID string }
		must(t, json.Unmarshal(b, &v))
		if v.ID == "" {
			t.Fatal(string(b))
		}
		return v.ID
	}
	l := getID(check(owner, "POST", share+"link", map[string]string{"kind": "workbook", "key": books[0].ID}, 200))
	check(http.DefaultClient, "GET", share+"open?link="+l, nil, 401)
	if bytes.Contains(check(reader, "GET", share+"open?link="+l, nil, 200), []byte(books[0].ID)) {
		t.Fatal("disclosed workbook before approval")
	}
	ask := func() string { return getID(check(reader, "POST", share+"request", map[string]string{"link": l}, 200)) }
	r := ask()
	if ask() != r {
		t.Fatal("duplicate pending request")
	}
	decision := map[string]string{"request": r}
	check(reader, "POST", share+"approve", decision, 403)
	check(owner, "POST", share+"reject", decision, 200)
	r = ask()
	decision["request"] = r
	check(owner, "POST", share+"approve", decision, 200)
	if !bytes.Contains(check(reader, "GET", "/api/shared-books", nil, 200), []byte(books[0].ID)) {
		t.Fatal("missing shared workbook")
	}
	check(reader, "POST", base+"/workbook/editor-config?book="+books[0].ID, nil, 200)
	check(reader, "POST", base+"/workbook/editor-config?book="+books[1].ID, nil, 403)
	check(reader, "POST", base+"/workbook/editor-config", nil, 403)
	check(reader, "GET", base+"/workbooks", nil, 403)
	check(reader, "POST", base+"/query", map[string]string{"sql": "SELECT 1"}, 403)
	check(owner, "POST", share+"revoke", decision, 200)
	check(reader, "GET", base+"/workbook/status?book="+books[0].ID, nil, 403)
	if f.m.SharedBook(f.ctx, f.reader.ID, db.ID, books[0].ID) {
		t.Fatal("grant survived revocation")
	}
	// The same link can be used after an administrator restores access.
	r = ask()
	decision["request"] = r
	check(owner, "POST", share+"approve", decision, 200)
	membersURL := share + "collaborators?book=" + books[0].ID
	check(reader, "POST", membersURL, map[string]int64{"userid": f.reader.ID}, 403)
	if !bytes.Contains(check(reader, "GET", membersURL, nil, 200), []byte(f.reader.Username)) {
		t.Fatal("missing collaborator")
	}
	check(owner, "POST", share+"revoke", decision, 200)
	check(reader, "GET", membersURL, nil, 403)
	for i := 0; i < 2; i++ {
		check(owner, "POST", membersURL, map[string]int64{"userid": f.reader.ID}, 200)
	}
	check(reader, "POST", base+"/workbook/editor-config?book="+books[0].ID, nil, 200)
	check(reader, "POST", base+"/workbook/editor-config?book="+books[1].ID, nil, 403)
	must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "remove_member"))
	must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "add_member"))
	check(reader, "POST", base+"/workbook/editor-config?book="+books[0].ID, nil, 403)
	// Source-level table approval preserves unrelated privileges and the bound identity.
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: "default", BusinessUserID: 10, Permissions: []string{"knowledge.read"}}))
	share = "/api/databases/default/sharing/"
	l = getID(check(owner, "POST", share+"link", map[string]string{"kind": "table", "key": "items"}, 200))
	r = ask()
	check(owner, "POST", share+"approve", map[string]any{"request": r, "business": 20}, 200)
	g, e := f.m.Grant(f.ctx, f.reader.ID, "default")
	must(t, e)
	if !slices.Contains(g.Permissions, "knowledge.read") || !slices.Contains(g.Permissions, "query") || g.BusinessUserID != 10 {
		t.Fatal(g)
	}
	for _, stmt := range []string{`DESCRIBE "items"`, `SELECT "id","name" FROM "items"`} {
		b := check(reader, "POST", "/api/databases/default/rewrite", map[string]string{"sql": stmt}, 200)
		if bytes.Contains(b, []byte(`"name":"two"`)) {
			t.Fatalf("incorrect row visibility: %s", b)
		}
	}
	events, e := f.m.AuditFor(db.ID).List(f.ctx, db.ID, "", 100, 0)
	must(t, e)
	for _, kind := range []string{"share.request", "share.approve", "share.reject", "share.revoke"} {
		if !slices.ContainsFunc(events, func(ev audit.Event) bool { return ev.Kind == kind }) {
			t.Fatal("missing audit", kind)
		}
	}
}
