package platform_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"datascope-server/internal/store"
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
	doc := map[string]any{"theme": "ocean", "title": "Test", "widgets": []map[string]string{{"kind": "kpi", "binding": "count"}}}
	preview := map[string]any{"draft": doc, "widget": 0, "operation": "value", "user_id": 10}
	call(reader, "POST", "preview", preview, 403)
	if got := call(admin, "POST", "preview", preview, 200)["rows"].([]any)[0].(map[string]any)["value"]; got != float64(1) {
		t.Fatalf("preview scope: %v", got)
	}
	before := call(admin, "GET", "editor", nil, 200)["state"].(map[string]any)
	if before["revision"] != float64(0) || before["published"] != nil || before["draft"] != nil {
		t.Fatal(before)
	}
	if ack := call(admin, "POST", "publish", map[string]any{"revision": 0, "page": doc}, 200); ack["revision"] != float64(1) || ack["version"] != float64(1) {
		t.Fatalf("publish acknowledgement: %v", ack)
	}
	call(admin, "POST", "second/validate", map[string]any{"page": doc, "revision": 0}, 200)
	call(admin, "POST", "second/save", map[string]any{"page": doc, "revision": 0}, 200)
	code, body := request(t, reader, "GET", root+"directory", nil)
	var boards []struct{ ID string }
	must(t, json.Unmarshal(body, &boards))
	if code != 200 || len(boards) != 1 || boards[0].ID != "default" {
		t.Fatalf("draft leaked into directory: %s", body)
	}
	call(admin, "POST", "second/publish", map[string]any{"page": doc, "revision": 1}, 200)
	call(admin, "GET", "second/snapshot?version=1", nil, 200)
	call(reader, "GET", "second/snapshot?version=1", nil, 403)
	call(admin, "POST", "second/restore", map[string]any{"restoreVersion": 1, "revision": 2}, 200)
	if state := call(admin, "GET", "second/editor", nil, 200); len(state["versions"].([]any)) != 2 {
		t.Fatal(state)
	}
	call(reader, "POST", "second/withdraw", map[string]any{"revision": 3}, 403)
	call(admin, "POST", "second/withdraw", map[string]any{"revision": 2}, 409)
	call(admin, "POST", "second/withdraw", map[string]any{"revision": 3}, 200)
	withdrawn := call(reader, "GET", "second/page", nil, 200)["state"].(map[string]any)
	if withdrawn["published"] != nil || withdrawn["version"] != float64(3) {
		t.Fatal(withdrawn)
	}
	code, body = request(t, reader, "GET", root+"directory", nil)
	must(t, json.Unmarshal(body, &boards))
	if code != 200 || len(boards) != 1 || boards[0].ID != "default" {
		t.Fatalf("withdrawn board in directory: %s", body)
	}
	if state := call(admin, "GET", "second/editor", nil, 200); len(state["versions"].([]any)) != 2 || state["state"].(map[string]any)["draft"] == nil {
		t.Fatal(state)
	}
	call(admin, "GET", "second/snapshot?version=2", nil, 200)
	call(admin, "POST", "second/publish", map[string]any{"page": doc, "revision": 4}, 200)
	call(reader, "GET", "editor", nil, 403)
	call(reader, "POST", "publish", map[string]any{"revision": 1, "page": doc}, 403)
	run := map[string]any{"version": 1, "widget": 0, "operation": "value", "user_id": 20}
	result := call(reader, "POST", "run", run, 200)
	if result["rows"].([]any)[0].(map[string]any)["value"] != float64(2) {
		t.Fatalf("wrong reader scope: %v", result)
	}
	doc["title"] = "Revised"
	doc["theme"] = "night"
	if ack := call(admin, "POST", "save", map[string]any{"revision": 1, "page": doc}, 200); ack["revision"] != float64(2) || ack["version"] != float64(1) {
		t.Fatalf("save acknowledgement: %v", ack)
	}
	state := call(reader, "GET", "page", nil, 200)["state"].(map[string]any)
	if state["draft"] != nil || state["published"].(map[string]any)["title"] != "Test" || state["published"].(map[string]any)["theme"] != "ocean" {
		t.Fatal(state)
	}
	saved := call(admin, "GET", "editor", nil, 200)["state"].(map[string]any)
	if saved["draft"].(map[string]any)["theme"] != "night" {
		t.Fatal(saved)
	}
	call(admin, "POST", "preview", map[string]any{"widget": 0, "operation": "value", "draft": map[string]any{"title": "Bad", "theme": "invalid", "widgets": doc["widgets"]}}, 400)
	call(admin, "POST", "publish", map[string]any{"revision": 1, "page": doc}, 409)
	call(admin, "POST", "publish", map[string]any{"revision": 2, "page": doc}, 200)
	call(reader, "POST", "run", run, 409)
	call(admin, "POST", "restore", map[string]any{"revision": 3}, 200)
	state = call(reader, "GET", "page", nil, 200)["state"].(map[string]any)
	if state["published"].(map[string]any)["title"] != "Test" || state["published"].(map[string]any)["theme"] != "ocean" {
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
	widgets := free["widgets"].([]map[string]string)
	free["widgets"] = append(widgets,
		map[string]string{"kind": "chart", "binding": "name", "metric": "count"},
		map[string]string{"kind": "filter", "binding": "event_date"},
		map[string]string{"kind": "pivot", "binding": "event_date", "series": "name", "metric": "count"},
		map[string]string{"kind": "summary", "binding": "event_date", "metric": "count"})
	for _, duplicate := range []int{0, 3, 8} {
		bad := append([]map[string]string(nil), free["widgets"].([]map[string]string)...)
		bad = append(bad, widgets[duplicate])
		call(admin, "POST", "preview", map[string]any{"draft": map[string]any{"title": "Bad", "table": "items", "widgets": bad}, "widget": 1, "operation": "value"}, 400)
	}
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
	selections := []map[string]any{{"widget": 2, "value": 10}, {"widget": 10, "value": "one"}, {"widget": 11, "value": "2025-01-01"}}
	linked := func(i int, op string, choices []map[string]any) []any {
		return data(i, op, map[string]any{"selections": choices})
	}
	if got := linked(1, "value", selections)[0].(map[string]any)["value"]; got != float64(0) {
		t.Fatal("intersection", got)
	}
	if got := linked(12, "grandTotal", selections[:2])[0].(map[string]any)["value"]; got != float64(1) {
		t.Fatal("pivot after clearing date", got)
	}
	if rows := linked(10, "value", selections); len(rows) != 1 || rows[0].(map[string]any)["label"] != "three" {
		t.Fatal("chart excludes its own selection", rows)
	}
	if rows := linked(11, "options", selections); len(rows) != 1 || rows[0].(map[string]any)["label"] != "2026-01-31 23:59:59" {
		t.Fatal("cascaded options", rows)
	}
	if rows := linked(3, "rows", selections[:1]); len(rows) != 2 {
		t.Fatal("remaining chart filter", rows)
	}
	if rows := linked(3, "rows", []map[string]any{{"widget": 2, "value": 20}}); len(rows) != 0 {
		t.Fatal("reader row scope", rows)
	}
	call(reader, "POST", "run", map[string]any{"version": 4, "widget": 1, "operation": "value", "selections": []map[string]any{{"widget": 1, "value": 10}}}, 400)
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
	draft["widgets"] = append(draft["widgets"].([]map[string]string),
		map[string]string{"kind": "chart", "binding": "owner", "metric": "count"},
		map[string]string{"kind": "chart", "binding": "month", "metric": "count"},
		map[string]string{"kind": "filter", "binding": "month"})
	for _, mode := range []string{"legacy", "linked"} {
		if mode == "linked" {
			model["group"] = strings.Replace(model["group"].(string), "{date_range}", "{date_range}{linked_filters}", 1)
			raw, err = json.Marshal(model)
			must(t, err)
			must(t, os.WriteFile(file, raw, 0600))
		}
		for _, tc := range []struct {
			i  int
			op string
		}{{2, "value"}, {1, "grandTotal"}, {5, "options"}} {
			rows := call(admin, "POST", "preview", map[string]any{"draft": draft, "widget": tc.i, "operation": tc.op, "selections": []map[string]any{{"widget": 3, "value": 20}, {"widget": 4, "value": 202601}}}, 200)["rows"].([]any)
			if len(rows) != 1 || rows[0].(map[string]any)["value"] != float64(1) {
				t.Fatal(mode, tc, rows)
			}
		}
	}

}

