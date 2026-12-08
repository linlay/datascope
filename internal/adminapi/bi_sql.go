package adminapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"datascope-server/internal/queryparams"
	"datascope-server/internal/rewrite"
	"datascope-server/internal/store"
	sql "github.com/rqlite/sql"
)

// Replacements are complete AST fragments, so only traverse original nodes.
type biSQLVisitor func(sql.Node) (sql.Node, error)

func (v biSQLVisitor) Visit(n sql.Node) (sql.Visitor, sql.Node, error) {
	out, err := v(n)
	if err != nil || out != n {
		return nil, out, err
	}
	return v, n, nil
}
func (v biSQLVisitor) VisitEnd(n sql.Node) (sql.Node, error) { return n, nil }

type biQueryOrigin struct {
	Board   string `json:"board"`
	Version int    `json:"version"`
	Widget  int    `json:"widget"`
}
type biSQLCard struct {
	Title       string            `json:"title,omitempty"`
	Unit        string            `json:"unit,omitempty"`
	Format      string            `json:"format,omitempty"`
	Description string            `json:"description,omitempty"`
	Origin      *biQueryOrigin    `json:"origin,omitempty"`
	Text        string            `json:"text,omitempty"`
	Value       string            `json:"value,omitempty"`
	Label       string            `json:"label,omitempty"`
	Series      string            `json:"series,omitempty"`
	Params      map[string]string `json:"params,omitempty"`
}

func (c biSQLCard) columns(kind string) []string {
	if kind == "table" {
		return nil
	}
	cols := []string{c.Value}
	if kind != "kpi" {
		cols = append(cols, c.Label)
	}
	if kind == "pivot" || c.Series != "" {
		cols = append(cols, c.Series)
	}
	return cols
}

func (c biSQLCard) checkResult(kind string, r *store.QueryResult) error {
	if kind == "kpi" && (len(r.Rows) > 1 || r.Truncated) {
		return errors.New("指标卡 SQL 应返回至多一行")
	}
	keys := map[string]string{}
	for _, name := range r.Columns {
		keys[strings.ToLower(name)] = name
	}
	for _, name := range c.columns(kind) {
		if _, ok := keys[strings.ToLower(name)]; !ok {
			return fmt.Errorf("结果中缺少列 %q，请使用显式别名", name)
		}
	}
	seen := map[string]bool{}
	for _, row := range r.Rows {
		for _, name := range r.Columns {
			v := row[name]
			if kind != "table" && strings.EqualFold(c.Value, name) && v != nil {
				if n, e := strconv.ParseFloat(fmt.Sprint(v), 64); e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
					return fmt.Errorf("指标列 %s 需要数值", name)
				}
			}
			if n, ok := v.(int64); ok && (n > 1<<53-1 || n < -(1<<53-1)) {
				row[name] = strconv.FormatInt(n, 10)
			}
		}
		if kind == "pivot" || kind == "chart" || kind == "line" && c.Series != "" {
			group := row[keys[strings.ToLower(c.Label)]]
			series := row[keys[strings.ToLower(c.Series)]]
			key, err := json.Marshal([2]any{group, series})
			if err != nil {
				return err
			}
			if seen[string(key)] {
				return errors.New("每个分组与系列组合应返回一行，请检查 GROUP BY 或系列结果列")
			}
			seen[string(key)] = true
		}
	}
	return nil
}

type biInput struct {
	kind   string
	values []any
}

func sqlInputs(c biSQLCard, p biPage, index int, selections []biSelection) (map[string]biInput, error) {
	inputs := map[string]biInput{}
	byIndex := map[int][]any{}
	for _, s := range selections {
		if s.Widget < 0 || s.Widget >= len(p.Widgets) {
			return nil, errors.New("无效的筛选来源")
		}
		if _, seen := byIndex[s.Widget]; seen {
			return nil, errors.New("重复的筛选来源")
		}
		values := s.Values
		if values == nil {
			values = []any{s.Value}
		} else if s.Value != nil {
			return nil, errors.New("不能同时指定单选和多选")
		}
		if len(values) > 100 {
			return nil, errors.New("筛选值超过上限")
		}
		for _, v := range values {
			if err := queryparams.Validate(map[string]any{"arg_value": v}); err != nil {
				return nil, err
			}
		}
		byIndex[s.Widget] = values
	}
	for name, id := range c.Params {
		if err := queryparams.Validate(map[string]any{name: nil}); err != nil {
			return nil, err
		}
		if strings.HasPrefix(name, "arg_bi_") {
			return nil, errors.New("arg_bi_ 是系统保留前缀")
		}
		i := slices.IndexFunc(p.Widgets, func(w biWidget) bool { return w.ID == id })
		if id == "" || i < 0 || (p.Widgets[i].Kind != "date" && p.Widgets[i].Kind != "filter") {
			return nil, fmt.Errorf("%s 引用的筛选器已失效", name)
		}
		source := p.Widgets[i]
		input := biInput{kind: source.Kind}
		if source.appliesTo(p.Widgets[index].ID) {
			input.values = byIndex[i]
		}
		inputs[name] = input
	}
	return inputs, nil
}

