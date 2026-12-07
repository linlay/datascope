package adminapi

import (
	"database/sql"
	"datascope-server/internal/bi"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"datascope-server/internal/application"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
)

type biWidget struct {
	Grain   string `json:"grain,omitempty"`
	Series  string `json:"series,omitempty"`
	Compare string `json:"compare,omitempty"`
	Preset  string `json:"preset,omitempty"`
	Kind    string `json:"kind"`
	Binding string `json:"binding"`
	Metric  string `json:"metric,omitempty"`
}
type biPage struct {
	Theme   string     `json:"theme,omitempty"`
	Table   string     `json:"table,omitempty"`
	Title   string     `json:"title"`
	Widgets []biWidget `json:"widgets"`
}

func biFind(choices []bi.Choice, id string) (bi.Choice, bool) {
	for _, c := range choices {
		if c.ID == id {
			return c, true
		}
	}
	return bi.Choice{}, false
}
func biGrouped(kind string) bool {
	return kind == "pivot" || kind == "chart" || kind == "pie" || kind == "line" || kind == "ranking" || kind == "summary"
}
func validateBI(m bi.Model, p biPage) error {
	switch p.Theme {
	case "", "default", "ocean", "amber", "night":
	default:
		return errors.New("无效的看板主题")
	}
	if strings.TrimSpace(p.Title) == "" || len([]rune(p.Title)) > 80 || len(p.Widgets) > 16 {
		return errors.New("请输入页面标题，最多添加 16 个组件")
	}
	seen := map[string]bool{}
	for _, w := range p.Widgets {
		valid := false
		switch w.Kind {
		case "filter":
			if p.Table != "" {
				_, valid = biFind(m.Dimensions, w.Binding)
			} else {
				_, valid = biFind(m.Dimensions, w.Binding)
				valid = valid || w.Binding == "option"
			}
		case "date":
			if p.Table != "" {
				field, ok := biFind(m.Dimensions, w.Binding)
				valid = ok && field.DateEligible
			} else {
				valid = w.Binding == "date" && m.SupportsDates()
			}
			valid = valid && (w.Grain == "" || p.Table != "" && (w.Grain == "day" || w.Grain == "month" || w.Grain == "year"))
			valid = valid && (w.Preset == "" || w.Preset == "month" || w.Preset == "last30")
		case "table":
			valid = w.Binding == "rows"
		case "kpi":
			_, valid = biFind(m.Metrics, w.Binding)
		case "pivot", "chart", "ranking", "summary", "pie", "line":
			_, dim := biFind(m.Dimensions, w.Binding)
			_, metric := biFind(m.Metrics, w.Metric)
			valid = dim && metric
		}
		if w.Series != "" || w.Kind == "pivot" {
			_, ok := biFind(m.Dimensions, w.Series)
			valid = valid && (p.Table != "" || strings.Contains(m.Group, "{series}")) && ok && w.Series != w.Binding && (w.Kind == "chart" || w.Kind == "line" || w.Kind == "pivot")
		}
		if w.Compare != "" {
			valid = valid && w.Kind == "kpi" && (w.Compare == "year" || w.Compare == "previous")
			hasDate := false
			for _, c := range p.Widgets {
				if c.Kind == "date" {
					hasDate = true
				}
			}
			valid = valid && hasDate
		}
		unique := w.Kind
		if w.Kind == "filter" {
			unique = "filter:" + w.Binding
		}
		singleton := w.Kind == "date" || w.Kind == "table" || w.Kind == "filter"
		if !valid || singleton && seen[unique] {
			return errors.New("无效或重复的组件绑定")
		}
		seen[unique] = true
	}
	return nil
}

type biState struct {
	Revision  int     `json:"revision"`
	Version   int     `json:"version"`
	Draft     *biPage `json:"draft,omitempty"`
	Published *biPage `json:"published,omitempty"`
}

