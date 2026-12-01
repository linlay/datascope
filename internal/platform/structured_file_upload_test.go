package platform_test

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"datascope-server/internal/application"
	"github.com/xuri/excelize/v2"
)

func TestStructuredFileUploads(t *testing.T) {
	f := setup(t)
	srv := api(t, f)
	client := login(t, srv.URL, "admin", "admin-test-password")
	upload := func(format string, data []byte) (int, []byte) {
		t.Helper()
		resp, err := client.Post(srv.URL+"/api/databases/import?name=Uploaded&format="+format, "application/octet-stream", bytes.NewReader(data))
		must(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		must(t, err)
		return resp.StatusCode, body
	}
	b := excelize.NewFile()
	defer b.Close()
	_, err := b.NewSheet("明细")
	must(t, err)
	_, err = b.NewSheet("Hidden")
	must(t, err)
	must(t, b.SetCellValue("Hidden", "A1", "Private"))
	must(t, b.SetSheetVisible("Hidden", false))
	must(t, b.SetCellValue("Sheet1", "A1", "id"))
	must(t, b.SetCellValue("Sheet1", "A2", "001"))
	must(t, b.SetCellValue("明细", "A1", "item"))
	must(t, b.SetCellValue("明细", "A2", "笔"))
	xlsx, err := b.WriteToBuffer()
	must(t, err)
	cases := []struct {
		format string
		data   []byte
		query  string
	}{
		{"xlsx", xlsx.Bytes(), `SELECT count(*) FROM Sheet1,明细 WHERE id='001' AND item='笔' AND NOT EXISTS (SELECT 1 FROM sqlite_master WHERE name='Hidden')`},
		{"tsv", []byte("\xef\xbb\xbfid\tnote\n001\t\"a\tb\""), "SELECT count(*) FROM data WHERE id='001' AND note='a\tb'"},
		{"json", []byte(`[{"id":"001","amount":1.5,"meta":{"tag":true}},{"extra":1}]`), `SELECT count(*) FROM data WHERE typeof(amount)='real' AND id='001' AND extra IS NULL AND json_extract(meta,'$.tag')=1`},
		{"jsonl", append(bytes.Repeat([]byte(" "), 1<<20), []byte("{\"a\":true}\n{\"a\":false}")...), "SELECT count(*) FROM data WHERE a=1"},
		{"ndjson", []byte("{\"a\":1}\n"), "SELECT count(*) FROM data WHERE a=1"},
		{"jsonld", []byte(`{"@context":"https://invalid.invalid/context","@graph":[{"@id":"item","tags":["a","b"]}]}`), `SELECT count(*) FROM data WHERE "@id"='item' AND json_array_length(tags)=2`},
	}
	for _, c := range cases {
		t.Run(c.format, func(t *testing.T) {
			status, body := upload(c.format, c.data)
			if status != http.StatusOK {
				t.Fatalf("upload: %d %s", status, body)
			}
			var d application.DatabaseView
			must(t, json.Unmarshal(body, &d))
			db, err := sql.Open("sqlite", d.Path)
			must(t, err)
			defer db.Close()
			var count int
			must(t, db.QueryRow(c.query).Scan(&count))
			if count != 1 {
				t.Fatalf("unexpected imported data: %d", count)
			}
		})
	}
	session := managementSession(t, f, f.admin.ID)
	var imported application.DatabaseView
	invokeManagement(t, session, "datascope_manage", "import_file", map[string]any{
		"resourceType": "database", "name": "JSONL via MCP", "format": "jsonl",
		"content_base64": base64.StdEncoding.EncodeToString([]byte(`{"id":1}`)),
	}, &imported)
	if imported.ID == "" || imported.Discovery == nil || len(imported.Discovery.Tables) != 1 {
		t.Fatal("MCP import did not discover JSONL table")
	}
	before, err := filepath.Glob(filepath.Join(f.c.LocalSQLiteRoot(), "upload-*"))
	must(t, err)
	for _, invalid := range []struct{ format, body string }{{"xlsx", "invalid"}, {"json", "[1]"}, {"json", "{} trailing"}, {"jsonl", "{\"x\":1}\n42"}, {"tsv", "a\ta\n1\t2"}, {"jsonld", `{"@graph":{}}`}} {
		if status, _ := upload(invalid.format, []byte(invalid.body)); status == 200 {
			t.Fatalf("accepted invalid %s", invalid.format)
		}
	}
	after, err := filepath.Glob(filepath.Join(f.c.LocalSQLiteRoot(), "upload-*"))
	must(t, err)
	if len(before) != len(after) {
		t.Fatal("failed upload left a database file")
	}
}
