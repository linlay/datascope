package platform_test

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"datascope-server/internal/application"
	"datascope-server/internal/audit"
	"datascope-server/internal/catalog"
	"datascope-server/internal/datasource"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func invokeManagement(t *testing.T, session *mcp.ClientSession, tool, action string, args map[string]any, result any) {
	t.Helper()
	out, err := callMCP(t, session, tool, map[string]any{"action": action, "args": args})
	must(t, err)
	if out.IsError {
		t.Fatalf("%s %s: %v", tool, action, out.Content)
	}
	if result != nil {
		raw, err := json.Marshal(out.StructuredContent)
		must(t, err)
		must(t, json.Unmarshal(raw, result))
	}
}

func TestManagementMCPImportClientFiles(t *testing.T) {
	f := setup(t)
	admin := managementSession(t, f, f.admin.ID)
	reader := managementSession(t, f, f.reader.ID)
	csvFile := filepath.Join(t.TempDir(), "local.csv")
	// The real HTTP request exceeds both the audit prefix and the SDK default.
	const prefix = "id,note\n001,"
	const cellSize = catalog.MaxImportFileBytes - len(prefix)
	must(t, os.WriteFile(csvFile, []byte(prefix+strings.Repeat("x", cellSize)), 0600))
	for _, tc := range []struct {
		format, path, check string
		want                int
	}{
		{"csv", csvFile, "SELECT length(note) FROM data WHERE id='001'", cellSize},
		{"sqlite", f.st.Path(), "SELECT count(*) FROM items", 3},
	} {
		t.Run(tc.format, func(t *testing.T) {
			data, err := os.ReadFile(tc.path)
			must(t, err)
			args := map[string]any{"resourceType": "database", "name": "Local " + tc.format, "format": tc.format, "content_base64": base64.StdEncoding.EncodeToString(data)}
			var created application.DatabaseView
			invokeManagement(t, admin, "datascope_manage", "import_file", args, &created)
			if created.ID == "" || filepath.Dir(created.Path) != f.c.LocalSQLiteRoot() || created.Discovery == nil {
				t.Fatal("missing managed copy or schema discovery")
			}
			db, err := sql.Open("sqlite", created.Path)
			must(t, err)
			defer db.Close()
			var n int
			must(t, db.QueryRow(tc.check).Scan(&n))
			if n != tc.want {
				t.Fatalf("imported value %d, want %d", n, tc.want)
			}
		})
	}
	f.a.Flush(f.ctx)
	events, err := f.a.Search(f.ctx, audit.Filter{Kind: "mcp.request", Source: "management-mcp", Tool: "datascope_manage"})
	must(t, err)
	if len(events.Items) != 2 {
		t.Fatalf("expected an audited call for each file, got %d", len(events.Items))
	}
	for _, event := range events.Items {
		detail, err := json.Marshal(event.Detail)
		must(t, err)
		if !strings.Contains(string(detail), `"content_base64":"[redacted]"`) || !strings.Contains(string(detail), `"action":"import_file"`) {
			t.Fatal("file payload was not recorded as a redacted import")
		}
	}
	args := map[string]any{"resourceType": "database", "name": "denied", "format": "csv", "content_base64": "aWQKMQ=="}
	out, err := callMCP(t, reader, "datascope_manage", map[string]any{"action": "import_file", "args": args})
	must(t, err)
	if out.IsError {
		t.Fatal("member could not import personal file")
	}
	args["format"] = "sqlite"
	out, err = callMCP(t, admin, "datascope_manage", map[string]any{"action": "import_file", "args": args})
	must(t, err)
	if !out.IsError {
		t.Fatal("accepted CSV bytes as SQLite")
	}
	files, err := filepath.Glob(filepath.Join(f.c.LocalSQLiteRoot(), "upload-*"))
	must(t, err)
	if len(files) != 3 {
		t.Fatalf("unexpected import files: %v", files)
	}
}

