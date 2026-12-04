package platform_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"datascope-server/internal/application"
	"datascope-server/internal/management"
	"datascope-server/internal/mcpserver"
	"datascope-server/internal/rewrite"
	"datascope-server/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRelationshipLifecycle(t *testing.T) {
	f := setup(t)
	db, err := sql.Open("sqlite", f.st.Path())
	must(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE parents(org INTEGER, code INTEGER, PRIMARY KEY(org,code)); CREATE TABLE children(org INTEGER, code INTEGER, FOREIGN KEY(org,code) REFERENCES parents)")
	must(t, err)
	d, err := f.c.Discover(f.ctx, "default")
	must(t, err)
	var fk store.ForeignKey
	for _, table := range d.Discovery.Tables {
		if table.Name == "children" && len(table.ForeignKeys) == 1 {
			fk = table.ForeignKeys[0]
		}
	}
	if len(fk.Pairs) != 2 || fk.Pairs[0].To != "org" || fk.Pairs[1].To != "code" {
		t.Fatalf("composite FK: %+v", fk)
	}
	r := store.Relationship{ID: "parent", Name: "Parent", ReverseName: "Children", From: "children", To: "parents", Pairs: fk.Pairs, ForeignKey: fk.Key, Enabled: true, Cardinality: "many_to_one"}
	in := application.Input{DatabaseID: d.ID, Revision: d.Revision, ETag: d.ETag, Relationships: []store.Relationship{r}}
	_, err = f.app.Call(f.readerContext(), "save_relationships", in)
	if !errors.Is(err, management.ErrDenied) {
		t.Fatalf("reader save: %v", err)
	}
	batch := in
	invalid := r
	invalid.ID = "invalid"
	invalid.Pairs = []store.ColumnPair{{From: "org", To: "missing"}}
	batch.Relationships = []store.Relationship{r, invalid}
	if _, e := f.app.Call(f.ctx, "save_relationships", batch); e == nil {
		t.Fatal("invalid batch accepted")
	}
	// The same revision remains usable after the failed batch.
	_, err = f.app.Call(f.ctx, "save_relationships", in)
	must(t, err)
	_, err = f.app.Call(f.ctx, "save_relationships", in)
	if err == nil {
		t.Fatal("accepted stale revision")
	}
	d, err = f.c.Get(d.ID)
	must(t, err)
	if len(d.Discovery.Relationships) != 1 {
		t.Fatal("relation lost in YAML round-trip")
	}
	for _, p := range d.Config.Tables {
		if p.Table == "parents" || p.Table == "children" {
			*p = rewrite.Policy{Table: p.Table, Scheme: "CUSTOM", Passthrough: true}
		}
	}
	d.Discovery = nil // An older caller saves only policies.
	must(t, f.c.Save(f.ctx, *d))
	get := func() []store.Relationship {
		t.Helper()
		out, err := f.app.Call(f.readerContext(), "list_query_relationships", application.Input{DatabaseID: d.ID, Table: "parents"})
		must(t, err)
		return out.([]store.Relationship)
	}
	if rows := get(); len(rows) != 1 || rows[0].Cardinality != "one_to_many" || rows[0].Name != "Children" {
		t.Fatalf("reverse: %+v", rows)
	}
	describe := func() []store.Relationship {
		t.Helper()
		fresh, err := f.c.Get(d.ID)
		must(t, err)
		svc, err := f.c.Open(f.ctx, fresh)
		must(t, err)
		defer svc.Store.Close()
		left, right := mcp.NewInMemoryTransports()
		ss, err := mcpserver.New(svc, mcpserver.Options{DefaultUserID: 1}).Connect(f.ctx, left, nil)
		must(t, err)
		defer ss.Close()
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(f.ctx, right, nil)
		must(t, err)
		defer cs.Close()
		result, err := cs.CallTool(f.ctx, &mcp.CallToolParams{Name: "describe_table", Arguments: map[string]any{"table": "children"}})
		must(t, err)
		if result.IsError {
			t.Fatal(result.Content)
		}
		raw, err := json.Marshal(result.StructuredContent)
		must(t, err)
		var out struct {
			DDL           string
			Columns       []store.Column
			Relationships []store.Relationship
			ForeignKeys   []store.ForeignKey `json:"foreign_keys"`
		}
		must(t, json.Unmarshal(raw, &out))
		if len(out.ForeignKeys) > 0 {
			t.Fatal("raw constraints disclosed")
		}
		if len(out.Relationships) == 0 {
			if out.DDL != "" {
				t.Fatal("DDL exposes restricted key")
			}
			for _, c := range out.Columns {
				if c.References != "" {
					t.Fatal("field exposes restricted key")
				}
			}
		}
		return out.Relationships
	}
	if len(describe()) != 1 {
		t.Fatal("MCP did not return relation")
	}
	d, err = f.c.Get(d.ID)
	must(t, err)
	for _, p := range d.Config.Tables {
		if p.Table == "parents" {
			p.Columns = []string{"code"}
		}
	}
	must(t, f.c.Save(f.ctx, *d))
	if len(get()) != 0 || len(describe()) != 0 {
		t.Fatal("partial compound key exposed")
	}
}
