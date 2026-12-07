package adminapi

import (
	"errors"
	"fmt"
	"math"

	"datascope-server/internal/bi"
)

// The widget index belongs to the requested published version or immutable preview snapshot.
// Only the server resolves its configured binding into a field expression.
type biSelection struct {
	Widget int `json:"widget"`
	Value  any `json:"value"`
}

func biLinkedConditions(model bi.Model, ds *bi.Dataset, page biPage, target int, selections []biSelection, params map[string]any) ([]string, int64, error) {
	var conditions []string
	var option int64
	seen := make(map[int]bool)
	for _, s := range selections {
		if s.Widget < 0 || s.Widget >= len(page.Widgets) || seen[s.Widget] {
			return nil, 0, errors.New("无效或重复的筛选来源")
		}
		seen[s.Widget] = true
		w := page.Widgets[s.Widget]
		if w.Kind != "filter" && w.Kind != "chart" {
			return nil, 0, errors.New("此组件不能作为筛选来源")
		}
		switch s.Value.(type) {
		case string, float64, nil:
		default:
			return nil, 0, errors.New("无效的筛选值")
		}
		if s.Widget == target {
			continue
		}
		if ds == nil && w.Kind == "filter" && w.Binding == "option" {
			n, ok := s.Value.(float64)
			if !ok || n <= 0 || math.Trunc(n) != n || n > 9007199254740991 {
				return nil, 0, errors.New("无效的模型候选值")
			}
			option = int64(n)
			continue
		}
		var field string
		if ds != nil {
			if w.Kind == "chart" {
				field = biGroupField(*ds, page, w.Binding)
			} else {
				field, _ = ds.Field(w.Binding)
			}
		} else {
			dim, _ := biFind(model.Dimensions, w.Binding)
			field = dim.Expr
		}
		if field == "" {
			return nil, 0, errors.New("不可用的联动字段")
		}
		if s.Value == nil {
			conditions = append(conditions, field+" IS NULL")
			continue
		}
		name := fmt.Sprintf("arg_link_%d", s.Widget)
		conditions = append(conditions, field+" = :"+name)
		params[name] = s.Value
	}
	return conditions, option, nil
}
