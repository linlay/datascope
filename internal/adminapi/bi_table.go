package adminapi

import (
	"errors"
	"strings"

	"datascope-server/internal/bi"
)

// Page bindings have already been checked against the current source policy.
func biTableQuery(ds bi.Dataset, page biPage, index int, operation string, filter, group *string, nullGroup bool) (string, map[string]any, error) {
	params := map[string]any{}
	conditions := []string{}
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
		case c.Kind == "chart" && w.Kind != "filter" && w.Kind != "chart":
			if nullGroup {
				conditions = append(conditions, field+" IS NULL")
			} else if group != nil {
				conditions = append(conditions, field+" = :arg_group")
				params["arg_group"] = *group
			}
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
		return "SELECT DISTINCT " + field + " AS label" + tail + " WHERE " + field + " IS NOT NULL ORDER BY " + field, params, nil
	case w.Kind == "chart" && operation == "value":
		field, _ := ds.Field(w.Binding)
		metric, _ := biFind(ds.Metrics, w.Metric)
		return "SELECT " + field + " AS label, " + metric.Expr + " AS value" + tail + " GROUP BY " + field + " ORDER BY value DESC, " + field, params, nil
	case w.Kind == "kpi" && operation == "value":
		metric, _ := biFind(ds.Metrics, w.Binding)
		return "SELECT " + metric.Expr + " AS value" + tail, params, nil
	}
	return "", nil, errors.New("组件不支持此操作")
}
