package bi

import "testing"

func TestModelMetricAggregation(t *testing.T) {
	for expr, want := range map[string]string{
		"COUNT(*)": "count", " count(o.id) ": "count", "SUM(o.amount)": "sum",
		"COALESCE(SUM(o.total_cents),0)": "sum", "AVG(o.total_cents)": "avg",
		"coalesce(min(price), 0)": "min", "MAX(price)": "max",
		"COUNT(DISTINCT c.id)": "distinct", "sum(distinct amount)": "unknown",
		"sum(amount) / count(*)": "unknown", "coalesce(sum(amount)/count(*),0)": "unknown",
	} {
		if got := modelAggregation(expr); got != want {
			t.Errorf("%s: got %q, want %q", expr, got, want)
		}
	}
}
