package catalog

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"datascope-server/internal/rewrite"
	"datascope-server/internal/store"
)

// SaveRelationships merges only the submitted IDs into the current configuration.
// Bulk foreign-key imports share the same revision check and transaction as edits.
func (c *Catalog) SaveRelationships(ctx context.Context, id string, revision int, etag string, changes []store.Relationship) (*Database, error) {
	if len(changes) == 0 {
		return nil, errors.New("请选择关系")
	}
	err := c.updateContext(ctx, "database.relationships", id, func(items *[]Database) error {
		for i := range *items {
			d := &(*items)[i]
			if d.ID != id {
				continue
			}
			if d.Revision != revision || d.ETag != etag {
				return errors.New("配置已更新，请刷新后重试")
			}
			if d.Discovery == nil {
				return errors.New("请先登记表结构")
			}
			next, err := mergeRelationships(d.Discovery.Tables, d.Discovery.Relationships, changes)
			if err != nil {
				return err
			}
			d.Discovery.Relationships = next
			d.Revision++
			return nil
		}
		return errors.New("数据库不存在")
	})
	if err != nil {
		return nil, err
	}
	return c.Get(id)
}

func mergeRelationships(tables []store.TableSchema, existing, changes []store.Relationship) ([]store.Relationship, error) {
	next := slices.Clone(existing)
	seen := map[string]bool{}
	for _, r := range changes {
		r.Name = strings.TrimSpace(r.Name)
		if !validID.MatchString(r.ID) || seen[r.ID] || r.Name == "" || len(r.Name) > 512 || len(r.ReverseName) > 512 {
			return nil, errors.New("关系标识或名称无效")
		}
		seen[r.ID] = true
		if !slices.Contains([]string{"many_to_one", "one_to_many", "one_to_one", "many_to_many", "unknown"}, r.Cardinality) {
			return nil, errors.New("关系基数无效")
		}
		if err := r.Validate(tables); err != nil {
			old := slices.IndexFunc(next, func(x store.Relationship) bool { return x.ID == r.ID })
			if r.Enabled || old < 0 {
				return nil, err
			}
			// Permit disabling a stale mapping without replacing it.
			prior := next[old]
			prior.Enabled = false
			if !reflect.DeepEqual(prior, r) {
				return nil, err
			}
			next[old] = prior
			continue
		}
		for _, other := range next {
			if other.ID != r.ID && r.ForeignKey != "" && other.From == r.From && other.ForeignKey == r.ForeignKey {
				return nil, fmt.Errorf("外键已导入：%s", r.ForeignKey)
			}
		}
		idx := slices.IndexFunc(next, func(x store.Relationship) bool { return x.ID == r.ID })
		if idx < 0 {
			next = append(next, r)
		} else {
			next[idx] = r
		}
	}
	return next, nil
}

// ImportRelationshipSchema checks declared endpoints against the live database.
// Network imports register only tables explicitly referenced by this configuration.
func ImportRelationshipSchema(ctx context.Context, st *store.Store, tables []store.TableSchema, relations []store.Relationship) ([]store.TableSchema, []store.Relationship, error) {
	known := map[string]bool{}
	for _, table := range tables {
		known[table.Name] = true
	}
	for _, r := range relations {
		for _, name := range []string{r.From, r.To} {
			if known[name] {
				continue
			}
			schema, err := st.Describe(ctx, name)
			if err != nil {
				return nil, nil, err
			}
			if schema.Name != name {
				return nil, nil, fmt.Errorf("请使用已登记的完整表名：%s", schema.Name)
			}
			tables = append(tables, *schema)
			known[name] = true
		}
	}
	result, err := mergeRelationships(tables, nil, relations)
	return tables, result, err
}

// VisibleRelationships applies the same table/column policy used by describe_table.
// Masked omit fields and incomplete compound keys suppress the entire relationship.
func VisibleRelationships(rs []store.Relationship, tables []store.TableSchema, cfg *rewrite.Config, table string) []store.Relationship {
	out := []store.Relationship{}
	if cfg == nil || len(rs) == 0 {
		return out
	}
	byName := make(map[string]store.TableSchema, len(tables))
	for _, schema := range tables {
		byName[strings.ToLower(schema.Name)] = schema
	}
	allowed := map[string]map[string]bool{}
	for _, p := range cfg.Tables {
		if p == nil || (p.Enabled != nil && !*p.Enabled) {
			continue
		}
		schema, ok := byName[strings.ToLower(p.Table)]
		if !ok {
			continue
		}
		whitelist := map[string]bool{}
		for _, col := range p.Columns {
			whitelist[strings.ToLower(col)] = true
		}
		fields := map[string]bool{}
		for _, c := range schema.Columns {
			if c.Masking != nil && c.Masking.Type == "omit" {
				continue
			}
			if p.Columns == nil || whitelist[strings.ToLower(c.Name)] {
				fields[c.Name] = true
			}
		}
		allowed[schema.Name] = fields
	}
	for _, r := range rs {
		if !r.Enabled || (table != "" && !strings.EqualFold(r.From, table) && !strings.EqualFold(r.To, table)) {
			continue
		}
		if r.Validate([]store.TableSchema{byName[strings.ToLower(r.From)], byName[strings.ToLower(r.To)]}) != nil {
			continue
		}
		if slices.ContainsFunc(r.Pairs, func(p store.ColumnPair) bool { return !allowed[r.From][p.From] || !allowed[r.To][p.To] }) {
			continue
		}
		if table != "" && !strings.EqualFold(r.From, table) {
			r = r.Reverse()
		}
		out = append(out, r)
	}
	return out
}

// FilterDescription removes raw metadata that would disclose a hidden join endpoint.
// The live DDL is indivisible, so withhold it when any referenced key is restricted.
func FilterDescription(schema *store.TableSchema, registered []store.TableSchema, cfg *rewrite.Config, policy *rewrite.Policy) {
	restricted := policy.Columns != nil
	if restricted {
		schema.Columns = slices.DeleteFunc(schema.Columns, func(c store.Column) bool {
			return !slices.ContainsFunc(policy.Columns, func(name string) bool { return strings.EqualFold(name, c.Name) })
		})
	}
	for _, fk := range schema.ForeignKeys {
		target, ok := cfg.Lookup(fk.Target)
		if !ok || target.Enabled != nil && !*target.Enabled {
			restricted = true
			break
		}
		for _, p := range fk.Pairs {
			if target.Columns != nil && !slices.ContainsFunc(target.Columns, func(name string) bool { return strings.EqualFold(name, p.To) }) {
				restricted = true
				break
			}
			for _, t := range registered {
				if !strings.EqualFold(t.Name, fk.Target) {
					continue
				}
				if slices.ContainsFunc(t.Columns, func(c store.Column) bool {
					return strings.EqualFold(c.Name, p.To) && c.Masking != nil && c.Masking.Type == "omit"
				}) {
					restricted = true
				}
				break
			}
			if slices.ContainsFunc(schema.Columns, func(c store.Column) bool {
				return strings.EqualFold(c.Name, p.From) && c.Masking != nil && c.Masking.Type == "omit"
			}) {
				restricted = true
			}
		}
		if restricted {
			break
		}
	}
	if restricted {
		schema.DDL = ""
		schema.Indexes = []string{}
		for i := range schema.Columns {
			schema.Columns[i].References = ""
		}
	}
	schema.ForeignKeys = nil
}