func TestBILegacyPieBindings(t *testing.T) {
	t.Setenv("DATASCOPE_BI_MODEL", "")
	f := setup(t)
	_, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	server := api(t, f)
	admin := login(t, server.URL, "admin", "admin-test-password")
	post := func(op string, input any, want int) {
		t.Helper()
		code, out := request(t, admin, "POST", server.URL+"/api/databases/default/bi/"+op, input)
		if code != want {
			t.Fatalf("%s: %d %s", op, code, out)
		}
	}
	pie := map[string]string{"kind": "pie", "binding": "name", "metric": "avg:owner_id"}
	kpi := map[string]string{"kind": "kpi", "binding": "count"}
	page := map[string]any{"table": "items", "title": "Legacy", "widgets": []map[string]string{pie, kpi}}
	write := func(op string, revision int, want int) {
		t.Helper()
		post(op, map[string]any{"revision": revision, "page": page}, want)
	}
	for _, metric := range []string{"avg:owner_id", "min:owner_id", "max:owner_id", "distinct:owner_id"} {
		pie["metric"] = metric
		write("save", 0, 400)
		write("publish", 0, 400)
	}
	// Seed the exact document an older release could have published.
	raw, err := json.Marshal(page)
	must(t, err)
	_, err = f.m.DB.Exec("INSERT INTO bi_page(source,revision,version,draft,published,previous) VALUES('default',1,1,?,?,'null')", string(raw), string(raw))
	must(t, err)
	post("run", map[string]any{"version": 1, "widget": 0, "operation": "value"}, 400)
	post("run", map[string]any{"version": 1, "widget": 1, "operation": "value"}, 200)
	page["widgets"] = []map[string]string{kpi, pie}
	write("save", 1, 200)
	write("publish", 2, 200)
	page["widgets"] = []map[string]string{kpi, pie, pie}
	write("save", 3, 400)
	page["widgets"] = []map[string]string{kpi, pie}
	pie["metric"] = "sum:owner_id"
	write("publish", 3, 200)
	post("run", map[string]any{"version": 3, "widget": 1, "operation": "value"}, 200)
	pie["metric"] = "distinct:owner_id"
	write("save", 4, 400)
}

