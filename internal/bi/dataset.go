package bi

import (
	"fmt"
	"regexp"
	"strings"

	"datascope-server/internal/catalog"
	"datascope-server/internal/dialect"
)

// Bindings are derived from published schema and query policy, never from client SQL.
type Dataset struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Dimensions []Choice `json:"dimensions"`
	Metrics    []Choice `json:"metrics"`
	From       string   `json:"-"`
}

var numericType = regexp.MustCompile(`(?i)^(tinyint|smallint|mediumint|bigint|int[248]?|integer|decimal|numeric|number|real|float[48]?|double|money)(\b|\()`)
var opaqueType = regexp.MustCompile(`(?i)(blob|binary|bytea|json|xml|geometry|geography|array|\[\])`)

func Datasets(d *catalog.Database) []Dataset {
	out := []Dataset{}
	if d.Discovery == nil || d.Config == nil {
		return out
	}
	quote := dialect.Engine{Driver: d.Driver}.Quote
	for _, t := range d.Discovery.Tables {
		var allowed map[string]bool
		enabled := false
		for _, p := range d.Config.Tables {
			if p == nil || !strings.EqualFold(p.Table, t.Name) {
				continue
			}
			enabled = p.Enabled == nil || *p.Enabled
			if p.Columns != nil {
				allowed = map[string]bool{}
				for _, c := range p.Columns {
					allowed[strings.ToLower(c)] = true
				}
			}
			break
		}
		if !enabled {
			continue
		}
		ds := Dataset{ID: t.Name, Name: t.DisplayName, From: quote(t.Name), Metrics: []Choice{{ID: "count", Name: "记录数", Expr: "COUNT(*)"}}}
		if ds.Name == "" {
			ds.Name = t.Name
		}
		if schema, table := dialect.SplitTable(t.Name, ""); schema != "" {
			ds.From = quote(schema) + "." + quote(table)
		}
		for _, c := range t.Columns {
			if allowed != nil && !allowed[strings.ToLower(c.Name)] || c.Masking.Active() || opaqueType.MatchString(c.Type) {
				continue
			}
			name := c.DisplayName
			if name == "" {
				name = c.Name
			}
			expr := quote(c.Name)
			ds.Dimensions = append(ds.Dimensions, Choice{ID: c.Name, Name: name, Expr: expr})
			if numericType.MatchString(c.Type) && !c.PrimaryKey {
				ds.Metrics = append(ds.Metrics, Choice{ID: "sum:" + c.Name, Name: name + "合计", Expr: "SUM(" + expr + ")"})
			}
		}
		if len(ds.Dimensions) > 0 {
			out = append(out, ds)
		}
	}
	return out
}
func (d Dataset) Field(id string) (string, error) {
	for _, c := range d.Dimensions {
		if c.ID == id {
			return c.Expr, nil
		}
	}
	return "", fmt.Errorf("不可用的 BI 字段 %q", id)
}
