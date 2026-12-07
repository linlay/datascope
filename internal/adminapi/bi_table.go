package adminapi

import (
	"errors"
	"fmt"
	"strings"

	"datascope-server/internal/bi"
	"datascope-server/internal/dialect"
)

// ISO date prefixes provide sortable day, month and year buckets on native and ISO text dates.
func biDateBucket(driver, field, grain string, native bool) string {
	if grain == "" {
		return field
	}
	if native && (driver == "oracle" || driver == "dameng" || driver == "postgresql") {
		pattern := map[string]string{"day": "YYYY-MM-DD", "month": "YYYY-MM", "year": "YYYY"}[grain]
		return "TO_CHAR(" + field + ", '" + pattern + "')"
	}
	if native && (driver == "mysql" || driver == "oceanbase") {
		field = "CAST(" + field + " AS CHAR)"
	}
	length := map[string]string{"day": "10", "month": "7", "year": "4"}[grain]
	return "SUBSTR(" + field + ", 1, " + length + ")"
}

func biGroupField(ds bi.Dataset, binding, grain string) string {
	choice, _ := biFind(ds.Dimensions, binding)
	return biDateBucket(ds.Driver, choice.Expr, grain, choice.NativeDate)
}

func biModelDimension(model bi.Model, binding, grain string) bi.Choice {
	dim, _ := biFind(model.Dimensions, binding)
	if grain != "" {
		dim.Label = biDateBucket(model.Driver, dim.Label, grain, dim.NativeDate)
		dim.Expr = dim.Label
	}
	return dim
}

type biDetailPage struct {
	Offset    uint32 `json:"offset"`
	Field     string `json:"field"`
	Direction string `json:"direction"`
}

func (page biDetailPage) order(ds bi.Dataset) (string, error) {
	var selected string
	order := []string{}
	if page.Field != "" || page.Direction != "" {
		field, err := ds.Field(page.Field)
		if err != nil {
			return "", err
		}
		switch page.Direction {
		case "asc":
			order = append(order, field+" ASC")
		case "desc":
			order = append(order, field+" DESC")
		default:
			return "", errors.New("明细排序方向须为 asc 或 desc")
		}
		selected = field
	}
	for _, key := range ds.DetailKey {
		if key != selected {
			order = append(order, key+" ASC")
		}
	}
	// Fetch one extra row so an exact-size final page has no next page.
	// The query service further reduces this limit under a stricter table policy.
	return " ORDER BY " + strings.Join(order, ", ") + fmt.Sprintf(" LIMIT %d OFFSET %d", biGroupLimit+1, page.Offset), nil
}

// Page bindings have already been checked against the current source policy.
func biTableQuery(ds bi.Dataset, page biPage, index int, operation, search string, filter, group *string, nullGroup bool, dateCondition string, linked []string, detail biDetailPage) (string, map[string]any, error) {
	params := map[string]any{}
	conditions := append([]string{}, linked...)
	if dateCondition != "" {
		conditions = append(conditions, dateCondition)
	}
	w := page.Widgets[index]
	for _, c := range page.Widgets {
		switch {
		case c.Kind == "filter" && w.Kind != "filter" && filter != nil:
			if binding := page.linkedField(c, w); binding != "" {
				field, err := ds.Field(binding)
				if err != nil {
					return "", nil, err
				}
				conditions = append(conditions, field+" = :arg_filter")
				params["arg_filter"] = *filter
			}
			filter = nil // Legacy scalar requests address the first configured filter.
		case c.Kind == "chart" && page.linkedField(c, w) != "" && (w.Kind == "kpi" || w.Kind == "table") && (nullGroup || group != nil):
			field := biGroupField(ds, c.Binding, c.Grain)
			if nullGroup {
				conditions = append(conditions, field+" IS NULL")
			} else if group != nil {
				conditions = append(conditions, field+" = :arg_group")
				params["arg_group"] = *group
			}
			group = nil
			nullGroup = false
		}
	}
	if w.Kind == "filter" && operation == "options" {
		field, err := ds.Field(w.Binding)
		if err != nil {
			return "", nil, err
		}
		if search != "" {
			// PostgreSQL requires a text operand for LIKE, including numeric IDs.
			// Keep the original field for DISTINCT, ordering and typed selections.
			if ds.Driver == "postgresql" {
				field = "CONCAT('', " + field + ")"
			}
			conditions = append(conditions, field+" LIKE :arg_search ESCAPE '!'")
			params["arg_search"] = dialect.ContainsPattern(search)
		}
	}
	tail := " FROM " + ds.From
	if len(conditions) > 0 {
		tail += " WHERE " + strings.Join(conditions, " AND ")
	}
	switch {
	case w.Kind == "table" && operation == "rows":
		fields := make([]string, len(ds.Dimensions))
		for i, c := range ds.Dimensions {
			fields[i] = c.Expr
		}
		order, err := detail.order(ds)
		if err != nil {
			return "", nil, err
		}
		return "SELECT " + strings.Join(fields, ", ") + tail + order, params, nil
	case w.Kind == "filter" && operation == "options":
		field, _ := ds.Field(w.Binding)
		// Keep the null choice reachable on drivers that normally sort nulls last.
		return "SELECT opts.label FROM (SELECT DISTINCT " + field + " AS label" + tail + ") opts ORDER BY CASE WHEN opts.label IS NULL THEN 0 ELSE 1 END, opts.label", params, nil
	case biGrouped(w.Kind) && operation == "value":
		field := biGroupField(ds, w.Binding, w.Grain)
		metric, _ := biFind(ds.Metrics, w.Metric)
		build := func(withSeries bool, order string) string {
			grouping := " GROUP BY " + field
			projection := ""
			if withSeries {
				series := biGroupField(ds, w.Series, w.SeriesGrain)
				projection = ", " + series + " AS series"
				grouping += ", " + series
			}
			if w.Kind == "ranking" {
				grouping += " HAVING " + metric.Expr + " IS NOT NULL"
			}
			return "SELECT " + field + " AS label" + projection + ", " + metric.Expr + " AS value" + tail + grouping + order
		}
		return biSortedGroups(w, "label", "series", build), params, nil
	case w.Kind == "kpi" && operation == "value":
		metric, _ := biFind(ds.Metrics, w.Binding)
		return "SELECT " + metric.Expr + " AS value" + tail, params, nil
	}
	return "", nil, errors.New("组件不支持此操作")
}
