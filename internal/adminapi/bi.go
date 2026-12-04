package adminapi

import (
	"database/sql"
	"datascope-server/internal/bi"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"datascope-server/internal/application"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
)

type biWidget struct {
	Kind    string `json:"kind"`
	Binding string `json:"binding"`
	Metric  string `json:"metric,omitempty"`
}
type biPage struct {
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
func validateBI(m bi.Model, p biPage) error {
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
				valid = w.Binding == "option"
			}
		case "table":
			valid = w.Binding == "rows"
		case "kpi":
			_, valid = biFind(m.Metrics, w.Binding)
		case "chart":
			_, dim := biFind(m.Dimensions, w.Binding)
			_, metric := biFind(m.Metrics, w.Metric)
			valid = dim && metric
		}
		if !valid || w.Kind != "kpi" && seen[w.Kind] {
			return errors.New("无效或重复的组件绑定")
		}
		seen[w.Kind] = true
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
				out[i] = bi.Choice{ID: c.ID, Name: c.Name, Unit: c.Unit}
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
		writeJSON(w, 200, map[string]any{"modelWarning": modelWarning, "datasets": available, "state": state, "name": m.Name, "filter": m.Filter, "dimensions": public(m.Dimensions), "metrics": public(m.Metrics)})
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
	widget := p.Widgets[in.Widget]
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
	params := map[string]any{}
	var query string
	limit := 200
	if ds != nil {
		query, params, err = biTableQuery(*ds, *p, in.Widget, in.Operation, in.FilterValue, in.GroupValue, in.NullGroup)
		if err != nil {
			platformError(w, err)
			return
		}
	} else {
		switch {
		case widget.Kind == "filter" && in.Operation == "options":
			query = m.Options
			params["arg_search"] = in.Search
			limit = 40
		case (widget.Kind == "kpi" || widget.Kind == "chart") && in.Operation == "value":
			metricID := widget.Metric
			if widget.Kind == "kpi" {
				metricID = widget.Binding
			}
			metric, _ := biFind(m.Metrics, metricID)
			groupBy := ""
			key, label := "0", "'合计'"
			if widget.Kind == "chart" {
				key, label = dim.Expr, dim.Label
				groupBy = " GROUP BY " + key + ", " + label + " ORDER BY value DESC, group_id"
				in.Group = 0
			}
			query = strings.NewReplacer("{key}", key, "{label}", label, "{metric}", metric.Expr, "{group_by}", groupBy).Replace(m.Group)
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
		if in.Operation != "options" {
			query = strings.ReplaceAll(query, "{dimension}", dim.Expr)
			params["arg_option"] = float64(in.Option)
			params["arg_group"] = float64(in.Group)
		}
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
