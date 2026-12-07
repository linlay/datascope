package store

import "testing"

func TestBIFieldInference(t *testing.T) {
	for _, tc := range []struct {
		col               Column
		role, aggregation string
	}{
		{Column{Name: "customer_name", Type: "VARCHAR(120)"}, "dimension", "distinct"},
		{Column{Name: "candidate", Type: "TEXT"}, "dimension", "distinct"},
		{Column{Name: "storeID", Type: "INT"}, "identifier", "distinct"},
		{Column{Name: "outlet", DisplayName: "门店编号", Type: "NUMBER"}, "identifier", "distinct"},
		{Column{Name: "region", Type: "INTEGER", References: "regions.id"}, "identifier", "distinct"},
		{Column{Name: "orderDate", Type: "TEXT"}, "date", "distinct"},
		{Column{Name: "placed", Type: "timestamp with time zone"}, "date", "distinct"},
		{Column{Name: "revenue", Type: "DECIMAL(10,2)"}, "measure", "sum"},
	} {
		got, err := tc.col.ResolveBI(BIField{})
		if err != nil || got.Role != tc.role || got.DefaultAggregation != tc.aggregation {
			t.Errorf("%s: %+v, %v", tc.col.Name, got, err)
		}
	}
	day := Column{Name: "period", Type: "text"}
	got, err := day.ResolveBI(BIField{Role: "date", Format: "yearMonth"})
	if err != nil || got.Format != "yearMonth" {
		t.Fatal(got, err)
	}
	if _, err = day.ResolveBI(BIField{Role: "dimension", Format: "yearMonth"}); err == nil {
		t.Fatal("date format accepted on an ordinary dimension")
	}
}
