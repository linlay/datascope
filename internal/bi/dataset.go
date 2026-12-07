package bi

import (
	"fmt"
	"regexp"
	"strings"

	"datascope-server/internal/catalog"
	"datascope-server/internal/dialect"
	"datascope-server/internal/store"
)

// Bindings are derived from published schema and query policy, never from client SQL.
type Dataset struct {
	DetailKey  []string `json:"-"`
	Driver     string   `json:"-"`
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Dimensions []Choice `json:"dimensions"`
	Metrics    []Choice `json:"metrics"`
	From       string   `json:"-"`
}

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
		ds := Dataset{Driver: d.Driver, ID: t.Name, Name: t.DisplayName, From: quote(t.Name), Metrics: []Choice{{ID: "count", Aggregation: "count", Name: "记录数", Expr: "COUNT(*)"}}}
		if ds.Name == "" {
			ds.Name = t.Name
		}
		if schema, table := dialect.SplitTable(t.Name, ""); schema != "" {
			ds.From = quote(schema) + "." + quote(table)
		}
		var primaryColumns int
		for _, c := range t.Columns {
			if c.PrimaryKey {
				primaryColumns++
			}
			if allowed != nil && !allowed[strings.ToLower(c.Name)] || c.Masking.Active() || opaqueType.MatchString(c.Type) {
				continue
			}
			annotation := d.Discovery.Annotations[t.Name].Columns[c.Name]
			if annotation.DisplayName != "" {
				c.DisplayName = annotation.DisplayName
			}
			settings := store.BIField{}
			if annotation.BI != nil {
				settings = *annotation.BI
			}
			field, err := c.ResolveBI(settings)
			if err != nil {
				// Rediscovery can change the physical type under an existing annotation.
				field, _ = c.ResolveBI(store.BIField{})
			}
			name := c.DisplayName
			if name == "" {
				name = c.Name
			}
			expr := quote(c.Name)
			if c.PrimaryKey {
				ds.DetailKey = append(ds.DetailKey, expr)
			}
			ds.Dimensions = append(ds.Dimensions, Choice{ID: c.Name, Name: name, Expr: expr, DataType: c.Type, Role: field.Role, DefaultAggregation: field.DefaultAggregation, Format: field.Format, DateEligible: field.Role == "date", LegacyDate: c.CanBindBIDate(), NativeDate: c.NativeBIDate()})
			ds.Metrics = append(ds.Metrics, Choice{ID: "distinct:" + c.Name, Aggregation: "distinct", Name: name + "去重数", Expr: "COUNT(DISTINCT " + expr + ")"})
			if c.NumericBIField() {
				for _, stat := range []struct{ id, name, fn string }{
					{"sum", "合计", "SUM"}, {"avg", "平均值", "AVG"}, {"min", "最小值", "MIN"}, {"max", "最大值", "MAX"},
				} {
					ds.Metrics = append(ds.Metrics, Choice{ID: stat.id + ":" + c.Name, LegacyOnly: field.Role != "measure", Format: field.Format, Aggregation: stat.id, Name: name + stat.name, Expr: stat.fn + "(" + expr + ")"})
				}
			}
		}
		// Without a complete visible primary key, break ties on the visible tuple.
		if primaryColumns == 0 || len(ds.DetailKey) != primaryColumns {
			ds.DetailKey = nil
			for _, field := range ds.Dimensions {
				ds.DetailKey = append(ds.DetailKey, field.Expr)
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