// A filter call is an expression node. Only server-generated bind names enter
// its replacement. The field has already been checked against the BI schema.
func filterExpr(field string, input biInput, start, end, driver string, params map[string]any) (sql.Expr, error) {
	bind := func(v any) string {
		name := fmt.Sprintf("arg_bi_%d", len(params))
		params[name] = v
		return ":" + name
	}
	if input.kind == "date" {
		if start == "" && end == "" {
			return sql.ParseExprString("(1 = 1)")
		}
		a, e := time.Parse("2006-01-02", start)
		b, f := time.Parse("2006-01-02", end)
		if e != nil || f != nil || b.Before(a) || b.Year() >= 9999 {
			return nil, errors.New("无效的日期范围")
		}
		lo, hi := bind(start), bind(b.AddDate(0, 0, 1).Format("2006-01-02"))
		if driver == "oracle" || driver == "dameng" {
			lo = "TO_DATE(" + lo + ", 'YYYY-MM-DD')"
			hi = "TO_DATE(" + hi + ", 'YYYY-MM-DD')"
		}
		return sql.ParseExprString("(" + field + " >= " + lo + " AND " + field + " < " + hi + ")")
	}
	if len(input.values) == 0 {
		return sql.ParseExprString("(1 = 1)")
	}
	var names, parts []string
	hasNull := false
	for _, v := range input.values {
		if v == nil {
			hasNull = true
		} else {
			names = append(names, bind(v))
		}
	}
	if len(names) > 0 {
		parts = append(parts, field+" IN ("+strings.Join(names, ", ")+")")
	}
	if hasNull {
		parts = append(parts, field+" IS NULL")
	}
	return sql.ParseExprString("(" + strings.Join(parts, " OR ") + ")")
}

