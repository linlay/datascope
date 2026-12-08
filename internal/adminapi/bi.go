package adminapi

import (
	"context"
	"database/sql"
	"datascope-server/internal/bi"
	"datascope-server/internal/catalog"
	"datascope-server/internal/service"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"datascope-server/internal/application"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
)

type biWidget struct {
	Query *biSQLCard `json:"query,omitempty"`
	Width string     `json:"width,omitempty"`
	Table string     `json:"table,omitempty"`
	// Field overrides on this card, keyed by the originating filter or date control ID.
	Fields      map[string]string `json:"filterFields,omitempty"`
	Sort        string            `json:"sort,omitempty"`
	TopN        *int              `json:"topN,omitempty"`
	ID          string            `json:"id,omitempty"`
	Targets     *[]string         `json:"targets,omitempty"`
	SeriesGrain string            `json:"seriesGrain,omitempty"`
	Missing     string            `json:"missing,omitempty"`
	Axis        string            `json:"axis,omitempty"`
	Grain       string            `json:"grain,omitempty"`
	Series      string            `json:"series,omitempty"`
	Compare     string            `json:"compare,omitempty"`
	Preset      string            `json:"preset,omitempty"`
	Kind        string            `json:"kind"`
	Binding     string            `json:"binding"`
	Metric      string            `json:"metric,omitempty"`
}
type biPage struct {
	Theme   string     `json:"theme,omitempty"`
	Table   string     `json:"table,omitempty"`
	Title   string     `json:"title"`
	Widgets []biWidget `json:"widgets"`
}

type biSources struct {
	model  bi.Model
	tables map[string]*bi.Dataset
}

func (p biPage) tableFor(w biWidget) string {
	if w.Table != "" {
		return w.Table
	}
	return p.Table
}

func (src biSources) resolve(table string) (bi.Model, *bi.Dataset, error) {
	if table == "" && len(src.model.Dimensions) > 0 {
		return src.model, nil, nil
	}
	if ds := src.tables[table]; ds != nil {
		return bi.Model{Name: ds.Name, Dimensions: ds.Dimensions, Metrics: ds.Metrics}, ds, nil
	}
	return bi.Model{}, nil, errors.New("请选择当前数据库已登记且允许查询的数据表")
}

