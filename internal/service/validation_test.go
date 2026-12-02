package service

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"datascope-server/internal/rewrite"
	"datascope-server/internal/store"
)

func TestInitializationAcceptsNormalizedWorksheetPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workbook.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Sheet1 (OrderID TEXT, Amount TEXT)`); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg, err := rewrite.ParseConfig([]byte(`version: 1
schemes:
  - scheme: open
tables:
  - table: Sheet1
    scheme: open
    passthrough: true
    columns: [OrderID, Amount]
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tables[0].Table != "sheet1" {
		t.Fatal("test requires a normalized policy table name")
	}
	if _, err := New(context.Background(), st, cfg, store.DefaultAsOf); err != nil {
		t.Fatalf("valid worksheet policy rejected: %v", err)
	}
	cfg.Tables[0].Columns = []string{"missing"}
	if _, err := New(context.Background(), st, cfg, store.DefaultAsOf); err == nil {
		t.Fatal("nonexistent worksheet column accepted")
	}
}

func TestInitializationStillRejectsMissingPolicyColumn(t *testing.T) {
	svc := newService(t)
	cfg := svc.Config()
	policy := cfg.Tables[0]
	policy.Columns = []string{"__missing_policy_column__"}
	if _, err := New(context.Background(), svc.Store, cfg, svc.AsOf); err == nil {
		t.Fatal("initialization accepted a nonexistent policy column")
	}
}
