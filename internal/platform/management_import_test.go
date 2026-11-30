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
