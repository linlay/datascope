package adminapi

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	parser "github.com/rqlite/sql"

	"datascope-server/internal/bi"
)

// The widget index belongs to the requested published version or immutable preview snapshot.
// Only the server resolves its configured binding into a field expression.
type biSelection struct {
	Widget int   `json:"widget"`
	Value  any   `json:"value"`
	Values []any `json:"values"`
}

func (w biWidget) appliesTo(id string) bool {
	return w.Targets == nil || slices.Contains(*w.Targets, id)
}

// A legacy model can use :arg_option inside a correlated EXISTS. Apply the
// union to its row predicate, before grouping, so an order matching multiple
// products is still counted once. Only generated names enter the SQL.
func biModelOptions(query string, options []float64, params map[string]any) (string, error) {
	stmt, err := parser.NewParser(strings.NewReader(query)).ParseStatement()
	if err != nil {
		return "", err
	}
	sel, ok := stmt.(*parser.SelectStatement)
	if !ok || sel.WhereExpr == nil {
		return "", errors.New("专用模型多选需要行筛选条件")
	}
	original := sel.WhereExpr
	// Repeating WHERE cannot implement a scalar used in a projection, JOIN
	// or HAVING. Ask for the list placeholder rather than returning partial data.
	sel.WhereExpr = nil
	_, err = parser.Walk(parser.VisitFunc(func(n parser.Node) (parser.Node, error) {
		if b, ok := n.(*parser.BindExpr); ok && b.Name == ":arg_option" {
			return n, errors.New("此模型在 WHERE 以外使用单值商品参数，多选请配置 IN ({option_values})")
		}
		return n, nil
	}), sel)
	if err != nil {
		return "", err
	}
	sel.WhereExpr = original
	for i, opt := range options[1:] {
		name := fmt.Sprintf("arg_option_%d", i+1)
		expr, err := parser.Walk(parser.VisitFunc(func(node parser.Node) (parser.Node, error) {
			if bind, ok := node.(*parser.BindExpr); ok && bind.Name == ":arg_option" {
				bind.Name = ":" + name
				params[name] = opt
			}
			return node, nil
		}), parser.CloneExpr(original))
		if err != nil {
			return "", err
		}
		sel.WhereExpr = &parser.BinaryExpr{X: sel.WhereExpr, Op: parser.OR, Y: &parser.ParenExpr{X: expr.(parser.Expr)}}
	}
	return sel.String(), nil
}

func biLinkedConditions(model bi.Model, ds *bi.Dataset, page biPage, target int, selections []biSelection, params map[string]any) ([]string, []float64, error) {
	var conditions []string
	var options []float64
	seen := make(map[int]bool)
	for _, s := range selections {
		if s.Widget < 0 || s.Widget >= len(page.Widgets) || seen[s.Widget] {
			return nil, nil, errors.New("无效或重复的筛选来源")
		}
		seen[s.Widget] = true
		w := page.Widgets[s.Widget]
		if w.Kind != "filter" && w.Kind != "chart" {
			return nil, nil, errors.New("此组件不能作为筛选来源")
		}
		values := s.Values
		if values == nil {
			values = []any{s.Value}
		} else if w.Kind != "filter" || s.Value != nil {
			return nil, nil, errors.New("只有普通筛选器支持多选值")
		}
		if len(values) > 100 {
			return nil, nil, errors.New("筛选值超过查询绑定参数上限（100）")
		}
		for _, v := range values {
			switch v.(type) {
			case string, float64, bool, nil:
			default:
				return nil, nil, errors.New("无效的筛选值")
			}
		}
		binding := page.linkedField(w, page.Widgets[target])
		if s.Widget == target || binding == "" || len(values) == 0 {
			continue
		}
		if ds == nil && w.Kind == "filter" && w.Binding == "option" {
			for _, v := range values {
				n, ok := v.(float64)
				if !ok || n <= 0 || math.Trunc(n) != n || n > 9007199254740991 {
					return nil, nil, errors.New("无效的模型候选值")
				}
				options = append(options, n)
			}
			continue
		}
		var field string
		if ds != nil {
			if w.Kind == "chart" {
				field = biGroupField(*ds, w.Binding, w.Grain)
			} else {
				field, _ = ds.Field(binding)
			}
		} else {
			dim := biModelDimension(model, w.Binding, w.Grain)
			field = dim.Expr
		}
		if field == "" {
			return nil, nil, errors.New("不可用的联动字段")
		}
		var names, alternatives []string
		hasNull := false
		for i, v := range values {
			if v == nil {
				hasNull = true
				continue
			}
			name := fmt.Sprintf("arg_link_%d_%d", s.Widget, i)
			params[name] = v
			names = append(names, ":"+name)
		}
		if len(names) > 0 {
			alternatives = append(alternatives, field+" IN ("+strings.Join(names, ", ")+")")
		}
		if hasNull {
			alternatives = append(alternatives, field+" IS NULL")
		}
		conditions = append(conditions, "("+strings.Join(alternatives, " OR ")+")")
	}
	return conditions, options, nil
}
