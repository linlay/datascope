package bi

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
)

// Models are installed by the operator. Page authors select stable binding IDs.
type Choice struct {
	DataType           string `json:"dataType,omitempty"`
	Role               string `json:"role,omitempty"`
	DefaultAggregation string `json:"defaultAggregation,omitempty"`
	Format             string `json:"format,omitempty"`
	LegacyOnly         bool   `json:"legacyOnly,omitempty"`
	LegacyDate         bool   `json:"-"`
	Aggregation        string `json:"aggregation,omitempty"`
	NativeDate         bool   `json:"nativeDate,omitempty"`
	DateEligible       bool   `json:"dateEligible,omitempty"`
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Unit               string `json:"unit,omitempty"`
	Expr               string `json:"expr,omitempty"`
	Label              string `json:"label,omitempty"`
}
type Model struct {
	Driver     string   `json:"-"`
	NativeDate bool     `json:"nativeDate,omitempty"`
	DateField  string   `json:"date_field,omitempty"`
	DateName   string   `json:"date_name,omitempty"`
	Database   string   `json:"database"`
	Name       string   `json:"name"`
	Filter     string   `json:"filter"`
	Dimensions []Choice `json:"dimensions"`
	Metrics    []Choice `json:"metrics"`
	Options    string   `json:"options"`
	Group      string   `json:"group"`
	Details    string   `json:"details"`
	Lines      string   `json:"lines"`
}

func (m Model) SupportsDates() bool {
	if m.DateField == "" || m.Group == "" {
		return false
	}
	for _, query := range []string{m.Group, m.Options, m.Details, m.Lines} {
		if query != "" && !strings.Contains(query, "{date_range}") {
			return false
		}
	}
	return true
}

// Recognize only whole expressions from legacy model files. A sum divided by
// another aggregate, for example, does not inherit the additivity of SUM.
const simpleColumn = `[a-z_][a-z0-9_]*(?:\s*\.\s*[a-z_][a-z0-9_]*)*`

var simpleAggregate = regexp.MustCompile(`(?i)^\s*(count|sum|avg|min|max)\s*\(\s*(distinct\s+)?(` + simpleColumn + `|\*)\s*\)\s*$`)
var zeroDefault = regexp.MustCompile(`(?is)^\s*coalesce\s*\(\s*(.+)\s*,\s*0\s*\)\s*$`)

func modelAggregation(expr string) string {
	if wrapped := zeroDefault.FindStringSubmatch(expr); wrapped != nil {
		expr = wrapped[1]
	}
	parts := simpleAggregate.FindStringSubmatch(expr)
	if parts == nil {
		return "unknown"
	}
	kind := strings.ToLower(parts[1])
	if parts[2] != "" {
		if kind == "count" {
			return "distinct"
		}
		if kind == "sum" {
			return "unknown"
		}
	}
	return kind
}

func (c Choice) PieAllowed() bool {
	return c.Aggregation == "count" || c.Aggregation == "sum"
}

var ErrDisabled = errors.New("此库没有专用 BI 模型")

func Load(id string) (Model, error) {
	var m Model
	path := os.Getenv("DATASCOPE_BI_MODEL")
	if path == "" {
		return Model{}, ErrDisabled
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &m) != nil || len(m.Dimensions) == 0 || len(m.Metrics) == 0 {
		return Model{}, errors.New("BI 数据绑定配置不可用")
	}
	if id != m.Database {
		return Model{}, ErrDisabled
	}
	// Expose the configured range field as a raw date dimension on models
	// whose grouping template supports dynamic keys. Keep existing IDs stable.
	if m.DateField != "" && strings.Contains(m.Group, "{key}") && strings.Contains(m.Group, "{group_by}") && strings.Contains(m.Group, "{label}") {
		id := "date"
		ids := map[string]bool{}
		found := false
		for i := range m.Dimensions {
			d := &m.Dimensions[i]
			ids[d.ID] = true
			if d.Expr == m.DateField && d.Label == m.DateField {
				d.DateEligible = true
				d.NativeDate = d.NativeDate || m.NativeDate
				m.NativeDate = d.NativeDate
				found = true
			}
		}
		if !found {
			for ids[id] {
				id = "_" + id
			}
			name := m.DateName
			if name == "" {
				name = "日期"
			}
			m.Dimensions = append(m.Dimensions, Choice{ID: id, Name: name, Expr: m.DateField, Label: m.DateField, DateEligible: true, NativeDate: m.NativeDate})
		}
	}
	for i := range m.Metrics {
		m.Metrics[i].Aggregation = modelAggregation(m.Metrics[i].Expr)
	}
	return m, nil
}