func TestBIChartDateGranularity(t *testing.T) {
	f := setup(t)
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = db.Exec(`ALTER TABLE items ADD COLUMN event_date TEXT;
 UPDATE items SET owner_id=20, event_date=CASE id WHEN 1 THEN '2026-01-01' WHEN 2 THEN '2026-01-10' ELSE '2026-02-01' END;
 INSERT INTO items(id,owner_id,name,event_date) VALUES(4,20,'old','2025-12-31');`)
	must(t, err)
	must(t, db.Close())
	_, err = f.c.Discover(f.ctx, "default")
	must(t, err)
	server := api(t, f)
	client := login(t, server.URL, "admin", "admin-test-password")
	t.Setenv("DATASCOPE_BI_MODEL", "")
	endpoint := server.URL + "/api/databases/default/bi/"
	for _, source := range []string{"items", ""} {
		binding := "event_date"
		if source == "" {
			model := `{"database":"default","date_field":"event_date","date_name":"Event date","dimensions":[{"id":"name","expr":"name","label":"name"}],"metrics":[{"id":"count","expr":"COUNT(*)"}],"group":"SELECT {key} AS group_id,{label} AS label,{metric} AS value{series} FROM items WHERE :arg_option=0 AND (:arg_group=0 OR {dimension}=:arg_group){linked_filters}{date_range}{group_by}"}`
			file := filepath.Join(t.TempDir(), "model.json")
			must(t, os.WriteFile(file, []byte(model), 0600))
			t.Setenv("DATASCOPE_BI_MODEL", file)
			binding = "date"
		}
		widgets := []map[string]string{
			{"kind": "chart", "binding": binding, "grain": "month", "metric": "count"},
			{"kind": "line", "binding": binding, "grain": "day", "axis": "time", "missing": "connect", "metric": "count"},
			{"kind": "summary", "binding": binding, "grain": "year", "metric": "count"},
			{"kind": "pivot", "binding": "name", "series": binding, "seriesGrain": "month", "metric": "count"},
			{"kind": "date", "binding": binding},
		}
		page := map[string]any{"title": "Dates", "table": source, "widgets": widgets}
		call := func(i int, operation string, selection bool) []map[string]any {
			t.Helper()
			input := map[string]any{"draft": page, "widget": i, "operation": operation}
			if len(page["widgets"].([]map[string]string)) == 5 {
				input["start"] = "2026-01-01"
				input["end"] = "2026-02-01"
			}
			if selection {
				input["selections"] = []map[string]any{{"widget": 0, "value": "2026-01"}}
			}
			status, raw := request(t, client, "POST", endpoint+"preview", input)
			if status != 200 {
				t.Fatalf("source %q widget %d: %d %s", source, i, status, raw)
			}
			var result struct{ Rows []map[string]any }
			must(t, json.Unmarshal(raw, &result))
			return result.Rows
		}
		if rows := call(0, "value", false); len(rows) != 2 || rows[0]["label"] != "2026-01" || rows[0]["value"] != float64(2) {
			t.Fatal(rows)
		}
		if rows := call(1, "value", false); len(rows) != 3 || rows[2]["label"] != "2026-02-01" {
			t.Fatal(rows)
		}
		if rows := call(2, "value", false); len(rows) != 1 || rows[0]["label"] != "2026" || rows[0]["value"] != float64(3) {
			t.Fatal(rows)
		}
		if rows := call(1, "value", true); len(rows) != 2 || rows[1]["label"] != "2026-01-10" {
			t.Fatal(rows)
		}
		if rows := call(3, "columnTotal", false); len(rows) != 2 || rows[0]["label"] != "2026-01" || rows[0]["value"] != float64(2) {
			t.Fatal(rows)
		}
		page["widgets"] = widgets[:4]
		if rows := call(2, "value", false); len(rows) != 2 {
			t.Fatal(rows)
		}
		widgets[1]["missing"] = "invalid"
		if status, _ := request(t, client, "POST", endpoint+"preview", map[string]any{"draft": page, "widget": 1, "operation": "value"}); status == 200 {
			t.Fatal("unsupported missing-value policy was accepted")
		}
		delete(widgets[1], "missing")
		if source == "" {
			status, raw := request(t, client, "GET", endpoint+"editor", nil)
			var metadata map[string]any
			must(t, json.Unmarshal(raw, &metadata))
			if status != 200 || metadata["hasOptions"] != false || metadata["hasDetails"] != false || metadata["hasLines"] != false {
				t.Fatalf("wrong optional query capabilities: %s", raw)
			}
			for _, op := range []string{"options", "rows", "lines"} {
				widget := map[string]string{"kind": "table", "binding": "rows"}
				if op == "options" {
					widget = map[string]string{"kind": "filter", "binding": "option"}
				}
				draft := map[string]any{"title": "Missing query", "widgets": []map[string]string{widget}}
				status, raw := request(t, client, "POST", endpoint+"preview", map[string]any{"draft": draft, "widget": 0, "operation": op, "order": 1})
				if status == 200 || !strings.Contains(string(raw), "专用模型未配置此操作所需的查询") {
					t.Fatalf("missing %s query: %d %s", op, status, raw)
				}
			}
		}
		widgets[0]["grain"] = "invalid"
		status, _ := request(t, client, "POST", endpoint+"preview", map[string]any{"draft": page, "widget": 0, "operation": "value"})
		if status != 400 {
			t.Fatalf("invalid grain: %d", status)
		}
	}
	// Simulate an existing published page, including a date used as a pivot column.
	old := `{"title":"Old","table":"items","widgets":[{"kind":"date","binding":"event_date","grain":"month"},{"kind":"line","binding":"event_date","metric":"count"},{"kind":"pivot","binding":"name","series":"event_date","metric":"count"}]}`
	_, err = f.m.DB.Exec("INSERT INTO bi_page(source,revision,version,draft,published,previous) VALUES('default',1,1,?,?,'null')", old, old)
	must(t, err)
	for _, action := range []string{"editor", "page"} {
		status, raw := request(t, client, "GET", endpoint+action, nil)
		if status != 200 {
			t.Fatal(status, string(raw))
		}
		var result struct{ State map[string]json.RawMessage }
		must(t, json.Unmarshal(raw, &result))
		for _, key := range []string{"published", "draft"} {
			if key == "draft" && action == "page" {
				continue
			}
			var doc struct{ Widgets []map[string]string }
			must(t, json.Unmarshal(result.State[key], &doc))
			if doc.Widgets[0]["grain"] != "" || doc.Widgets[1]["grain"] != "month" || doc.Widgets[1]["axis"] != "" || doc.Widgets[2]["seriesGrain"] != "month" {
				t.Fatal(doc)
			}
		}
	}
}

