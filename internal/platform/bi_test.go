package platform_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// The page author and reader have different business identities. A stale page
// version or a forged user_id must never make the reader execute the author's query.
func TestBIPublishedPageUsesReaderGrant(t *testing.T) {
	f := setup(t)
	server := api(t, f)
	file := filepath.Join(t.TempDir(), "bindings.json")
	must(t, os.WriteFile(file, []byte(`{"database":"default","dimensions":[{"id":"owner","expr":"owner_id","label":"owner_id"}],"metrics":[{"id":"count","expr":"COUNT(*)"}],"group":"SELECT {metric} AS value FROM items WHERE :arg_option=0 AND :arg_group=0"}`), 0600))
	t.Setenv("DATASCOPE_BI_MODEL", file)
	admin := login(t, server.URL, "admin", "admin-test-password")
	reader := login(t, server.URL, "reader", "reader-test-password")
	root := server.URL + "/api/databases/default/bi/"
	call := func(client *http.Client, method, path string, body any, want int) map[string]any {
		t.Helper()
		code, data := request(t, client, method, root+path, body)
		if code != want {
			t.Fatalf("%s: %d %s", path, code, data)
		}
		var out map[string]any
		must(t, json.Unmarshal(data, &out))
		return out
	}
	doc := map[string]any{"title": "Test", "widgets": []map[string]string{{"kind": "kpi", "binding": "count"}}}
	preview := map[string]any{"draft": doc, "widget": 0, "operation": "value", "user_id": 10}
	call(reader, "POST", "preview", preview, 403)
	if got := call(admin, "POST", "preview", preview, 200)["rows"].([]any)[0].(map[string]any)["value"]; got != float64(1) {
		t.Fatalf("preview scope: %v", got)
	}
	before := call(admin, "GET", "editor", nil, 200)["state"].(map[string]any)
	if before["revision"] != float64(0) || before["published"] != nil || before["draft"] != nil {
		t.Fatal(before)
	}
	call(admin, "POST", "publish", map[string]any{"revision": 0, "page": doc}, 200)
	call(reader, "GET", "editor", nil, 403)
	call(reader, "POST", "publish", map[string]any{"revision": 1, "page": doc}, 403)
	run := map[string]any{"version": 1, "widget": 0, "operation": "value", "user_id": 20}
	result := call(reader, "POST", "run", run, 200)
	if result["rows"].([]any)[0].(map[string]any)["value"] != float64(2) {
		t.Fatalf("wrong reader scope: %v", result)
	}
	doc["title"] = "Revised"
	call(admin, "POST", "save", map[string]any{"revision": 1, "page": doc}, 200)
	state := call(reader, "GET", "page", nil, 200)["state"].(map[string]any)
	if state["draft"] != nil || state["published"].(map[string]any)["title"] != "Test" {
		t.Fatal(state)
	}
	call(admin, "POST", "publish", map[string]any{"revision": 1, "page": doc}, 409)
	call(admin, "POST", "publish", map[string]any{"revision": 2, "page": doc}, 200)
	call(reader, "POST", "run", run, 409)
	call(admin, "POST", "restore", map[string]any{"revision": 3}, 200)
	state = call(reader, "GET", "page", nil, 200)["state"].(map[string]any)
	if state["published"].(map[string]any)["title"] != "Test" {
		t.Fatal(state)
	}
	t.Setenv("DATASCOPE_BI_MODEL", "")
	call(reader, "GET", "page", nil, 200)
	_, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	free := map[string]any{"table": "items", "title": "Items", "widgets": []map[string]string{
		{"kind": "filter", "binding": "name"}, {"kind": "kpi", "binding": "count"}, {"kind": "chart", "binding": "owner_id", "metric": "count"}, {"kind": "table", "binding": "rows"}}}
	editor := call(admin, "GET", "editor", nil, 200)
	if len(editor["datasets"].([]any)) != 1 {
		t.Fatalf("expected registered table: %v", editor["datasets"])
	}
	call(admin, "POST", "preview", map[string]any{"draft": free, "widget": 1, "operation": "value"}, 200)
	call(admin, "POST", "publish", map[string]any{"revision": 4, "page": free}, 200)
	data := func(i int, op string, extra map[string]any) []any {
		input := map[string]any{"version": 4, "widget": i, "operation": op}
		for k, v := range extra {
			input[k] = v
		}
		return call(reader, "POST", "run", input, 200)["rows"].([]any)
	}
	if got := len(data(0, "options", nil)); got != 2 {
		t.Fatalf("visible values: %d", got)
	}
	if got := data(1, "value", nil)[0].(map[string]any)["value"]; got != float64(2) {
		t.Fatal(got)
	}
	if got := data(2, "value", map[string]any{"filterValue": "one"})[0].(map[string]any)["value"]; got != float64(1) {
		t.Fatal(got)
	}
	if got := data(3, "rows", map[string]any{"groupValue": "20"}); len(got) != 0 {
		t.Fatal(got)
	}
	free["table"] = "unknown"
	call(admin, "POST", "preview", map[string]any{"draft": free, "widget": 1, "operation": "value"}, 400)

}
