package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSQLiteDescribeResolvesIdentifierCase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mixed-case.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{
		`CREATE TABLE Sheet1 (OrderID TEXT, Amount TEXT)`,
		`CREATE INDEX sheet_order_idx ON Sheet1(OrderID)`,
		`CREATE TABLE schema_comments (table_name TEXT, column_name TEXT, comment_zh TEXT)`,
		`INSERT INTO schema_comments VALUES ('Sheet1', '', 'Orders'), ('Sheet1', 'OrderID', 'Order identifier')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	st, err := Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, name := range []string{"Sheet1", "sheet1", "SHEET1"} {
		schema, err := st.Describe(context.Background(), name)
		if err != nil {
			t.Fatalf("Describe(%q): %v", name, err)
		}
		if schema.Name != "Sheet1" || schema.Comment != "Orders" || len(schema.Columns) != 2 || schema.Columns[0].Comment != "Order identifier" || !reflect.DeepEqual(schema.Indexes, []string{"sheet_order_idx"}) {
			t.Fatalf("Describe(%q) lost physical metadata: %+v", name, schema)
		}
		cols, err := st.ValidationColumns(context.Background(), name)
		if err != nil || !reflect.DeepEqual(cols, []string{"OrderID", "Amount"}) {
			t.Fatalf("ValidationColumns(%q) = %v, %v", name, cols, err)
		}
	}
	if _, err := st.Describe(context.Background(), "missing"); !errors.Is(err, ErrTableNotFound) {
		t.Fatalf("missing table: %v", err)
	}
}

func TestValidationColumnsUsesOnlyReadabilityProbe(t *testing.T) {
	for _, name := range []string{"mysql", "oceanbase", "postgresql", "oracle", "dameng"} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			c := &probeConn{onQuery: func(query string, _ []driver.NamedValue) (driver.Rows, error) {
				calls++
				if !strings.HasPrefix(query, "SELECT * FROM ") || !strings.HasSuffix(query, " WHERE 1=0") {
					t.Fatalf("unexpected metadata query: %s", query)
				}
				return &probeRows{}, nil
			}}
			s := probeStore(name, c)
			defer s.Close()
			s.engine.Tables = map[string]string{"business.records": "business.records"}
			cols, err := s.ValidationColumns(context.Background(), "business.records")
			if err != nil || !reflect.DeepEqual(cols, []string{"value"}) || calls != 1 || !c.rolledBack {
				t.Fatalf("columns=%v err=%v calls=%d rollback=%v", cols, err, calls, c.rolledBack)
			}
			if name == "oracle" || name == "dameng" {
				if c.setup != "SET TRANSACTION READ ONLY" {
					t.Fatal("missing read-only setup")
				}
			} else if !c.opts.ReadOnly {
				t.Fatal("missing read-only transaction")
			}
			if _, err := s.ValidationColumns(context.Background(), "private.secret"); err == nil || calls != 1 {
				t.Fatal("out-of-scope table reached driver")
			}
			denied := errors.New("SELECT denied")
			c.onQuery = func(string, []driver.NamedValue) (driver.Rows, error) { return nil, denied }
			c.rolledBack = false
			if _, err := s.ValidationColumns(context.Background(), "business.records"); !errors.Is(err, denied) || !c.rolledBack {
				t.Fatalf("readability failure ignored or transaction leaked: %v", err)
			}
		})
	}
}
