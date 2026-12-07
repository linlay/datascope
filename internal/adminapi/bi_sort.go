package adminapi

import (
	parser "github.com/rqlite/sql"
	"strings"
)

// Move a model's outer LIMIT (including its offset) after the requested sort.
// Nested limits are part of the model's source and retain their original scope.
func biModelGroupLimit(query string) (string, string) {
	query = strings.TrimSuffix(strings.TrimSpace(query), ";")
	if !strings.Contains(strings.ToLower(query), "limit") {
		return query, ""
	}
	stmt, err := parser.NewParser(strings.NewReader(query)).ParseStatement()
	sel, ok := stmt.(*parser.SelectStatement)
	if err != nil || !ok || !sel.Limit.IsValid() {
		return query, ""
	}
	src := []rune(query)
	offset := sel.Limit.Offset
	return string(src[:offset]), " " + string(src[offset:])
}

const biGroupLimit = 200

func (w biWidget) rankingLimit() int {
	if w.TopN != nil {
		return *w.TopN
	}
	return 10
}

func (w biWidget) sortByMetric() bool { return w.Sort == "metricAsc" || w.Sort == "metricDesc" }

// build returns an unbounded grouped query. The query service applies the
// transport and policy limits only after ordering the complete aggregate.
func biSortedGroups(w biWidget, key, seriesKey string, build func(withSeries bool, order string) string) string {
	series := w.Series != ""
	if w.Sort == "" {
		order := " ORDER BY value DESC, " + key
		if series {
			order = " ORDER BY " + key + ", series"
		} else if w.Kind == "line" || w.Kind == "filter" {
			order = " ORDER BY " + key
		}
		return build(series, order)
	}
	direction := " ASC"
	if w.Sort == "groupDesc" || w.Sort == "metricDesc" {
		direction = " DESC"
	}
	from := " FROM (" + build(series, "") + ") cells"
	groupTie := ""
	if key != "label" {
		groupTie = ", cells." + key
	}
	order := "cells.label" + direction + groupTie
	if w.sortByMetric() {
		metric := "cells.value"
		if series {
			// Recompute each primary group's metric over its original rows. A
			// sum of series averages or distinct counts would rank groups wrongly.
			equal := func(field string) string {
				a, b := "cells."+field, "totals."+field
				return "(" + a + " = " + b + " OR (" + a + " IS NULL AND " + b + " IS NULL))"
			}
			on := equal(key)
			if key != "label" {
				on += " AND " + equal("label")
			}
			from += " JOIN (" + build(false, "") + ") totals ON " + on
			metric = "totals.value"
		}
		order = "CASE WHEN " + metric + " IS NULL THEN 1 ELSE 0 END, " + metric + direction + ", cells.label" + groupTie
	}
	if series {
		order += ", cells.series"
		if seriesKey != "series" {
			order += ", cells." + seriesKey
		}
	}
	return "SELECT cells.*" + from + " ORDER BY " + order
}
