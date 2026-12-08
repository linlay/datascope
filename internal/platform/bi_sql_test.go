package platform_test

import (
	"database/sql"
	"datascope-server/internal/store"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestBISQLCardPreviewPublishAndReader(t *testing.T) {
	f := setup(t)
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	_, err = db.Exec(`ALTER TABLE items ADD COLUMN order_date DATE;
 UPDATE items SET order_date='2026-01-31';
 CREATE TABLE bookings(item_id INTEGER,amount INTEGER);
 INSERT INTO bookings VALUES(1,5),(2,30),(3,8);`)
	must(t, err)
	must(t, db.Close())
	d, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	for _, policy := range d.Config.Tables {
		if policy.Table == "bookings" {
			enabled := true
			policy.Enabled = &enabled
		}
		if policy.Table == "items" {
			policy.Columns = []string{"id", "name", "order_date", "owner_id"}
		}
	}
	must(t, f.c.Save(f.ctx, *d))
	setItemMask(t, f, "owner_id", &store.Masking{Type: "omit"})
	server := api(t, f)
	url := server.URL + "/api/databases/default/bi/"
	admin := login(t, server.URL, "admin", "admin-test-password")
	reader := login(t, server.URL, "reader", "reader-test-password")
	query := map[string]any{"title": "到账额", "description": "当期实际到账", "format": "decimal2", "unit": "元", "text": "SELECT SUM(b.amount) AS receipts FROM bookings b JOIN items i ON i.id=b.item_id WHERE BI_FILTER(:arg_region,i.name) AND BI_FILTER(:arg_day,i.order_date)", "value": "receipts", "params": map[string]string{"arg_region": "region", "arg_day": "day"}}
	cards := []map[string]any{{"kind": "filter", "binding": "name", "id": "region"}, {"kind": "date", "binding": "order_date", "id": "day", "preset": "monthToDate"}, {"kind": "kpi", "id": "metric", "query": query}}
	page := map[string]any{"title": "SQL card", "table": "items", "widgets": cards}
	body := map[string]any{"operation": "sql", "widget": 2, "draft": page, "version": 1, "start": "2026-01-01", "end": "2026-01-31"}
	run := func(client *http.Client, op string, want any) {
		t.Helper()
		status, raw := request(t, client, "POST", url+op, body)
		if status != 200 {
			t.Fatalf("%s: %d %s", op, status, raw)
		}
		var out store.QueryResult
		must(t, json.Unmarshal(raw, &out))
		if len(out.Rows) != 1 || out.Rows[0]["receipts"] != want {
			t.Fatalf("want %v: %s", want, raw)
		}
	}
	run(admin, "preview", float64(30))
	status, raw := request(t, admin, "POST", url+"publish", map[string]any{"revision": 0, "page": page})
	if status != 200 {
		t.Fatalf("%d %s", status, raw)
	}
	query["origin"] = map[string]any{"board": "default", "version": 1, "widget": 2}
	status, raw = request(t, admin, "POST", url+"linked/publish", map[string]any{"revision": 0, "page": page})
	if status != 200 {
		t.Fatal(status, string(raw))
	}
	status, raw = request(t, admin, "GET", url+"editor", nil)
	if status != 200 || !strings.Contains(string(raw), "SQL card (linked)") {
		t.Fatal(status, string(raw))
	}
	query["origin"] = map[string]any{"board": "default", "version": 99, "widget": 2}
	status, raw = request(t, admin, "POST", url+"linked/save", map[string]any{"revision": 1, "page": page})
	if status != 400 {
		t.Fatal(status, string(raw))
	}
	delete(query, "origin")
	status, raw = request(t, reader, "GET", url+"page", nil)
	if status != 200 || strings.Contains(string(raw), "SELECT SUM") || !strings.Contains(string(raw), "当期实际到账") || !strings.Contains(string(raw), "monthToDate") {
		t.Fatal(status, string(raw))
	}
	body["draft"] = map[string]any{} // Reader runs the published text.
	run(reader, "run", float64(13))
	body["selections"] = []map[string]any{{"widget": 0, "values": []any{"one", "two", nil}}}
	run(reader, "run", float64(5))
	body["end"] = "2026-01-30"
	run(reader, "run", nil)
	query["params"] = map[string]string{"arg_region": "region"}
	query["text"] = "SELECT SUM(id) AS receipts FROM items WHERE name=:arg_region"
	body["draft"] = page
	body["selections"] = []map[string]any{{"widget": 0, "value": "two"}}
	run(admin, "preview", float64(2))
	delete(query, "params")
	for _, invalid := range []string{"SELECT secret AS receipts FROM items", "SELECT COUNT(owner_id) AS receipts FROM items", "SELECT id AS receipts FROM items; SELECT id FROM items", "DELETE FROM items", "SELECT id AS other FROM items", "SELECT :userId AS receipts FROM items"} {
		query["text"] = invalid
		code, b := request(t, admin, "POST", url+"publish", map[string]any{"revision": 1, "page": page})
		if code != 400 && code != 403 {
			t.Fatalf("invalid query accepted: %d %s", code, b)
		}
	}
}