func TestBIMultiSelectScopes(t *testing.T) {
	t.Setenv("DATASCOPE_BI_MODEL", "")
	f := setup(t)
	_, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	srv := api(t, f)
	admin := login(t, srv.URL, "admin", "admin-test-password")
	reader := login(t, srv.URL, "reader", "reader-test-password")
	post := func(client *http.Client, op string, input any, want int) []map[string]any {
		t.Helper()
		status, raw := request(t, client, "POST", srv.URL+"/api/databases/default/bi/"+op, input)
		if status != want {
			t.Fatalf("%s: %d %s", op, status, raw)
		}
		var result struct{ Rows []map[string]any }
		must(t, json.Unmarshal(raw, &result))
		return result.Rows
	}
	widgets := []map[string]any{
		{"kind": "filter", "binding": "name", "id": "region", "targets": []string{"local", "details"}},
		{"kind": "kpi", "binding": "count", "id": "local"},
		{"kind": "kpi", "binding": "count", "id": "national"},
		{"kind": "table", "binding": "rows", "id": "details"},
		{"kind": "filter", "binding": "id", "id": "customer"},
	}
	page := map[string]any{"title": "Scoped", "table": "items", "widgets": widgets}
	version := 0
	publish := func() { post(admin, "publish", map[string]any{"revision": version, "page": page}, 200); version++ }
	run := func(target int, op string, selections ...map[string]any) []map[string]any {
		t.Helper()
		return post(reader, "run", map[string]any{"version": version, "operation": op, "widget": target, "selections": selections}, 200)
	}
	selection := func(widget int, values ...any) map[string]any {
		return map[string]any{"widget": widget, "values": values}
	}
	count := func(target int, want int, selections ...map[string]any) {
		t.Helper()
		if rows := run(target, "value", selections...); len(rows) != 1 || rows[0]["value"] != float64(want) {
			t.Fatalf("widget %d want %d: %v", target, want, rows)
		}
	}
	publish()
	east := selection(0, "one", "absent")
	count(1, 1, east)
	count(2, 2, east)
	count(1, 2, selection(0, "one", "three", "two")) // 'two' belongs to a different reader.
	count(1, 1, selection(0, "one", "three"), selection(4, 3, 2))
	if rows := run(3, "rows", east); len(rows) != 1 {
		t.Fatal(rows)
	}
	if rows := run(0, "options", east); len(rows) != 2 {
		t.Fatal(rows)
	}
	if rows := run(4, "options", east); len(rows) != 2 {
		t.Fatal(rows)
	}
	for _, target := range []int{1, 2} {
		rows := post(reader, "run", map[string]any{"version": version, "widget": target, "operation": "value", "filterValue": "one"}, 200)
		if rows[0]["value"] != float64(target) {
			t.Fatal(rows)
		}
	}
	widgets[0]["targets"] = []string{}
	publish()
	count(1, 2, east)
	delete(widgets[0], "targets")
	publish()
	count(2, 1, map[string]any{"widget": 0, "value": "one"})
	for _, invalid := range [][]string{{"gone"}, {"region"}, {"local", "local"}} {
		widgets[0]["targets"] = invalid
		post(admin, "save", map[string]any{"page": page, "revision": version}, 400)
	}
	// Both legacy scalar-option templates and list-aware product models filter
	// whole records once even when the same row matches two selected options.
	widgets[0]["binding"] = "option"
	widgets[0]["targets"] = []string{"local"}
	page["widgets"] = widgets[:3]
	delete(page, "table")
	modelFile := filepath.Join(t.TempDir(), "model.json")
	t.Setenv("DATASCOPE_BI_MODEL", modelFile)
	for _, predicate := range []string{"id=:arg_option OR owner_id=:arg_option", "id IN ({option_values}) OR owner_id IN ({option_values})"} {
		model := map[string]any{"database": "default", "dimensions": []map[string]string{{"id": "region", "expr": "name", "label": "name"}}, "metrics": []map[string]string{{"id": "count", "expr": "COUNT(*)"}}, "group": "SELECT {metric} AS value FROM items WHERE (:arg_option=0 OR " + predicate + ") AND :arg_group=0"}
		raw, err := json.Marshal(model)
		must(t, err)
		must(t, os.WriteFile(modelFile, raw, 0600))
		publish()
		count(1, 2, selection(0, 1, 3))
		count(1, 2, selection(0, 1, 10))
		count(1, 1, selection(0, 1, 2))
		count(2, 2, selection(0, 1, 2))
		if strings.Contains(predicate, "{option_values}") {
			// Keep single-value support for a custom scalar in HAVING. Its
			// multi-value meaning must be declared by the operator.
			model["group"] = "SELECT {metric} AS value FROM items WHERE :arg_group=0 HAVING COUNT(*)>=:arg_option"
			raw, err = json.Marshal(model)
			must(t, err)
			must(t, os.WriteFile(modelFile, raw, 0600))
			count(1, 2, selection(0, 1))
			post(reader, "run", map[string]any{"version": version, "widget": 1, "operation": "value", "selections": []map[string]any{selection(0, 1, 2)}}, 400)
		}
	}
}

