package adminapi

import (
	"errors"
	"strings"

	"datascope-server/internal/bi"
)

// ISO date prefixes provide sortable day, month and year buckets on native and ISO text dates.
func biGroupField(ds bi.Dataset, page biPage, binding string) string {
	field, _ := ds.Field(binding)
	for _, c := range page.Widgets {
		if c.Kind != "date" || c.Binding != binding || c.Grain == "" {
			continue
		}
		choice, _ := biFind(ds.Dimensions, binding)
		if choice.NativeDate && (ds.Driver == "oracle" || ds.Driver == "dameng" || ds.Driver == "postgresql") {
			pattern := map[string]string{"day": "YYYY-MM-DD", "month": "YYYY-MM", "year": "YYYY"}[c.Grain]
			return "TO_CHAR(" + field + ", '" + pattern + "')"
		}
		length := map[string]string{"day": "10", "month": "7", "year": "4"}[c.Grain]
		if choice.NativeDate && (ds.Driver == "mysql" || ds.Driver == "oceanbase") {
			field = "CAST(" + field + " AS CHAR)"
		}
		return "SUBSTR(" + field + ", 1, " + length + ")"
	}
	return field
}

// Page bindings have already been checked against the current source policy.
func biTableQuery(ds bi.Dataset, page biPage, index int, operation string, filter, group *string, nullGroup bool, dateCondition string, linked []string) (string, map[string]any, error) {
	params := map[string]any{}
	conditions := append([]string{}, linked...)
	if dateCondition != "" {
		conditions = append(conditions, dateCondition)
	}
	w := page.Widgets[index]
	for _, c := range page.Widgets {
		if c.Kind != "filter" && c.Kind != "chart" {
			continue
		}
		field, err := ds.Field(c.Binding)
		if err != nil {
			return "", nil, err
		}
		switch {
		case c.Kind == "filter" && w.Kind != "filter" && filter != nil:
			conditions = append(conditions, field+" = :arg_filter")
			params["arg_filter"] = *filter
			filter = nil // Legacy scalar requests address the first configured filter.
		case c.Kind == "chart" && (w.Kind == "kpi" || w.Kind == "table"):
			field = biGroupField(ds, page, c.Binding)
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
		return "SELECT " + strings.Join(fields, ", ") + tail, params, nil
	case w.Kind == "filter" && operation == "options":
		field, _ := ds.Field(w.Binding)
		join := " WHERE "
		if len(conditions) > 0 {
			join = " AND "
		}
		return "SELECT DISTINCT " + field + " AS label" + tail + join + field + " IS NOT NULL ORDER BY " + field, params, nil
	case biGrouped(w.Kind) && operation == "value":
		field := biGroupField(ds, page, w.Binding)
		metric, _ := biFind(ds.Metrics, w.Metric)
		tail += " GROUP BY " + field
		projection := ""
		if w.Series != "" {
			series := biGroupField(ds, page, w.Series)
			projection = ", " + series + " AS series"
			tail += ", " + series
		}
		if w.Kind == "ranking" {
			tail += " HAVING " + metric.Expr + " IS NOT NULL"
		}
		if w.Series != "" {
			tail += " ORDER BY " + field + ", series"
		} else if w.Kind == "line" {
			tail += " ORDER BY " + field
		} else {
			tail += " ORDER BY value DESC, " + field
		}
		return "SELECT " + field + " AS label" + projection + ", " + metric.Expr + " AS value" + tail, params, nil
	case w.Kind == "kpi" && operation == "value":
		metric, _ := biFind(ds.Metrics, w.Binding)
		return "SELECT " + metric.Expr + " AS value" + tail, params, nil
	}
	return "", nil, errors.New("组件不支持此操作")
}