func TestManagementMCPSourceWorkflow(t *testing.T) {
	f, external := importFixture(t)
	admin := managementSession(t, f, f.admin.ID)
	reader := managementSession(t, f, f.reader.ID)
	out, err := callMCP(t, reader, "datascope_describe", map[string]any{"tool": "datascope_manage", "resourceType": "import_task", "action": "save"})
	must(t, err)
	raw, err := json.Marshal(out.StructuredContent)
	must(t, err)
	if out.IsError || !strings.Contains(string(raw), `"argsSchema"`) || !strings.Contains(string(raw), `"schedule"`) {
		t.Fatalf("missing nested parameter discovery: %s", raw)
	}
	out, err = callMCP(t, reader, "datascope_query", map[string]any{"action": "list", "args": map[string]any{"resourceType": "data_source", "database_id": "default"}})
	must(t, err)
	if !out.IsError {
		t.Fatal("schema discovery conferred database access")
	}
	invoke := func(tool, resource, action string, args map[string]any, result any) {
		t.Helper()
		args["resourceType"], args["database_id"] = resource, "default"
		invokeManagement(t, admin, tool, action, args, result)
	}
	external.ID = "from_mcp"
	var saved datasource.Connection
	invoke("datascope_manage", "source_connection", "save", map[string]any{"source_connection": external}, &saved)
	var tables struct{ Tables []string }
	invoke("datascope_inspect", "source_connection", "inspect", map[string]any{"id": saved.ID}, &tables)
	if saved.Revision != 1 || len(tables.Tables) != 1 || tables.Tables[0] != "records" {
		t.Fatalf("unexpected connection or tables: %+v %+v", saved, tables)
	}
	job := datasource.Task{ID: "mcp_import", Name: "MCP import", Sources: []string{saved.ID}, Schedule: datasource.Schedule{Mode: "manual"}, Script: `function main(params){const rows=sources.get("from_mcp").query("SELECT id FROM records WHERE id=?",[params.id]);db.target().update("INSERT INTO imported(id) VALUES(?)",[rows[0].id]);}`}
	invoke("datascope_manage", "import_task", "save", map[string]any{"import_task": job}, &job)
	var overview datasource.Overview
	invoke("datascope_query", "data_source", "list", map[string]any{}, &overview)
	if len(overview.Tasks) != 1 || overview.Tasks[0].ID != job.ID {
		t.Fatal("saved task missing from overview")
	}
	for _, tc := range []struct {
		action, status string
		count          int
	}{{"trial", "rolled_back", 0}, {"run", "succeeded", 1}} {
		var run datasource.Run
		invoke("datascope_manage", "import_task", tc.action, map[string]any{"id": job.ID, "parameters": map[string]any{"id": 5}}, &run)
		awaitImport(t, f, run.ID)
		invoke("datascope_query", "import_run", "get", map[string]any{"id": run.ID}, &run)
		if run.Status != tc.status || countImported(t, f) != tc.count {
			t.Fatalf("%s: %+v", tc.action, run)
		}
	}
	job.Script = "function main(){while(true){}}"
	invoke("datascope_manage", "import_task", "save", map[string]any{"import_task": job}, &job)
	var run datasource.Run
	invoke("datascope_manage", "import_task", "run", map[string]any{"id": job.ID}, &run)
	invoke("datascope_manage", "import_run", "stop", map[string]any{"id": run.ID}, nil)
	if finished := awaitImport(t, f, run.ID); finished.Status != "stopped" {
		t.Fatalf("stop failed: %+v", finished)
	}
	invoke("datascope_manage", "import_task", "delete", map[string]any{"id": job.ID}, nil)
	invoke("datascope_manage", "source_connection", "delete", map[string]any{"id": saved.ID}, nil)
	invoke("datascope_query", "data_source", "list", map[string]any{}, &overview)
	if len(overview.Tasks) != 0 || len(overview.Connections) != 1 {
		t.Fatal("task or source still present after delete")
	}
}