func biRead(app *application.Service, r *http.Request, id string) (biState, error) {
	var s biState
	var draft, pub string
	e := app.Management.DB.QueryRowContext(r.Context(), "SELECT revision,version,draft,published FROM bi_page WHERE source=?", id).Scan(&s.Revision, &s.Version, &draft, &pub)
	if errors.Is(e, sql.ErrNoRows) {
		return s, nil
	}
	if e != nil {
		return s, e
	}
	if e = json.Unmarshal([]byte(draft), &s.Draft); e != nil {
		return s, e
	}
	e = json.Unmarshal([]byte(pub), &s.Published)
	return s, e
}
func biHandler(app *application.Service, w http.ResponseWriter, r *http.Request, id, action string) {
	ctx := r.Context()
	edit := action == "editor" || action == "save" || action == "publish" || action == "restore"
	perm := "query"
	if edit {
		perm = "view.write"
	}
	if err := guard.Require(ctx, app.Management, id, perm); err != nil {
		platformError(w, err)
		return
	}
	m, err := bi.Load(id)
	modelWarning := ""
	if err != nil && !errors.Is(err, bi.ErrDisabled) {
		modelWarning = err.Error()
		m = bi.Model{}
	}
	d, err := app.Catalog.GetContext(ctx, id)
	if err != nil {
		platformError(w, err)
		return
	}
	datasets := bi.Datasets(d)
	resolve := func(p biPage) (bi.Model, *bi.Dataset, error) {
		if p.Table == "" && len(m.Dimensions) > 0 {
			return m, nil, nil
		}
		for i := range datasets {
			ds := &datasets[i]
			if ds.ID == p.Table {
				return bi.Model{Name: ds.Name, Dimensions: ds.Dimensions, Metrics: ds.Metrics}, ds, nil
			}
		}
		return bi.Model{}, nil, errors.New("请选择当前数据库已登记且允许查询的数据表")
	}
	if action == "preview" {
		if err := guard.Require(ctx, app.Management, id, "view.write"); err != nil {
			platformError(w, err)
			return
		}
	}
	state, err := biRead(app, r, id)
	if err != nil {
		platformError(w, err)
		return
	}
	if r.Method == "GET" && (action == "editor" || action == "page") {
		if !edit {
			modelWarning = ""
			state.Draft = nil
			state.Revision = 0
		}
		public := func(src []bi.Choice) []bi.Choice {
			out := make([]bi.Choice, len(src))
			for i, c := range src {
				out[i] = bi.Choice{ID: c.ID, Name: c.Name, Unit: c.Unit, DateEligible: c.DateEligible}
			}
			return out
		}
		available := []bi.Dataset{}
		for _, ds := range datasets {
			if !edit && (state.Published == nil || state.Published.Table != ds.ID) {
				continue
			}
			ds.Dimensions = public(ds.Dimensions)
			ds.Metrics = public(ds.Metrics)
			available = append(available, ds)
		}
		writeJSON(w, 200, map[string]any{"dateName": m.DateName, "hasSeries": strings.Contains(m.Group, "{series}"), "hasDate": m.SupportsDates(), "modelWarning": modelWarning, "datasets": available, "state": state, "name": m.Name, "filter": m.Filter, "dimensions": public(m.Dimensions), "metrics": public(m.Metrics)})
		return
	}
	if r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	if edit && (action == "save" || action == "publish" || action == "restore") {
		var in struct {
			Revision int
			Page     biPage
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Revision != state.Revision {
			writeJSON(w, 409, map[string]string{"error": "页面已更新，请重新载入"})
			return
		}
		if action != "restore" {
			model, _, e := resolve(in.Page)
			if e != nil {
				platformError(w, e)
				return
			}
			if err = validateBI(model, in.Page); err != nil {
				platformError(w, err)
				return
			}
			if action == "publish" && len(in.Page.Widgets) == 0 {
				platformError(w, errors.New("空白页不能发布"))
				return
			}
		}
		draft, _ := json.Marshal(in.Page)
		pub := "null"
		if state.Published != nil {
			p, _ := json.Marshal(state.Published)
			pub = string(p)
		}
		var res sql.Result
		switch {
		case action == "restore":
			res, err = app.Management.DB.ExecContext(ctx, "UPDATE bi_page SET published=previous,draft=previous,previous=published,revision=revision+1,version=version+1 WHERE source=? AND revision=? AND previous!='null'", id, in.Revision)
		case state.Revision == 0:
			version := 0
			if action == "publish" {
				pub = string(draft)
				version = 1
			}
			res, err = app.Management.DB.ExecContext(ctx, "INSERT INTO bi_page(source,revision,version,draft,published,previous) VALUES(?,1,?,?,?,'null') ON CONFLICT(source) DO NOTHING", id, version, string(draft), pub)
		case action == "publish":
			res, err = app.Management.DB.ExecContext(ctx, "UPDATE bi_page SET revision=revision+1,version=version+1,previous=published,published=?,draft=? WHERE source=? AND revision=?", string(draft), string(draft), id, in.Revision)
		default:
			res, err = app.Management.DB.ExecContext(ctx, "UPDATE bi_page SET revision=revision+1,draft=? WHERE source=? AND revision=?", string(draft), id, in.Revision)
		}
		if err != nil {
			platformError(w, err)
			return
		}
		n, err := res.RowsAffected()
		if err != nil || n != 1 {
			writeJSON(w, 409, map[string]string{"error": "无可恢复版本或版本已变更，请重新载入"})
			return
		}
		writeJSON(w, 200, map[string]bool{"saved": true})
		return
	}
	if action != "run" && action != "preview" {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Start       string
		End         string
		Selections  []biSelection
		FilterValue *string
		GroupValue  *string
		NullGroup   bool
		Draft       *biPage
		Version     int
		Widget      int
		Operation   string
		Option      int64
		Group       int64
		After       int64
		Order       int64
		Search      string
	}
	if !decode(w, r, &in) {
		return
	}
	p := state.Published
	if action == "preview" {
		p = in.Draft
		if p == nil {
			platformError(w, errors.New("缺少待预览的草稿"))
			return
		}
	} else if p == nil || in.Version != state.Version {
		writeJSON(w, 409, map[string]string{"error": "发布版本已变化，请刷新页面"})
		return
	}
	if in.Widget < 0 || in.Widget >= len(p.Widgets) || len(in.Search) > 160 || in.Option < 0 || in.Group < 0 || in.After < 0 || in.Order < 0 {
		platformError(w, errors.New("无效的页面参数"))
		return
	}
	m, ds, err := resolve(*p)
	if err != nil {
		platformError(w, err)
		return
	}
	if err = validateBI(m, *p); err != nil {
		platformError(w, err)
		return
	}
	// Resolve pivot totals from the underlying metric, including averages and distinct counts.
	page := *p
	page.Widgets = append([]biWidget(nil), p.Widgets...)
	widget := page.Widgets[in.Widget]
	if widget.Kind == "pivot" {
		switch in.Operation {
		case "rowTotal", "columnTotal", "grandTotal":
			switch in.Operation {
			case "columnTotal":
				widget.Binding = widget.Series
			case "grandTotal":
				widget.Kind = "kpi"
				widget.Binding = widget.Metric
			}
			widget.Series = ""
			in.Operation = "value"
		}
		page.Widgets[in.Widget] = widget
	}
	dateField := ""
	dateStart, dateEnd := ":arg_start", ":arg_end"
	for _, c := range p.Widgets {
		if c.Kind == "date" {
			dateField = m.DateField
			if ds != nil {
				choice, _ := biFind(ds.Dimensions, c.Binding)
				if choice.NativeDate && (ds.Driver == "oracle" || ds.Driver == "dameng") {
					dateStart, dateEnd = "TO_DATE(:arg_start, 'YYYY-MM-DD')", "TO_DATE(:arg_end, 'YYYY-MM-DD')"
				}
				dateField, err = ds.Field(c.Binding)
				if err != nil {
					platformError(w, err)
					return
				}
			}
		}
	}
	dateCondition := ""
	params := map[string]any{}
	if in.Start != "" || in.End != "" {
		start, e1 := time.Parse("2006-01-02", in.Start)
		end, e2 := time.Parse("2006-01-02", in.End)
		if dateField == "" || e1 != nil || e2 != nil || end.Before(start) || end.Year() >= 9999 {
			platformError(w, errors.New("请选择有效的日期范围"))
			return
		}
		dateCondition = dateField + " >= " + dateStart + " AND " + dateField + " < " + dateEnd
		params["arg_start"], params["arg_end"] = in.Start, end.AddDate(0, 0, 1).Format("2006-01-02")
	}
	dim := m.Dimensions[0]
	hasChart, hasFilter := false, false
	for _, c := range p.Widgets {
		if c.Kind == "chart" {
			dim, _ = biFind(m.Dimensions, c.Binding)
			hasChart = true
		}
		if c.Kind == "filter" {
			hasFilter = true
		}
	}
	if !hasChart {
		in.Group = 0
	}
	if !hasFilter {
		in.Option = 0
	}
	linked, option, err := biLinkedConditions(m, ds, *p, in.Widget, in.Selections, params)
	if err != nil {
		platformError(w, err)
		return
	}
	if in.Selections != nil {
		in.Option = option
		in.Group = 0
		in.FilterValue = nil
		in.GroupValue = nil
		in.NullGroup = false
	}
	var query string
	limit := 200
	if ds != nil {
		var filters map[string]any
		query, filters, err = biTableQuery(*ds, page, in.Widget, in.Operation, in.FilterValue, in.GroupValue, in.NullGroup, dateCondition, linked)
		for k, v := range filters {
			params[k] = v
		}
		if err != nil {
			platformError(w, err)
			return
		}
	} else {
		switch {
		case widget.Kind == "filter" && widget.Binding == "option" && in.Operation == "options":
			query = m.Options
			params["arg_search"] = in.Search
			limit = 40
		case (widget.Kind == "filter" && widget.Binding != "option" && in.Operation == "options") || (widget.Kind == "kpi" || biGrouped(widget.Kind)) && in.Operation == "value":
			metricID := widget.Metric
			if widget.Kind == "kpi" {
				metricID = widget.Binding
			}
			metric, _ := biFind(m.Metrics, metricID)
			if widget.Kind == "filter" {
				metric.Expr = "COUNT(*)"
			}
			groupBy := ""
			key, label := "0", "'合计'"
			if biGrouped(widget.Kind) || widget.Kind == "filter" {
				dim, _ = biFind(m.Dimensions, widget.Binding)
				key, label = dim.Expr, dim.Label
				groupBy = " GROUP BY " + key + ", " + label
				if widget.Series != "" {
					series, _ := biFind(m.Dimensions, widget.Series)
					groupBy += ", " + series.Expr + ", " + series.Label
				}
				if widget.Kind == "ranking" {
					groupBy += " HAVING " + metric.Expr + " IS NOT NULL"
				}
				if widget.Series != "" {
					groupBy += " ORDER BY group_id, series"
				} else if widget.Kind == "line" || widget.Kind == "filter" {
					groupBy += " ORDER BY group_id"
				} else {
					groupBy += " ORDER BY value DESC, group_id"
				}
				in.Group = 0
			}
			projection := ""
			if widget.Series != "" {
				series, _ := biFind(m.Dimensions, widget.Series)
				if !strings.Contains(m.Group, "{series}") {
					platformError(w, errors.New("专用模型尚未配置系列字段"))
					return
				}
				projection = ", " + series.Label + " AS series, " + series.Expr + " AS series_id"
			}
			query = strings.NewReplacer("{series}", projection, "{key}", key, "{label}", label, "{metric}", metric.Expr, "{group_by}", groupBy).Replace(m.Group)
		case widget.Kind == "table" && in.Operation == "rows":
			query = m.Details
			params["arg_after"] = float64(in.After)
			limit = 12
		case widget.Kind == "table" && in.Operation == "lines" && in.Order > 0:
			query = m.Lines
			params["arg_order"] = float64(in.Order)
			limit = 200
		default:
			platformError(w, errors.New("组件不支持该操作"))
			return
		}
		if strings.Contains(query, "{linked_filters}") {
			clause := ""
			if len(linked) > 0 {
				clause = " AND " + strings.Join(linked, " AND ")
			}
			query = strings.ReplaceAll(query, "{linked_filters}", clause)
		} else if len(linked) > 0 {
			// Older templates expose one group parameter. Evaluate all predicates in its dimension slot.
			if strings.Contains(query, "{dimension}") {
				dim.Expr = "CASE WHEN " + strings.Join(linked, " AND ") + " THEN 1 ELSE 0 END"
				in.Group = 1
			} else if widget.Kind == "filter" && widget.Binding == "option" {
				// Legacy option SQL has its own table scope; it can still list its original candidates.
				for _, sel := range in.Selections {
					delete(params, fmt.Sprintf("arg_link_%d", sel.Widget))
				}
			} else {
				platformError(w, errors.New("专用模型查询缺少联动条件占位符"))
				return
			}
		}
		if in.Operation != "options" || widget.Binding != "option" {
			query = strings.ReplaceAll(query, "{dimension}", dim.Expr)
			params["arg_option"] = float64(in.Option)
			params["arg_group"] = float64(in.Group)
		}
	}
	if ds == nil {
		clause := ""
		if dateCondition != "" {
			clause = " AND " + dateCondition
		}
		query = strings.ReplaceAll(query, "{date_range}", clause)
	}
	u, _ := guard.User(ctx)
	bid, err := app.Management.BusinessID(ctx, u.ID, id)
	if err != nil {
		platformError(w, fmt.Errorf("%w：请为当前平台账号绑定本库业务身份", management.ErrDenied))
		return
	}
	svc, release, _, err := app.Catalog.AcquireQuery(ctx, d)
	if err != nil {
		platformError(w, err)
		return
	}
	defer release()
	result, err := svc.QueryWithParameters(ctx, query, bid, limit, params)
	if err != nil {
		platformError(w, err)
		return
	}
	writeJSON(w, 200, result.QueryResult)
}
