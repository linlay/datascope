package platform_test

import (
	"bytes"
	"encoding/json"
	"net/http"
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
	var first string
	for _, name := range []string{"starter1", "starter2"} {
		_, err := f.m.CreateUser(f.ctx, name, name, "new-user-password")
		must(t, err)
		client := login(t, srv.URL, name, "new-user-password")
		d := ensure(client)
		if d == nil || d.ID == first || d.ID == "" || ensure(client) != nil {
			t.Fatal("expected a single independent database")
		}
		base := srv.URL + "/api/databases/" + d.ID
		status, body := request(t, client, "GET", base+"/tables/data/rows", nil)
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
