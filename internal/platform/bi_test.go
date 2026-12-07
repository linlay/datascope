package platform_test

import (
	"database/sql"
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
	source, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = source.Exec(`ALTER TABLE items ADD COLUMN event_date TEXT; UPDATE items SET event_date = CASE WHEN id=3 THEN '2025-01-01' ELSE '2026-01-31 23:59:59' END`)
	must(t, err)
	must(t, source.Close())
	_, err = f.c.Discover(f.ctx, "default")
	must(t, err)
	free := map[string]any{"table": "items", "title": "Items", "widgets": []map[string]string{
		{"kind": "filter", "binding": "name"}, {"kind": "kpi", "binding": "count"}, {"kind": "chart", "binding": "owner_id", "metric": "count"}, {"kind": "table", "binding": "rows"},
		{"kind": "ranking", "binding": "name", "metric": "distinct:name"},
		{"kind": "summary", "binding": "name", "metric": "avg:owner_id"},
		{"kind": "pie", "binding": "name", "metric": "count"}, {"kind": "line", "binding": "name", "metric": "count", "series": "owner_id"},
		{"kind": "date", "binding": "event_date", "grain": "month"}, {"kind": "pivot", "binding": "name", "series": "event_date", "metric": "distinct:owner_id"}}}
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
	for _, index := range []int{4, 5, 6, 7} {
		rows := data(index, "value", map[string]any{"filterValue": "one"})
		if len(rows) != 1 || rows[0].(map[string]any)["label"] != "one" || rows[0].(map[string]any)["value"] == nil {
			t.Fatalf("filtered grouped widget %d: %v", index, rows)
		}
	}
	january := map[string]any{"start": "2026-01-01", "end": "2026-01-31"}
	if rows := data(1, "value", january); rows[0].(map[string]any)["value"] != float64(1) {
		t.Fatal(rows)
	}
	if rows := data(0, "options", january); len(rows) != 1 || rows[0].(map[string]any)["label"] != "one" {
		t.Fatal(rows)
	}
	if rows := data(7, "value", january); len(rows) != 1 || rows[0].(map[string]any)["series"] != float64(10) {
		t.Fatal(rows)
	}
	if row := data(9, "value", january)[0].(map[string]any); row["series"] != "2026-01" {
		t.Fatal(row)
	}
	for _, op := range []string{"value", "rowTotal", "columnTotal", "grandTotal"} {
		rows := data(9, op, nil)
		if len(rows) == 0 || rows[0].(map[string]any)["value"] != float64(1) {
			t.Fatalf("%s: %v", op, rows)
		}
	}
	call(reader, "POST", "run", map[string]any{"version": 4, "widget": 1, "operation": "value", "start": "bad", "end": "2026-01-31"}, 400)
	free["table"] = "unknown"
	call(admin, "POST", "preview", map[string]any{"draft": free, "widget": 1, "operation": "value"}, 400)

	// The same series and date contract also works with an operator-supplied model.
	model := map[string]any{
		"database": "default", "date_field": "event_date", "date_name": "Date",
		"dimensions": []map[string]string{{"id": "owner", "expr": "owner_id", "label": "owner_id"}, {"id": "month", "expr": "CAST(REPLACE(SUBSTR(event_date,1,7),'-','') AS INTEGER)", "label": "SUBSTR(event_date,1,7)"}},
		"metrics":    []map[string]string{{"id": "count", "expr": "COUNT(*)"}},
		"group":      "SELECT {key} AS group_id,{label} AS label,{metric} AS value{series} FROM items WHERE :arg_option=0 AND (:arg_group=0 OR {dimension}=:arg_group){date_range}{group_by}",
	}
	raw, err := json.Marshal(model)
	must(t, err)
	must(t, os.WriteFile(file, raw, 0600))
	t.Setenv("DATASCOPE_BI_MODEL", file)
	draft := map[string]any{"title": "Monthly", "widgets": []map[string]string{{"kind": "date", "binding": "date"}, {"kind": "pivot", "binding": "month", "series": "owner", "metric": "count"}, {"kind": "kpi", "binding": "count", "compare": "year"}}}
	for _, op := range []string{"value", "rowTotal", "columnTotal", "grandTotal"} {
		rows := call(admin, "POST", "preview", map[string]any{"draft": draft, "widget": 1, "operation": op, "start": "2026-01-01", "end": "2026-01-31"}, 200)["rows"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["value"] != float64(1) {
			t.Fatal(op, rows)
		}
	}

}