func (c biSQLCard) compile(src biSources, p biPage, index int, selections []biSelection, start, end string) (string, map[string]any, error) {
	if len([]rune(c.Title)) > 80 || len([]rune(c.Unit)) > 24 || len([]rune(c.Description)) > 512 {
		return "", nil, errors.New("SQL 卡片标题、单位或口径说明过长")
	}
	switch c.Format {
	case "", "integer", "decimal2", "percent", "cny":
	default:
		return "", nil, errors.New("未知的指标显示格式")
	}
	if len(c.Text) > 32768 {
		return "", nil, errors.New("组件 SQL 最多 32 KiB")
	}
	parser := sql.NewParser(strings.NewReader(c.Text))
	stmt, err := parser.ParseStatement()
	if err != nil {
		return "", nil, fmt.Errorf("SQL 解析失败：%w", err)
	}
	sel, ok := stmt.(*sql.SelectStatement)
	if !ok || sel.Source == nil || sel.WithClause != nil || sel.Compound != nil || len(sel.Windows) > 0 {
		return "", nil, errors.New("请填写从开放表读取的单条 SELECT，可使用 JOIN")
	}
	if next, e := parser.ParseStatement(); next != nil || !errors.Is(e, io.EOF) {
		return "", nil, errors.New("组件只允许单条 SELECT")
	}
	columns := map[string][]string{}
	for id, ds := range src.tables {
		for _, dim := range ds.Dimensions {
			columns[strings.ToLower(id)] = append(columns[strings.ToLower(id)], dim.ID)
		}
	}
	projected, err := rewrite.ProjectedColumns(sel, columns)
	if err != nil {
		return "", nil, err
	}
	has := map[string]bool{}
	for _, col := range projected {
		key := strings.ToLower(col)
		if has[key] {
			return "", nil, fmt.Errorf("结果列 %s 重名，请指定别名", col)
		}
		has[key] = true
	}
	for _, col := range c.columns(p.Widgets[index].Kind) {
		if !has[strings.ToLower(col)] {
			return "", nil, fmt.Errorf("请将组件映射到有效的 SQL 结果列：%q", col)
		}
	}
	inputs, err := sqlInputs(c, p, index, selections)
	if err != nil {
		return "", nil, err
	}
	used := map[string]bool{}
	params := map[string]any{}
	_, err = sql.Walk(biSQLVisitor(func(node sql.Node) (sql.Node, error) {
		switch x := node.(type) {
		case *sql.SelectStatement:
			if x != sel {
				return nil, errors.New("组件 SQL 暂不支持嵌套 SELECT")
			}
		case *sql.Call:
			fn := strings.ToLower(x.Name.Name)
			if fn == "bi_filter" {
				if len(x.Args) != 2 || x.Over != nil || x.Filter != nil {
					return nil, errors.New("用法 BI_FILTER(:arg_name, 表字段)")
				}
				b, ok := x.Args[0].(*sql.BindExpr)
				if !ok {
					return nil, errors.New("BI_FILTER 需要已映射的命名参数")
				}
				name := strings.TrimPrefix(b.Name, ":")
				input, ok := inputs[name]
				if !ok || b.Name != ":"+name {
					return nil, fmt.Errorf("请绑定筛选参数 %s", b.Name)
				}
				switch x.Args[1].(type) {
				case *sql.Ident, *sql.QualifiedRef:
				default:
					return nil, errors.New("BI_FILTER 第二个参数必须是字段")
				}
				used[name] = true
				return filterExpr(x.Args[1].String(), input, start, end, src.model.Driver, params)
			}
			switch fn {
			case "count", "sum", "avg", "min", "max", "round", "abs", "coalesce", "nullif", "lower", "upper", "length", "substr", "substring", "trim", "concat", "date", "strftime", "date_trunc", "to_char", "to_date":
			default:
				return nil, fmt.Errorf("组件 SQL 不支持函数 %s", fn)
			}
			if x.Schema != nil || x.Over != nil {
				return nil, errors.New("不支持限定函数名或窗口函数")
			}
		case *sql.BindExpr:
			name := strings.TrimPrefix(x.Name, ":")
			input, ok := inputs[name]
			if !ok || x.Name != ":"+name {
				return nil, fmt.Errorf("请绑定筛选参数 %s", x.Name)
			}
			if input.kind == "date" || len(input.values) > 1 {
				return nil, fmt.Errorf("%s 的日期或多选值请使用 BI_FILTER", name)
			}
			used[name] = true
			params[name] = nil
			if len(input.values) == 1 {
				params[name] = input.values[0]
			}
		case *sql.BinaryExpr:
			if x.Op == sql.IN || x.Op == sql.NOTIN {
				if _, ok := x.Y.(*sql.ExprList); !ok {
					return nil, errors.New("IN 需要值列表")
				}
			}
		}
		return node, nil
	}), sel)
	if err != nil {
		return "", nil, err
	}
	for name := range inputs {
		if !used[name] {
			return "", nil, fmt.Errorf("SQL 未使用绑定参数 %s", name)
		}
	}
	if err = queryparams.Validate(params); err != nil {
		return "", nil, err
	}
	// Project only BI-visible columns, including for SELECT * and JOIN. The
	// regular query service subsequently applies the reader's policy to each table.
	_, err = sql.Walk(biSQLVisitor(func(n sql.Node) (sql.Node, error) {
		t, ok := n.(*sql.QualifiedTableName)
		if !ok {
			return n, nil
		}
		id := t.Name.Name
		if t.Schema != nil {
			id = t.Schema.Name + "." + id
		}
		names := columns[strings.ToLower(id)]
		if len(names) == 0 {
			return nil, fmt.Errorf("不可用的 BI 表 %s", id)
		}
		physical := t.Clone()
		physical.Alias = nil
		projection := &sql.SelectStatement{Source: physical}
		for _, name := range names {
			projection.Columns = append(projection.Columns, &sql.ResultColumn{Expr: &sql.Ident{Name: name, Quoted: true}})
		}
		alias := t.Alias
		if alias == nil {
			alias = t.Name
		}
		return &sql.ParenSource{X: projection, Alias: alias}, nil
	}), sel)
	if err != nil {
		return "", nil, err
	}
	return sel.String(), params, nil
}
