package catalog

import (
	"strings"
	"testing"
)

func TestImportNamingAndConversions(t *testing.T) {
	used := map[string]bool{}
	for _, c := range []struct{ source, want string }{
		{"Customer ID", "customer_id"}, {"客户编号", "c_002"}, {"Customer-ID", "customer_id_2"}, {"select", "c_select"}, {"123", "c_123"}, {"", "c_006"},
	} {
		if got := defaultImportName(c.source, "c", len(used), used); got != c.want {
			t.Fatalf("%q: got %s want %s", c.source, got, c.want)
		}
	}
	for _, c := range []struct{ value, typ string }{
		{"1.5", "INTEGER"}, {"9223372036854775808", "INTEGER"}, {"NaN", "REAL"}, {"Inf", "REAL"}, {"yes", "BOOLEAN"}, {"2026-02-30", "DATE"}, {"yesterday", "DATETIME"},
	} {
		if _, err := convertImportValue(c.value, c.typ); err == nil {
			t.Fatalf("accepted invalid %s value %q", c.typ, c.value)
		}
	}
	for _, c := range []struct{ value, typ string }{
		{"-123", "INTEGER"}, {"1.25e2", "REAL"}, {"FALSE", "BOOLEAN"}, {"2026-12-02", "DATE"}, {"2026-12-02T08:09:10+08:00", "DATETIME"}, {"2026-12-02 08:09:10", "DATETIME"},
	} {
		if _, err := convertImportValue(c.value, c.typ); err != nil {
			t.Fatal(err)
		}
	}
	if value, err := convertImportValue("001", "TEXT"); err != nil || value != "001" {
		t.Fatal("text lost leading zeros")
	}
	if value, err := convertImportValue(" ", "INTEGER"); err != nil || value != nil {
		t.Fatal("empty typed cell must be NULL")
	}
	long := strings.Repeat("a", 63)
	used = map[string]bool{long: true}
	if name := defaultImportName(long, "t", 0, used); len(name) > 63 || !strings.HasSuffix(name, "_2") {
		t.Fatalf("invalid deduplicated name: %s", name)
	}
}