// Cross-table predicates require an explicit field mapping, even for namesakes.
func (p biPage) linkedField(source, target biWidget) string {
	if !source.appliesTo(target.ID) {
		return ""
	}
	if source.Query != nil {
		return ""
	}
	if target.Query != nil {
		for name, id := range target.Query.Params {
			if source.ID == id {
				return name
			}
		}
		return ""
	}
	if field, ok := target.Fields[source.ID]; ok {
		return field
	}
	if p.tableFor(source) == p.tableFor(target) {
		return source.Binding
	}
	return ""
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

// Older table pages stored a shared grain on the range control. Expand it
// before editing or executing so removing the control cannot change a chart.
func migrateBIDateGrain(p *biPage) {
	if p == nil || p.Table == "" || len(p.Widgets) > 16 {
		return
	}
	for i, c := range p.Widgets {
		if c.Kind != "date" || (c.Grain != "day" && c.Grain != "month" && c.Grain != "year") {
			continue
		}
		for j := range p.Widgets {
			w := &p.Widgets[j]
			if !biGrouped(w.Kind) || p.tableFor(*w) != p.tableFor(c) {
				continue
			}
			if w.Binding == c.Binding && w.Grain == "" {
				w.Grain = c.Grain
			}
			if w.Series == c.Binding && w.SeriesGrain == "" {
				w.SeriesGrain = c.Grain
			}
		}
		p.Widgets[i].Grain = ""
		return
	}
}

func validateBI(src biSources, p biPage, required map[int]bool) error {
	switch p.Theme {
	case "", "default", "ocean", "amber", "night":
	default:
		return errors.New("无效的看板主题")
	}
	if strings.TrimSpace(p.Title) == "" || len([]rune(p.Title)) > 80 {
		return errors.New("页面名称须为 1 至 80 个字符")
	}
	if len(p.Widgets) > 16 {
		return errors.New("画布最多添加 16 个组件")
	}
	byID := map[string]biWidget{}
	for _, w := range p.Widgets {
		switch w.Width {
		case "", "full", "half", "quarter":
		default:
			return errors.New("无效的组件宽度")
		}
		if w.ID != "" {
			if _, exists := byID[w.ID]; exists {
				return errors.New("组件标识重复")
			}
			byID[w.ID] = w
		}
	}
	seen := map[string]bool{}
	for index, w := range p.Widgets {
		table := p.tableFor(w)
		m, _, err := src.resolve(table)
		needed := required == nil || required[index]
		if w.Query == nil && needed && err != nil {
			return err
		}
		if w.Query != nil {
			if w.Kind == "filter" || w.Kind == "date" || (w.Kind != "kpi" && w.Kind != "table" && !biGrouped(w.Kind)) {
				return errors.New("此组件不支持自定义 SQL")
			}
			if w.Kind == "table" && seen["table"] {
				return errors.New("明细表重复")
			}
			if w.Kind == "table" {
				seen["table"] = true
			}
			if required == nil {
				if _, _, err := w.Query.compile(src, p, index, nil, "", ""); err != nil {
					return fmt.Errorf("第 %d 个组件：%w", index+1, err)
				}
			}
			continue
		}
		for id, field := range w.Fields {
			source, exists := byID[id]
			if table == "" || !exists || source.ID == w.ID || (source.Kind != "date" && source.Kind != "filter") || w.Kind == "date" {
				return errors.New("无效的筛选字段映射")
			}
			if field != "" && needed {
				choice, ok := biFind(m.Dimensions, field)
				if !ok || source.Kind == "date" && !choice.DateEligible {
					return fmt.Errorf("第 %d 个组件的筛选目标字段不可用", index+1)
				}
			}
		}
		if w.Targets != nil {
			if w.Kind != "filter" {
				return errors.New("只有普通筛选器可设置作用范围")
			}
			used := map[string]bool{}
			for _, id := range *w.Targets {
				if _, exists := byID[id]; !exists || id == w.ID || used[id] {
					return errors.New("无效或重复的筛选目标组件")
				}
				used[id] = true
			}
			for _, target := range p.Widgets {
				if target.Kind == "date" && used[target.ID] {
					return errors.New("日期范围不能作为筛选目标")
				}
			}
		}
		valid := false
		switch w.Kind {
		case "filter":
			if table != "" {
				_, valid = biFind(m.Dimensions, w.Binding)
			} else {
				_, valid = biFind(m.Dimensions, w.Binding)
				valid = valid || w.Binding == "option"
			}
		case "date":
			if table != "" {
				field, ok := biFind(m.Dimensions, w.Binding)
				valid = ok && (field.DateEligible || field.LegacyDate)
			} else {
				valid = w.Binding == "date" && m.SupportsDates()
			}

			valid = valid && (w.Preset == "" || w.Preset == "month" || w.Preset == "last30" || w.Preset == "monthToDate")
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
			valid = valid && (table != "" || strings.Contains(m.Group, "{series}")) && ok && w.Series != w.Binding && (w.Kind == "chart" || w.Kind == "line" || w.Kind == "pivot")
		}
		for _, slot := range []struct{ field, grain string }{{w.Binding, w.Grain}, {w.Series, w.SeriesGrain}} {
			if slot.grain != "" {
				dim, ok := biFind(m.Dimensions, slot.field)
				valid = valid && biGrouped(w.Kind) && ok && (dim.DateEligible || dim.LegacyDate) && (slot.grain == "day" || slot.grain == "month" || slot.grain == "year")
			}
		}
		if w.Missing != "" {
			valid = valid && w.Kind == "line" && w.Missing == "connect"
		}
		if w.Axis != "" {
			dim, _ := biFind(m.Dimensions, w.Binding)
			valid = valid && w.Kind == "line" && w.Axis == "time" && (dim.DateEligible || dim.LegacyDate || table == "")
		}
		if w.Compare != "" {
			valid = valid && w.Kind == "kpi" && (w.Compare == "year" || w.Compare == "previous")
			hasDate := false
			for _, c := range p.Widgets {
				if c.Kind == "date" && p.linkedField(c, w) != "" {
					hasDate = true
				}
			}
			valid = valid && hasDate
		}
		switch w.Sort {
		case "":
		case "groupAsc", "groupDesc", "metricAsc", "metricDesc":
			if !biGrouped(w.Kind) || w.Axis == "time" && w.sortByMetric() {
				return errors.New("排序方式不适用于此组件或时间轴")
			}
		default:
			return errors.New("无效的图表排序方式")
		}
		if w.TopN != nil && (w.Kind != "ranking" || *w.TopN < 1 || *w.TopN > biGroupLimit) {
			return errors.New("排行榜显示名次须为 1 至 200 的整数")
		}
		unique := w.Kind
		if w.Kind == "filter" {
			unique = "filter:" + table + "\x00" + w.Binding
		}
		singleton := w.Kind == "date" || w.Kind == "table" || w.Kind == "filter"
		if !valid && (required == nil || required[index]) {
			return fmt.Errorf("第 %d 个组件的字段或配置已失效，请检查绑定", index+1)
		}
		if singleton && seen[unique] {
			return fmt.Errorf("第 %d 个组件重复，请检查绑定", index+1)
		}
		seen[unique] = true
	}
	return nil
}

// Keep existing incompatible cards editable and reorderable without allowing
// authors to add copies or introduce new incompatible bindings.
func validatePieChanges(src biSources, page biPage, previous *biPage) error {
	existing := map[string]int{}
	if previous != nil && previous.Table == page.Table {
		for _, w := range previous.Widgets {
			if w.Kind == "pie" {
				w.Sort = ""
				w.ID = "" // Identity is independent of the legacy metric binding.
				w.Fields = nil
				key, _ := json.Marshal(w)
				existing[string(key)]++
			}
		}
	}
	for _, w := range page.Widgets {
		if w.Kind != "pie" || w.Query != nil {
			continue
		}
		m, _, _ := src.resolve(page.tableFor(w))
		metric, _ := biFind(m.Metrics, w.Metric)
		if !metric.PieAllowed() {
			w.Sort = ""
			w.ID = ""
			w.Fields = nil
			key, _ := json.Marshal(w)
			if existing[string(key)] == 0 {
				return fmt.Errorf("饼图仅支持可相加的指标，请更换「%s」", metric.Name)
			}
			existing[string(key)]--
		}
	}
	return nil
}

type biState struct {
	Revision  int     `json:"revision"`
	Version   int     `json:"version"`
	Draft     *biPage `json:"draft,omitempty"`
	Published *biPage `json:"published,omitempty"`
}

func biRead(app *application.Service, r *http.Request, id, board string) (biState, error) {
	var s biState
	var draft, pub string
	e := app.Management.DB.QueryRowContext(r.Context(), "SELECT revision,version,draft,published FROM bi_page WHERE source=? AND board=?", id, board).Scan(&s.Revision, &s.Version, &draft, &pub)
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
	migrateBIDateGrain(s.Draft)
	migrateBIDateGrain(s.Published)
	return s, e
}

var boardID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func biHandler(app *application.Service, w http.ResponseWriter, r *http.Request, id, action string) {
	ctx := r.Context()
	board := "default"
	if prefix, op, ok := strings.Cut(action, "/"); ok {
		if !boardID.MatchString(prefix) {
			http.NotFound(w, r)
			return
		}
		board, action = prefix, op
	}
	edit := action == "validate" || action == "snapshot" || action == "editor" || action == "save" || action == "publish" || action == "restore" || action == "withdraw"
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
	m.Driver = d.Driver
	datasets := bi.Datasets(d)
	src := biSources{model: m, tables: map[string]*bi.Dataset{}}
	for i := range datasets {
		src.tables[datasets[i].ID] = &datasets[i]
	}
	if action == "preview" {
		if err := guard.Require(ctx, app.Management, id, "view.write"); err != nil {
			platformError(w, err)
			return
		}
	}
	if action == "directory" && r.Method == "GET" {
		entries, e := biBoards(app, r, id, false)
		if e != nil {
			platformError(w, e)
			return
		}
		writeJSON(w, 200, entries)
		return
	}
	if action == "snapshot" && r.Method == "GET" {
		version, err := strconv.Atoi(r.URL.Query().Get("version"))
		if err != nil || version < 1 {
			http.Error(w, "无效版本", 400)
			return
		}
		var page string
		err = app.Management.DB.QueryRowContext(ctx, "SELECT page FROM bi_history WHERE source=? AND board=? AND version=?", id, board, version).Scan(&page)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			platformError(w, err)
			return
		}
		writeJSON(w, 200, json.RawMessage(page))
		return
	}
	state, err := biRead(app, r, id, board)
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
				out[i] = bi.Choice{ID: c.ID, Name: c.Name, Unit: c.Unit, DataType: c.DataType, Role: c.Role, DefaultAggregation: c.DefaultAggregation, Format: c.Format, LegacyOnly: c.LegacyOnly, Aggregation: c.Aggregation, DateEligible: c.DateEligible}
			}
			return out
		}
		available := []bi.Dataset{}
		used := map[string]bool{}
		if p := state.Published; p != nil {
			used[p.Table] = true
			for index, card := range p.Widgets {
				if !edit && card.Query != nil {
					p.Widgets[index].Query.Text = ""
					p.Widgets[index].Query.Origin = nil
				}
				used[p.tableFor(card)] = true
			}
		}
		for _, ds := range datasets {
			if !edit && !used[ds.ID] {
				continue
			}
			ds.Dimensions = public(ds.Dimensions)
			ds.Metrics = public(ds.Metrics)
			available = append(available, ds)
		}
		boards, e := biBoards(app, r, id, edit)
		if e != nil {
			platformError(w, e)
			return
		}
		versions := []int{}
		if edit {
			rows, e := app.Management.DB.QueryContext(ctx, "SELECT version FROM bi_history WHERE source=? AND board=? ORDER BY version DESC", id, board)
			if e != nil {
				platformError(w, e)
				return
			}
			defer rows.Close()
			for rows.Next() {
				var v int
				if e = rows.Scan(&v); e != nil {
					platformError(w, e)
					return
				}
				versions = append(versions, v)
			}
			if e = rows.Err(); e != nil {
				platformError(w, e)
				return
			}
		}
		var consumers []string
		if edit {
			rows, e := app.Management.DB.QueryContext(ctx, `SELECT DISTINCT json_extract(b.published,'$.title') || ' (' || b.board || ')' FROM bi_page b,json_each(b.published,'$.widgets') card WHERE b.source=? AND json_extract(card.value,'$.query.origin.board')=? ORDER BY 1`, id, board)
			if e != nil {
				platformError(w, e)
				return
			}
			defer rows.Close()
			for rows.Next() {
				var title string
				if e = rows.Scan(&title); e != nil {
					platformError(w, e)
					return
				}
				consumers = append(consumers, title)
			}
			if e = rows.Err(); e != nil {
				platformError(w, e)
				return
			}
		}
		previewIssue := ""
		if edit {
			u, _ := guard.User(ctx)
			if err := guard.Require(ctx, app.Management, id, "query"); err != nil {
				previewIssue = "真实数据预览需要本库查询权限"
			} else if _, err := app.Management.BusinessID(ctx, u.ID, id); err != nil {
				previewIssue = "真实数据预览需要为当前账号绑定本库业务身份"
			}
		}
		writeJSON(w, 200, map[string]any{
			"previewIssue": previewIssue, "consumers": consumers, "boards": boards, "versions": versions, "dateName": m.DateName, "hasDate": m.SupportsDates(), "hasSeries": strings.Contains(m.Group, "{series}"),
			"hasOptions": strings.TrimSpace(m.Options) != "", "hasDetails": strings.TrimSpace(m.Details) != "", "hasLines": strings.TrimSpace(m.Lines) != "",
			"modelWarning": modelWarning, "datasets": available, "state": state, "name": m.Name, "filter": m.Filter,
			"dimensions": public(m.Dimensions), "metrics": public(m.Metrics),
		})
		return
	}
	if r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	if edit && (action == "validate" || action == "save" || action == "publish" || action == "restore" || action == "withdraw") {
		var in struct {
			Revision       int
			RestoreVersion int
			Page           biPage
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Revision != state.Revision {
			writeJSON(w, 409, map[string]string{"error": "页面已更新，请重新载入"})
			return
		}
		if action != "restore" && action != "withdraw" {
			migrateBIDateGrain(&in.Page)
			_, _, e := src.resolve(in.Page.Table)
			if e != nil && (in.Page.Table != "" || len(in.Page.Widgets) == 0) {
				platformError(w, e)
				return
			}
			if err = validateBI(src, in.Page, nil); err != nil {
				platformError(w, err)
				return
			}
			for _, card := range in.Page.Widgets {
				if card.Query == nil || card.Query.Origin == nil {
					continue
				}
				ref := card.Query.Origin
				var raw string
				err = app.Management.DB.QueryRowContext(ctx, `SELECT page FROM bi_history WHERE source=? AND board=? AND version=?`, id, ref.Board, ref.Version).Scan(&raw)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					platformError(w, err)
					return
				}
				var source biPage
				if err != nil || json.Unmarshal([]byte(raw), &source) != nil || ref.Widget < 0 || ref.Widget >= len(source.Widgets) || source.Widgets[ref.Widget].Kind != card.Kind || source.Widgets[ref.Widget].Query == nil || source.Widgets[ref.Widget].Query.Text != card.Query.Text {
					platformError(w, errors.New("复用的 SQL 与指定发布版本不一致，请重新选择查询"))
					return
				}
			}
			previous := state.Draft
			if previous == nil {
				previous = state.Published
			}
			if err = validatePieChanges(src, in.Page, previous); err != nil {
				platformError(w, err)
				return
			}
			if action == "publish" && len(in.Page.Widgets) == 0 {
				platformError(w, errors.New("空白页不能发布"))
				return
			}
		}
		if action == "validate" {
			writeJSON(w, 200, in.Page)
			return
		}
		draft, _ := json.Marshal(in.Page)
		pub := "null"
		if state.Published != nil {
			p, _ := json.Marshal(state.Published)
			pub = string(p)
		}
		var res sql.Result
		switch {
		case action == "withdraw":
			res, err = app.Management.DB.ExecContext(ctx, "UPDATE bi_page SET previous=published,published='null',revision=revision+1,version=version+1 WHERE source=? AND board=? AND revision=? AND published!='null'", id, board, in.Revision)
		case action == "restore" && in.RestoreVersion > 0:
			var snapshot string
			err = app.Management.DB.QueryRowContext(ctx, "SELECT page FROM bi_history WHERE source=? AND board=? AND version=?", id, board, in.RestoreVersion).Scan(&snapshot)
			if err == nil {
				res, err = app.Management.DB.ExecContext(ctx, "UPDATE bi_page SET previous=published,published=?,draft=?,revision=revision+1,version=version+1 WHERE source=? AND board=? AND revision=?", snapshot, snapshot, id, board, in.Revision)
			}
		case action == "restore":
			res, err = app.Management.DB.ExecContext(ctx, "UPDATE bi_page SET published=previous,draft=previous,previous=published,revision=revision+1,version=version+1 WHERE source=? AND board=? AND revision=? AND previous!='null'", id, board, in.Revision)
		case state.Revision == 0:
			version := 0
			if action == "publish" {
				pub = string(draft)
				version = 1
			}
			res, err = app.Management.DB.ExecContext(ctx, "INSERT INTO bi_page(source,board,revision,version,draft,published,previous) VALUES(?,?,1,?,?,?,'null') ON CONFLICT(source,board) DO NOTHING", id, board, version, string(draft), pub)
		case action == "publish":
			res, err = app.Management.DB.ExecContext(ctx, "UPDATE bi_page SET revision=revision+1,version=version+1,previous=published,published=?,draft=? WHERE source=? AND board=? AND revision=?", string(draft), string(draft), id, board, in.Revision)
		default:
			res, err = app.Management.DB.ExecContext(ctx, "UPDATE bi_page SET revision=revision+1,draft=? WHERE source=? AND board=? AND revision=?", string(draft), id, board, in.Revision)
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
		version := state.Version
		if action == "publish" || action == "restore" || action == "withdraw" {
			version++
		}
		writeJSON(w, 200, map[string]any{"saved": true, "revision": in.Revision + 1, "version": version})
		return
	}
	if action != "run" && action != "preview" {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Start       string
		End         string
		DetailPage  biDetailPage `json:"detailPage"`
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
		migrateBIDateGrain(p)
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
	m, ds, err := src.resolve(p.tableFor(p.Widgets[in.Widget]))
	if err != nil && p.Widgets[in.Widget].Query == nil {
		platformError(w, err)
		return
	}
	// Schema changes affect the requested card and the predicates that actually
	// constrain it. Save and publish still validate every binding on the page.
	required := map[int]bool{in.Widget: true}
	for _, s := range in.Selections {
		if s.Widget >= 0 && s.Widget < len(p.Widgets) && p.linkedField(p.Widgets[s.Widget], p.Widgets[in.Widget]) != "" {
			required[s.Widget] = true
		}
	}
	for index, w := range p.Widgets {
		if p.linkedField(w, p.Widgets[in.Widget]) == "" {
			continue
		}
		legacySelection := in.Selections == nil && (w.Kind == "chart" && (in.Group != 0 || in.GroupValue != nil || in.NullGroup) ||
			w.Kind == "filter" && (in.Option != 0 || in.FilterValue != nil))
		if w.Kind == "date" || legacySelection {
			required[index] = true
		}
	}
	if err = validateBI(src, *p, required); err != nil {
		platformError(w, err)
		return
	}
	if card := p.Widgets[in.Widget]; card.Query != nil {
		if in.Operation != "sql" {
			platformError(w, errors.New("SQL 组件操作无效"))
			return
		}
		query, params, e := card.Query.compile(src, *p, in.Widget, in.Selections, in.Start, in.End)
		if e != nil {
			platformError(w, e)
			return
		}
		result, e := biExecute(ctx, app, d, id, query, biGroupLimit, params)
		if e == nil {
			e = card.Query.checkResult(card.Kind, result.QueryResult)
		}
		if e != nil {
			platformError(w, e)
			return
		}
		writeJSON(w, 200, result.QueryResult)
		return
	}
	// Resolve pivot totals from the underlying metric, including averages and distinct counts.
	page := *p
	page.Widgets = append([]biWidget(nil), p.Widgets...)
	widget := page.Widgets[in.Widget]
	if in.DetailPage != (biDetailPage{}) && (ds == nil || widget.Kind != "table" || in.Operation != "rows") {
		platformError(w, errors.New("明细翻页参数仅适用于通用表明细"))
		return
	}
	if widget.Kind == "pie" {
		metric, _ := biFind(m.Metrics, widget.Metric)
		if !metric.PieAllowed() {
			platformError(w, fmt.Errorf("饼图仅支持可相加的指标，请更换「%s」", metric.Name))
			return
		}
	}
	if widget.Kind == "pivot" {
		switch in.Operation {
		case "rowTotal", "columnTotal", "grandTotal":
			widget.Sort = "" // Totals are matched to displayed cells by key.
			switch in.Operation {
			case "columnTotal":
				widget.Binding = widget.Series
				widget.Grain = widget.SeriesGrain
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
			binding := p.linkedField(c, widget)
			if binding == "" {
				in.Start = ""
				in.End = ""
				continue
			}
			dateField = m.DateField
			nativeDate := m.NativeDate
			if ds != nil {
				choice, _ := biFind(ds.Dimensions, binding)
				nativeDate = choice.NativeDate
				dateField, err = ds.Field(binding)
				if err != nil {
					platformError(w, err)
					return
				}
			}
			if nativeDate && (d.Driver == "oracle" || d.Driver == "dameng") {
				dateStart, dateEnd = "TO_DATE(:arg_start, 'YYYY-MM-DD')", "TO_DATE(:arg_end, 'YYYY-MM-DD')"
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
		if c.Kind == "chart" && p.linkedField(c, widget) != "" {
			if _, ok := biFind(m.Dimensions, c.Binding); ok {
				dim = biModelDimension(m, c.Binding, c.Grain)
				hasChart = true
			}
		}
		if c.Kind == "filter" && (ds != nil || c.Binding == "option") && c.appliesTo(widget.ID) {
			hasFilter = true
		}
	}
	if !hasChart {
		in.Group = 0
	}
	if !hasFilter {
		in.Option = 0
	}
	linked, options, err := biLinkedConditions(m, ds, *p, in.Widget, in.Selections, params)
	if err != nil {
		platformError(w, err)
		return
	}
	if in.Selections != nil {
		in.Option = 0
		if len(options) > 0 {
			in.Option = int64(options[0])
		}
		in.Group = 0
		in.FilterValue = nil
		in.GroupValue = nil
		in.NullGroup = false
	}
	var query string
	limit := biGroupLimit
	if widget.Kind == "ranking" {
		limit = widget.rankingLimit()
	}
	if ds != nil {
		var filters map[string]any
		query, filters, err = biTableQuery(*ds, page, in.Widget, in.Operation, in.Search, in.FilterValue, in.GroupValue, in.NullGroup, dateCondition, linked, in.DetailPage)
		for k, v := range filters {
			params[k] = v
		}
		if err != nil {
			platformError(w, err)
			return
		}
	} else {
		var buildGroups func(bool, string) string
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
			key, label := "0", "'合计'"
			grouped := biGrouped(widget.Kind) || widget.Kind == "filter"
			if grouped {
				dim = biModelDimension(m, widget.Binding, widget.Grain)
				key, label = dim.Expr, dim.Label
				in.Group = 0
			}
			if widget.Series != "" && !strings.Contains(m.Group, "{series}") {
				platformError(w, errors.New("专用模型尚未配置系列字段"))
				return
			}
			query = m.Group
			buildGroups = func(withSeries bool, order string) string {
				groupBy, projection := "", ""
				if grouped {
					groupBy = " GROUP BY " + key + ", " + label
					if withSeries {
						series := biModelDimension(m, widget.Series, widget.SeriesGrain)
						groupBy += ", " + series.Expr + ", " + series.Label
						projection = ", " + series.Label + " AS series, " + series.Expr + " AS series_id"
					}
					if widget.Kind == "ranking" {
						groupBy += " HAVING " + metric.Expr + " IS NOT NULL"
					}
					groupBy += order
				}
				return strings.NewReplacer("{series}", projection, "{key}", key, "{label}", label, "{metric}", metric.Expr, "{group_by}", groupBy).Replace(query)
			}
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
		if strings.TrimSpace(query) == "" {
			platformError(w, errors.New("专用模型未配置此操作所需的查询"))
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
				for key := range params {
					if strings.HasPrefix(key, "arg_link_") {
						delete(params, key)
					}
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
		clause := ""
		if dateCondition != "" {
			clause = " AND " + dateCondition
		}
		query = strings.ReplaceAll(query, "{date_range}", clause)
		listPlaceholder := strings.Contains(query, "{option_values}")
		if listPlaceholder {
			names := []string{":arg_option"}
			for i, value := range options {
				if i == 0 {
					continue
				}
				name := fmt.Sprintf("arg_option_%d", i)
				names = append(names, ":"+name)
				params[name] = value
			}
			query = strings.ReplaceAll(query, "{option_values}", strings.Join(names, ", "))
		}
		expandOptions := func(sql string) string {
			if !listPlaceholder && len(options) > 1 && err == nil {
				sql, err = biModelOptions(sql, options, params)
			}
			return sql
		}
		if buildGroups != nil {
			modelLimit := ""
			query = biSortedGroups(widget, "group_id", "series_id", func(series bool, order string) string {
				groupedSQL := expandOptions(buildGroups(series, order))
				if widget.Sort != "" {
					groupedSQL, modelLimit = biModelGroupLimit(groupedSQL)
				}
				return groupedSQL
			})
			query += modelLimit
		} else {
			query = expandOptions(query)
		}
		if err != nil {
			platformError(w, err)
			return
		}
	}
	result, err := biExecute(ctx, app, d, id, query, limit, params)
	if err != nil {
		platformError(w, err)
		return
	}
	if widget.Kind == "ranking" && result.RowCount == limit {
		// The requested ranking is complete even when more groups exist.
		result.Truncated = false
	}
	if ds != nil {
		// JavaScript cannot round-trip 64-bit integer keys through a JSON number.
		// Keep table cells and selection keys exact across display and linked requests.
		for _, row := range result.Rows {
			for column, value := range row {
				if in.Operation != "rows" && column != "label" && column != "series" {
					continue
				}
				if n, ok := value.(int64); ok && (n > 1<<53-1 || n < -(1<<53-1)) {
					row[column] = strconv.FormatInt(n, 10)
				}
			}
		}
	}
	writeJSON(w, 200, result.QueryResult)
}

func biExecute(ctx context.Context, app *application.Service, d *catalog.Database, id, query string, limit int, params map[string]any) (*service.Result, error) {
	u, _ := guard.User(ctx)
	bid, err := app.Management.BusinessID(ctx, u.ID, id)
	if err != nil {
		return nil, fmt.Errorf("%w：请为当前平台账号绑定本库业务身份", management.ErrDenied)
	}
	svc, release, _, err := app.Catalog.AcquireQuery(ctx, d)
	if err != nil {
		return nil, err
	}
	defer release()
	return svc.QueryWithParameters(ctx, query, bid, limit, params)
}

type biBoardEntry struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Version int    `json:"version"`
}

func biBoards(app *application.Service, r *http.Request, id string, edit bool) ([]biBoardEntry, error) {
	query := "SELECT board,json_extract(published,'$.title'),version FROM bi_page WHERE source=? AND published!='null' ORDER BY 2,board"
	if edit {
		query = "SELECT board,json_extract(draft,'$.title'),CASE WHEN published='null' THEN 0 ELSE version END FROM bi_page WHERE source=? ORDER BY 2,board"
	}
	rows, err := app.Management.DB.QueryContext(r.Context(), query, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []biBoardEntry{}
	for rows.Next() {
		var row biBoardEntry
		if err = rows.Scan(&row.ID, &row.Title, &row.Version); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