func TestBITableCandidateSearch(t *testing.T) {
	t.Setenv("DATASCOPE_BI_MODEL", "")
	f := setup(t)
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<240)
 INSERT INTO items(id,owner_id,name) SELECT 1000+x,10,printf('store-%03d',x) FROM n;
 INSERT INTO items(id,owner_id,name) VALUES(2001,10,'zz门店%_!'),(2002,10,'zz门店B'),(2003,20,'zz门店隐藏');`)
	must(t, err)
	must(t, db.Close())
	_, err = f.c.Discover(f.ctx, "default")
	must(t, err)
	srv := api(t, f)
	root := srv.URL + "/api/databases/default/bi/"
	admin := login(t, srv.URL, "admin", "admin-test-password")
	reader := login(t, srv.URL, "reader", "reader-test-password")
	page := map[string]any{"title": "Stores", "table": "items", "widgets": []map[string]string{
		{"kind": "filter", "binding": "name"}, {"kind": "filter", "binding": "id"}, {"kind": "kpi", "binding": "count"},
	}}
	status, body := request(t, admin, "POST", root+"publish", map[string]any{"revision": 0, "page": page})
	if status != 200 {
		t.Fatal(status, string(body))
	}
	options := func(client *http.Client, op string, input map[string]any) store.QueryResult {
		t.Helper()
		input["operation"] = "options"
		input["version"] = 1
		if op == "preview" {
			input["draft"] = page
		}
		status, body := request(t, client, "POST", root+op, input)
		if status != 200 {
			t.Fatalf("%s: %d %s", op, status, body)
		}
		var out store.QueryResult
		must(t, json.Unmarshal(body, &out))
		return out
	}
	initial := options(reader, "run", map[string]any{"widget": 0})
	if !initial.Truncated || len(initial.Rows) != 200 {
		t.Fatalf("initial count %d, truncated %v", len(initial.Rows), initial.Truncated)
	}
	for _, r := range initial.Rows {
		if strings.HasPrefix(r["label"].(string), "zz") {
			t.Fatal("unexpected initial candidate", r)
		}
	}
	result := options(reader, "run", map[string]any{"widget": 0, "search": "门店"})
	if len(result.Rows) != 2 || result.Truncated || result.Rows[0]["label"] != "zz门店%_!" || result.Rows[1]["label"] != "zz门店B" {
		t.Fatal(result)
	}
	result = options(admin, "preview", map[string]any{"widget": 0, "search": "门店"})
	if len(result.Rows) != 1 || result.Rows[0]["label"] != "zz门店隐藏" {
		t.Fatal(result)
	}
	result = options(reader, "run", map[string]any{"widget": 0, "search": "%_!"})
	if len(result.Rows) != 1 || result.Rows[0]["label"] != "zz门店%_!" {
		t.Fatal(result)
	}
	result = options(reader, "run", map[string]any{"widget": 1, "search": "2001"})
	if len(result.Rows) != 1 || result.Rows[0]["label"] != float64(2001) {
		t.Fatal(result)
	}
	result = options(reader, "run", map[string]any{"widget": 0, "search": "门店", "selections": []map[string]any{{"widget": 1, "value": 2002}}})
	if len(result.Rows) != 1 || result.Rows[0]["label"] != "zz门店B" {
		t.Fatal(result)
	}
	cfg, err := f.c.Get("default")
	must(t, err)
	for _, pol := range cfg.Config.Tables {
		if pol.Table == "items" {
			pol.MaxRows = 3
		}
	}
	must(t, f.c.Save(f.ctx, *cfg))
	result = options(reader, "run", map[string]any{"widget": 0, "search": "store-"})
	if !result.Truncated || len(result.Rows) != 3 || result.EffectiveMaxRows != 3 {
		t.Fatal(result)
	}
}

func TestBIFieldModelAndLegacyBindings(t *testing.T) {
	f := setup(t)
	source, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = source.Exec(`ALTER TABLE items ADD COLUMN margin REAL DEFAULT 0.125;
 ALTER TABLE items ADD COLUMN reporting_period TEXT DEFAULT '2026-01-02'`)
	must(t, err)
	must(t, source.Close())
	d, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	save := func(column string, a store.Annotation) {
		t.Helper()
		d, err = f.c.SaveAnnotation(f.ctx, d.ID, "items", column, d.Revision, a)
		must(t, err)
	}
	// Configuration writes are atomic, including rejection of invalid combinations.
	for _, bad := range []store.BIField{{Role: "measure"}, {Role: "identifier", DefaultAggregation: "sum"}, {Format: "cny"}, {Role: "other"}} {
		if _, err = f.c.SaveAnnotation(f.ctx, d.ID, "items", "name", d.Revision, store.Annotation{BI: &bad}); err == nil {
			t.Fatalf("accepted invalid name model %+v", bad)
		}
	}
	save("margin", store.Annotation{BI: &store.BIField{Role: "measure", DefaultAggregation: "avg", Format: "percent"}})
	save("margin", store.Annotation{DisplayName: "Margin"}) // Earlier annotation clients omit BI settings.
	save("reporting_period", store.Annotation{BI: &store.BIField{Role: "date"}})
	server := api(t, f)
	root := server.URL + "/api/databases/default/bi/"
	client := login(t, server.URL, "admin", "admin-test-password")
	call := func(method, path string, body any) map[string]any {
		t.Helper()
		code, data := request(t, client, method, root+path, body)
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, data)
		}
		var result map[string]any
		must(t, json.Unmarshal(data, &result))
		return result
	}
	choices := func(dataset map[string]any, kind string) map[string]map[string]any {
		result := map[string]map[string]any{}
		for _, entry := range dataset[kind].([]any) {
			choice := entry.(map[string]any)
			result[choice["id"].(string)] = choice
		}
		return result
	}
	dataset := call("GET", "editor", nil)["datasets"].([]any)[0].(map[string]any)
	dims, metrics := choices(dataset, "dimensions"), choices(dataset, "metrics")
	if dims["name"]["role"] != "dimension" || dims["name"]["dateEligible"] != nil || dims["owner_id"]["role"] != "identifier" || dims["owner_id"]["defaultAggregation"] != "distinct" || dims["reporting_period"]["dateEligible"] != true {
		t.Fatal(dims)
	}
	if dims["margin"]["defaultAggregation"] != "avg" || metrics["avg:margin"]["format"] != "percent" || metrics["distinct:margin"]["format"] != nil || metrics["sum:owner_id"]["legacyOnly"] != true {
		t.Fatal(metrics)
	}
	page := map[string]any{"table": "items", "title": "Existing bindings", "widgets": []map[string]string{
		{"kind": "date", "binding": "reporting_period"}, {"kind": "kpi", "binding": "sum:owner_id"}, {"kind": "kpi", "binding": "avg:margin"}}}
	call("POST", "publish", map[string]any{"page": page, "revision": 0})
	save("reporting_period", store.Annotation{BI: &store.BIField{Role: "dimension"}})
	save("margin", store.Annotation{BI: &store.BIField{}})
	for index, want := range map[int]float64{1: 20, 2: 0.125} {
		rows := call("POST", "run", map[string]any{"widget": index, "operation": "value", "version": 1, "start": "2026-01-01", "end": "2026-01-31"})["rows"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["value"] != want {
			t.Fatalf("widget %d: %v", index, rows)
		}
	}
}

func TestBIGroupOrderAndRankingLimit(t *testing.T) {
	f := setup(t)
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = db.Exec(`ALTER TABLE items ADD COLUMN score INTEGER;
 ALTER TABLE items ADD COLUMN channel TEXT;
 WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<240)
 INSERT INTO items(id,owner_id,name,score,channel)
 SELECT 100+x,20,printf('group-%03d',x),0,'web' FROM n;
 INSERT INTO items(id,owner_id,name,score,channel) VALUES
 (900,20,'z-a',1,'web'),(901,20,'z-a',1,'web'),(902,20,'z-a',19,'shop'),
 (903,20,'z-b',8,'web'),(904,20,'z-b',8,'shop'),
 (905,20,'z-c',8,'web'),(906,10,'hidden',1000,'web');`)
	must(t, err)
	must(t, db.Close())
	_, err = f.c.Discover(f.ctx, "default")
	must(t, err)
	server := api(t, f)
	client := login(t, server.URL, "admin", "admin-test-password")
	root := server.URL + "/api/databases/default/bi/"
	file := filepath.Join(t.TempDir(), "model.json")
	model := `{"database":"default","dimensions":[{"id":"name","expr":"name","label":"name"},{"id":"channel","expr":"channel","label":"channel"}],"metrics":[{"id":"avg:score","expr":"AVG(score)"}],"group":"SELECT {key} AS group_id,{label} AS label,{metric} AS value{series} FROM items WHERE :arg_option=0 AND :arg_group=0{group_by} LIMIT 200"}`
	must(t, os.WriteFile(file, []byte(model), 0600))
	t.Setenv("DATASCOPE_BI_MODEL", file)
	for revision, table := range []string{"items", ""} {
		t.Run("source_"+table, func(t *testing.T) {
			widget := map[string]any{"kind": "ranking", "binding": "name", "metric": "avg:score"}
			page := map[string]any{"title": "Rank", "table": table, "widgets": []map[string]any{widget}}
			preview := func(want int) store.QueryResult {
				t.Helper()
				code, data := request(t, client, "POST", root+"preview", map[string]any{"draft": page, "operation": "value", "widget": 0})
				if code != want {
					t.Fatalf("%v: %d %s", widget, code, data)
				}
				var result store.QueryResult
				if want == 200 {
					must(t, json.Unmarshal(data, &result))
				}
				return result
			}
			check := func(n int, labels ...string) {
				t.Helper()
				result := preview(200)
				if len(result.Rows) != n {
					t.Fatalf("%v: got %d rows, want %d", widget, len(result.Rows), n)
				}
				for i, label := range labels {
					if result.Rows[i]["label"] != label {
						t.Fatalf("%v row %d: %v, want %s", widget, i, result.Rows[i], label)
					}
				}
				if widget["kind"] == "ranking" && result.Truncated {
					t.Fatal("requested ranking incorrectly marked incomplete")
				}
			}
			check(10, "z-b", "z-c", "z-a")
			widget["topN"] = 2
			widget["sort"] = "metricDesc"
			check(2, "z-b", "z-c")
			widget["sort"] = "groupDesc"
			check(2, "z-c", "z-b")
			widget["sort"] = "groupAsc"
			check(2, "group-001", "group-002")
			widget["sort"] = "metricAsc"
			check(2, "group-001", "group-002")
			for _, n := range []any{-1, 0, 201, 2.5} {
				widget["topN"] = n
				preview(400)
			}
			delete(widget, "topN")
			widget["sort"] = "unknown"
			preview(400)
			widget["kind"] = "chart"
			widget["topN"] = 2
			widget["sort"] = "metricDesc"
			preview(400)
			delete(widget, "topN")
			widget["series"] = "channel"
			check(200, "z-b", "z-b", "z-c", "z-a", "z-a")
			widget["kind"] = "ranking"
			widget["topN"] = 12
			delete(widget, "series")
			code, data := request(t, client, "POST", root+"publish", map[string]any{"revision": revision, "page": page})
			if code != 200 {
				t.Fatalf("publish: %d %s", code, data)
			}
			d, err := f.c.Get("default")
			must(t, err)
			d.Config.Tables[0].MaxRows = 4
			must(t, f.c.Save(f.ctx, *d))
			code, data = request(t, client, "POST", root+"run", map[string]any{"widget": 0, "operation": "value", "version": revision + 1})
			if code != 200 {
				t.Fatalf("run: %d %s", code, data)
			}
			var result store.QueryResult
			must(t, json.Unmarshal(data, &result))
			if len(result.Rows) != 4 || !result.Truncated || result.Rows[0]["label"] != "z-b" {
				t.Fatal(result)
			}
			d, err = f.c.Get("default")
			must(t, err)
			d.Config.Tables[0].MaxRows = 0
			must(t, f.c.Save(f.ctx, *d))
		})
	}
}

func TestBITableDetailsPagination(t *testing.T) {
	f := setup(t)
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = db.Exec(`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<200)
 INSERT INTO items(id,owner_id,name) SELECT 100+x,10,'batch' FROM n`)
	must(t, err)
	must(t, db.Close())
	cfg, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	cfg.Config.Tables[0].Columns = []string{"name", "id"}
	must(t, f.c.Save(f.ctx, *cfg))
	srv := api(t, f)
	root := srv.URL + "/api/databases/default/bi/"
	admin := login(t, srv.URL, "admin", "admin-test-password")
	reader := login(t, srv.URL, "reader", "reader-test-password")
	page := map[string]any{"table": "items", "title": "Legacy", "widgets": []map[string]string{
		{"kind": "table", "binding": "rows"}, {"kind": "filter", "binding": "name"}}}
	status, data := request(t, admin, "POST", root+"publish", map[string]any{"revision": 0, "page": page})
	if status != 200 {
		t.Fatal(status, string(data))
	}
	rows := func(preview bool, detail map[string]any, filtered bool, want int) store.QueryResult {
		t.Helper()
		client, action := reader, "run"
		body := map[string]any{"operation": "rows", "widget": 0, "version": 1}
		if detail != nil {
			body["detailPage"] = detail
		}
		if filtered {
			body["selections"] = []map[string]any{{"widget": 1, "value": "batch"}}
		}
		if preview {
			client, action = admin, "preview"
			body["draft"] = page
		}
		status, data := request(t, client, "POST", root+action, body)
		if status != want {
			t.Fatalf("%s %v: %d %s", action, detail, status, data)
		}
		var result store.QueryResult
		if want == 200 {
			must(t, json.Unmarshal(data, &result))
		}
		return result
	}
	first := rows(false, nil, false, 200)
	if len(first.Rows) != 200 || !first.Truncated || first.Rows[0]["id"] != float64(1) {
		t.Fatal("legacy first page", first.RowCount, first.Truncated)
	}
	last := rows(false, map[string]any{"offset": 200}, false, 200)
	if len(last.Rows) != 2 || last.Truncated || last.Rows[0]["id"] != float64(299) || last.Rows[1]["id"] != float64(300) {
		t.Fatal(last)
	}
	descending := map[string]any{"field": "id", "direction": "desc"}
	result := rows(false, descending, false, 200)
	if result.Rows[0]["id"] != float64(300) {
		t.Fatal("did not sort all records")
	}
	adminRows := rows(true, descending, false, 200)
	if len(adminRows.Rows) != 1 || adminRows.Rows[0]["id"] != float64(2) {
		t.Fatal(adminRows)
	}
	for _, bad := range []map[string]any{{"field": "secret", "direction": "asc"}, {"field": "id", "direction": "other"}, {"offset": -1}} {
		rows(false, bad, false, 400)
	}
	cfg, err = f.c.Get("default")
	must(t, err)
	cfg.Config.Tables[0].MaxRows = 2
	must(t, f.c.Save(f.ctx, *cfg))
	order := map[string]any{"field": "name", "direction": "asc", "offset": 2}
	second := rows(false, order, true, 200)
	if second.EffectiveMaxRows != 2 || !second.Truncated || len(second.Rows) != 2 || second.Rows[0]["id"] != float64(103) || second.Rows[1]["id"] != float64(104) {
		t.Fatal(second)
	}
	order["offset"] = 198
	last = rows(false, order, true, 200)
	if len(last.Rows) != 2 || last.Truncated || last.Rows[0]["id"] != float64(299) {
		t.Fatal(last)
	}
	// The physical primary key is no longer available for breaking ties.
	cfg, err = f.c.Get("default")
	must(t, err)
	cfg.Config.Tables[0].Columns = []string{"name"}
	must(t, f.c.Save(f.ctx, *cfg))
	noKey := rows(false, map[string]any{"offset": 199}, false, 200)
	if len(noKey.Rows) != 2 || len(noKey.Columns) != 1 || noKey.Rows[0]["name"] != "batch" || noKey.Rows[1]["name"] != "one" {
		t.Fatal(noKey)
	}
	rows(false, descending, false, 400)
}

func TestBIBindingDriftAndTypedSelections(t *testing.T) {
	f := setup(t)
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = db.Exec(`ALTER TABLE items ADD COLUMN active BOOLEAN;
 UPDATE items SET active=1 WHERE id=1;
 INSERT INTO items(id,owner_id,name,active) VALUES (9007199254740993,10,NULL,0)`)
	must(t, err)
	must(t, db.Close())
	d, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	srv := api(t, f)
	admin := login(t, srv.URL, "admin", "admin-test-password")
	reader := login(t, srv.URL, "reader", "reader-test-password")
	root := srv.URL + "/api/databases/default/bi/"
	foreign := filepath.Join(t.TempDir(), "other.json")
	must(t, os.WriteFile(foreign, []byte(`{"database":"other","dimensions":[{"id":"other-only"}],"metrics":[{"id":"count"}]}`), 0600))
	t.Setenv("DATASCOPE_BI_MODEL", foreign)
	code, data := request(t, admin, "GET", root+"editor", nil)
	var metadata struct {
		Dimensions []any
		Datasets   []any
	}
	must(t, json.Unmarshal(data, &metadata))
	if code != 200 || len(metadata.Dimensions) != 0 || len(metadata.Datasets) != 1 {
		t.Fatal(code, string(data))
	}
	page := map[string]any{"title": "Schema changes", "table": "items", "widgets": []map[string]string{
		{"kind": "chart", "binding": "secret", "metric": "count"}, {"kind": "kpi", "binding": "count"},
		{"kind": "filter", "binding": "id"}, {"kind": "filter", "binding": "active"}, {"kind": "filter", "binding": "name"},
	}}
	code, data = request(t, admin, "POST", root+"publish", map[string]any{"revision": 0, "page": page})
	if code != 200 {
		t.Fatal(code, string(data))
	}
	d.Config.Tables[0].Columns = []string{"id", "active", "name"}
	must(t, f.c.Save(f.ctx, *d))
	run := func(index int, op string, s []map[string]any, want int) []map[string]any {
		t.Helper()
		status, body := request(t, reader, "POST", root+"run", map[string]any{"version": 1, "widget": index, "operation": op, "selections": s})
		if status != want {
			t.Fatalf("widget %d: %d %s", index, status, body)
		}
		var out store.QueryResult
		if status == 200 {
			must(t, json.Unmarshal(body, &out))
		}
		return out.Rows
	}
	run(0, "value", nil, 400)
	if got := run(1, "value", nil, 200); got[0]["value"] != float64(3) {
		t.Fatal(got)
	}
	run(1, "value", []map[string]any{{"widget": 0, "value": "stale"}}, 400)
	for _, selection := range []map[string]any{{"widget": 2, "value": "9007199254740993"}, {"widget": 3, "value": false}, {"widget": 4, "values": []any{nil}}} {
		if got := run(1, "value", []map[string]any{selection}, 200); got[0]["value"] != float64(1) {
			t.Fatalf("%v: %v", selection, got)
		}
	}
	if got := run(2, "options", nil, 200); got[len(got)-1]["label"] != "9007199254740993" {
		t.Fatal(got)
	}
	if got := run(4, "options", nil, 200); got[0]["label"] != nil {
		t.Fatal(got)
	}
	code, data = request(t, admin, "POST", root+"save", map[string]any{"revision": 1, "page": page})
	if code != 400 || !strings.Contains(string(data), "第 1 个组件") {
		t.Fatal(code, string(data))
	}
}

func TestBICrossTableFieldMappings(t *testing.T) {
	t.Setenv("DATASCOPE_BI_MODEL", "")
	f := setup(t)
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = db.Exec(`ALTER TABLE items ADD COLUMN order_date DATE;
 CREATE TABLE payments(owner_id INTEGER, region TEXT, paid_date DATE, amount INTEGER);
 INSERT INTO payments VALUES (10,'one','2026-01-01',3),(10,'three','2026-01-31',7),(10,'one','2026-02-01',11),(10,'other','2026-01-12',13),(20,'one','2026-01-31',100);`)
	must(t, err)
	must(t, db.Close())
	d, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	for _, policy := range d.Config.Tables {
		if policy.Table == "payments" {
			enabled := true
			policy.Enabled = &enabled
			policy.Passthrough = false
			policy.Scheme = "CUSTOM"
			policy.SQL = "SELECT * FROM main.payments WHERE owner_id = ${userId}"
		}
	}
	must(t, f.c.Save(f.ctx, *d))
	server := api(t, f)
	root := server.URL + "/api/databases/default/bi/"
	admin := login(t, server.URL, "admin", "admin-test-password")
	reader := login(t, server.URL, "reader", "reader-test-password")
	fields := map[string]string{"region": "region", "date": "paid_date"}
	cards := []map[string]any{
		{"id": "region", "kind": "filter", "binding": "name"},
		{"id": "date", "kind": "date", "binding": "order_date"},
		{"id": "amount", "kind": "kpi", "binding": "sum:amount", "table": "payments", "filterFields": fields},
		{"id": "baseline", "kind": "kpi", "binding": "sum:amount", "table": "payments"},
	}
	page := map[string]any{"title": "Cross-table", "table": "items", "widgets": cards}
	check := func(client *http.Client, action string, body any, want int) []byte {
		t.Helper()
		status, raw := request(t, client, "POST", root+action, body)
		if status != want {
			t.Fatalf("%s: %d %s", action, status, raw)
		}
		return raw
	}
	query := map[string]any{"widget": 2, "draft": page, "version": 1, "operation": "value", "selections": []map[string]any{{"widget": 0, "values": []string{"one", "three"}}}, "start": "2026-01-01", "end": "2026-01-31"}
	value := func(client *http.Client, action string, want float64) {
		t.Helper()
		var out store.QueryResult
		must(t, json.Unmarshal(check(client, action, query, 200), &out))
		if len(out.Rows) != 1 || out.Rows[0]["value"] != want {
			t.Fatalf("%s: want %v, got %v", action, want, out.Rows)
		}
	}
	value(admin, "preview", 100)
	check(admin, "publish", map[string]any{"page": page, "revision": 0}, 200)
	delete(query, "draft")
	value(reader, "run", 10)
	query["widget"] = 3
	value(reader, "run", 34)
	status, raw := request(t, reader, "GET", root+"page", nil)
	var metadata struct{ Datasets []struct{ ID string } }
	must(t, json.Unmarshal(raw, &metadata))
	if status != 200 || len(metadata.Datasets) != 2 {
		t.Fatalf("published sources: %d %s", status, raw)
	}
	fields["date"] = "region"
	check(admin, "save", map[string]any{"page": page, "revision": 1}, 400)
	fields["date"] = "paid_date"
	fields["region"] = "unknown"
	check(admin, "save", map[string]any{"page": page, "revision": 1}, 400)
}
