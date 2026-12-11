package catalog

import (
	"datascope-server/internal/store"
	parser "github.com/rqlite/sql"
	"strings"
	"testing"
)

func TestCloneReferencesResolveSchemaBeforeCheckingColumns(t *testing.T) {
	actual := []store.TableSchema{
		{Name: "ops.jobs", Columns: []store.Column{{Name: "id"}, {Name: "owner"}}},
		{Name: "archive.jobs", Columns: []store.Column{{Name: "id"}, {Name: "archived_at"}}},
	}
	for _, tc := range []struct {
		schema, statement string
		ok                bool
	}{
		{"", "SELECT j.owner FROM ops.jobs j", true},
		{"ops", "UPDATE jobs SET owner='x' WHERE id=1", true},
		{"", "INSERT INTO ops.jobs(id,owner) VALUES(1,'x')", true},
		{"", "SELECT j.archived_at FROM ops.jobs j", false},
		{"", "UPDATE archive.jobs SET owner='x' WHERE id=1", false},
		{"", "SELECT j.id FROM jobs j", false},
		{"ops", "SELECT j.id FROM missing.jobs j", false},
	} {
		stmt, err := parser.NewParser(strings.NewReader(tc.statement)).ParseStatement()
		if err != nil {
			t.Fatal(err)
		}
		out := new(ClonePreview)
		checkCloneReferences(stmt, actual, "mysql", tc.schema, "action", out)
		if (len(out.Issues) == 0) != tc.ok {
			t.Errorf("%s: %v", tc.statement, out.Issues)
		}
	}
}
