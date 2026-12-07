package catalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"datascope-server/internal/action"
	"datascope-server/internal/management"
	"datascope-server/internal/rewrite"
	"datascope-server/internal/store"
	"datascope-server/internal/view"
)

// Each selected group is present even when empty. Omissions never delete target objects.
type ReleaseScope struct {
	Query     bool `json:"query"`
	Actions   bool `json:"actions"`
	Views     bool `json:"views"`
	Knowledge bool `json:"knowledge"`
}
type ReleasePackage struct {
	Version   int                 `json:"version"`
	Source    string              `json:"source"`
	Revision  int                 `json:"revision"`
	Query     *ReleaseQuery       `json:"query,omitempty"`
	Actions   *ReleaseActions     `json:"actions,omitempty"`
	Views     *ReleaseViews       `json:"views,omitempty"`
	Knowledge *[]ReleaseKnowledge `json:"knowledge,omitempty"`
}

// Reject files from incompatible formats instead of silently dropping settings.
func (p *ReleasePackage) UnmarshalJSON(data []byte) error {
	if len(data) > 16<<20 {
		return errors.New("配置包超过 16 MiB")
	}
	type plain ReleasePackage
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode((*plain)(p))
}

type ReleaseQuery struct {
	Schemes       []rewrite.SchemeInfo `json:"schemes"`
	Tables        []rewrite.Policy     `json:"tables"`
	Relationships []store.Relationship `json:"relationships"`
	Fields        []ReleaseField       `json:"fields"`
}
type ReleaseField struct {
	Table      string            `json:"table"`
	Column     string            `json:"column,omitempty"`
	Annotation *store.Annotation `json:"annotation,omitempty"`
	Mask       *store.Masking    `json:"mask,omitempty"`
}
type ReleaseActions struct {
	Definitions []action.Definition `json:"definitions"`
	Libraries   []action.Library    `json:"libraries"`
}
type ReleaseViews struct {
	Definitions []view.Definition `json:"definitions"`
	Default     string            `json:"default,omitempty"`
}
type ReleaseKnowledge struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
	Published   bool   `json:"published"`
}
type ReleaseChange struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Status string `json:"status"`
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`
}
type ReleasePreview struct {
	Changes      []ReleaseChange `json:"changes"`
	Issues       []string        `json:"issues"`
	Confirmation string          `json:"confirmation"`
	Applied      bool            `json:"applied"`
}

func portablePolicy(p rewrite.Policy) rewrite.Policy {
	p.CompiledSQL, p.CompiledGuard = "", ""
	p.Params, p.GuardParams = nil, nil
	return p
}

func exportRelease(d Database, records []management.Record, scope ReleaseScope) (*ReleasePackage, error) {
	if scope == (ReleaseScope{}) {
		return nil, errors.New("请选择配置范围")
	}
	pkg := &ReleasePackage{Version: 1, Source: d.ID, Revision: d.Revision}
	if scope.Actions {
		pkg.Actions = &ReleaseActions{d.Actions, d.ActionLibraries}
	}
	if scope.Views {
		pkg.Views = &ReleaseViews{d.Views, d.QueryViewID}
	}
	if scope.Query {
		if d.Config == nil {
			return nil, errors.New("数据源缺少查询配置")
		}
		q := &ReleaseQuery{Schemes: d.Config.Schemes}
		for _, p := range d.Config.Tables {
			if p == nil {
				return nil, errors.New("无效的查询配置")
			}
			q.Tables = append(q.Tables, portablePolicy(*p))
		}
		if dis := d.Discovery; dis != nil {
			q.Relationships = dis.Relationships
			for table, a := range dis.Annotations {
				if a.Annotation != (store.Annotation{}) {
					q.Fields = append(q.Fields, ReleaseField{Table: table, Annotation: &a.Annotation})
				}
				for col, v := range a.Columns {
					q.Fields = append(q.Fields, ReleaseField{Table: table, Column: col, Annotation: &v})
				}
			}
			for _, t := range dis.Tables {
				for _, c := range t.Columns {
					if c.Masking != nil {
						q.Fields = append(q.Fields, ReleaseField{Table: t.Name, Column: c.Name, Mask: c.Masking})
					}
				}
			}
			sort.Slice(q.Fields, func(i, j int) bool { return fieldKey(q.Fields[i]) < fieldKey(q.Fields[j]) })
		}
		pkg.Query = q
	}
	if scope.Knowledge {
		entries := []ReleaseKnowledge{}
		for _, r := range records {
			var k struct {
				ReleaseKnowledge
				Description *string `json:"description"`
				Summary     string  `json:"summary"`
			}
			if err := json.Unmarshal([]byte(r.Data), &k); err != nil {
				return nil, err
			}
			k.ReleaseKnowledge.Description = k.Summary
			if k.Description != nil {
				k.ReleaseKnowledge.Description = *k.Description
			}
			entries = append(entries, k.ReleaseKnowledge)
		}
		pkg.Knowledge = &entries
	}
	return pkg, nil
}

func (c *Catalog) ExportRelease(ctx context.Context, id string, scope ReleaseScope) (pkg *ReleasePackage, err error) {
	err = c.Management.WithReleaseTarget(ctx, id, func(s management.CloneSnapshot) (*management.CloneReplacement, error) {
		var d Database
		if err := json.Unmarshal(s.Database, &d); err != nil {
			return nil, err
		}
		var e error
		pkg, e = exportRelease(d, s.Knowledge, scope)
		if e == nil {
			raw, err := json.Marshal(pkg)
			if err != nil {
				return nil, err
			}
			if len(raw) > 16<<20 {
				return nil, errors.New("配置包超过 16 MiB，请缩小导出范围")
			}
		}
		return nil, e
	})
	return
}

func fieldKey(f ReleaseField) string {
	kind := "annotation"
	if f.Mask != nil {
		kind = "mask"
	}
	// SQL identifiers can contain dots.
	raw, _ := json.Marshal([]string{f.Table, f.Column, kind})
	return string(raw)
}

// Merge by stable identity, preserving target order and appending new objects.
func mergeRelease[T any](kind string, target, incoming []T, key func(T) string, p *ReleasePreview) []T {
	index := map[string]int{}
	for i, v := range target {
		index[key(v)] = i
	}
	seen := map[string]bool{}
	for _, v := range incoming {
		id := key(v)
		if id == "" || seen[id] {
			p.Issues = append(p.Issues, fmt.Sprintf("%s 标识为空或重复: %s", kind, id))
			continue
		}
		seen[id] = true
		change := ReleaseChange{Kind: kind, ID: id, Status: "added", After: v}
		if i, ok := index[id]; ok {
			old := target[i]
			// Compare the portable form, excluding in-memory compiled state.
			a, _ := json.Marshal(old)
			b, _ := json.Marshal(v)
			if bytes.Equal(a, b) {
				change.Status = "unchanged"
				change.After = nil
			} else {
				change.Status = "modified"
				change.Before = old
				target[i] = v
			}
		} else {
			target = append(target, v)
		}
		p.Changes = append(p.Changes, change)
	}
	for _, v := range target {
		if id := key(v); !seen[id] {
			p.Changes = append(p.Changes, ReleaseChange{Kind: kind, ID: id, Status: "target_only"})
		}
	}
	return target
}

func (c *Catalog) PublishRelease(ctx context.Context, id string, pkg *ReleasePackage, confirmation string, commit bool) (*ReleasePreview, error) {
	if pkg == nil || pkg.Version != 1 || pkg.Source == "" || pkg.Revision < 1 {
		return nil, errors.New("配置包来源或版本无效")
	}
	scope := ReleaseScope{pkg.Query != nil, pkg.Actions != nil, pkg.Views != nil, pkg.Knowledge != nil}
	p := &ReleasePreview{Changes: []ReleaseChange{}, Issues: []string{}}
	err := c.Management.WithReleaseTarget(ctx, id, func(s management.CloneSnapshot) (*management.CloneReplacement, error) {
		var d Database
		if err := json.Unmarshal(s.Database, &d); err != nil {
			return nil, err
		}
		current, err := exportRelease(d, s.Knowledge, scope)
		if err != nil {
			return nil, err
		}
		st, err := c.OpenStore(ctx, &d)
		if err != nil {
			return nil, err
		}
		defer st.Close()
		actual, err := captureSchema(ctx, st)
		if err != nil {
			return nil, err
		}
		hadHMAC := hasHMAC(d.Discovery)
		if q := pkg.Query; q != nil {
			mergeReleaseQuery(&d, current.Query, q, actual, p)
		}
		if a := pkg.Actions; a != nil {
			d.Actions = mergeRelease("action", d.Actions, a.Definitions, func(x action.Definition) string { return x.Name }, p)
			d.ActionLibraries = mergeRelease("library", d.ActionLibraries, a.Libraries, func(x action.Library) string { return x.Name }, p)
		}
		if v := pkg.Views; v != nil {
			d.Views = mergeRelease("view", d.Views, v.Definitions, func(x view.Definition) string { return x.ID }, p)
			var oldDefault, newDefault []string
			if d.QueryViewID != "" {
				oldDefault = []string{d.QueryViewID}
			}
			if v.Default != "" {
				newDefault = []string{v.Default}
			}
			defaults := mergeRelease("default_view", oldDefault, newDefault, func(string) string { return "default" }, p)
			if len(defaults) > 0 {
				d.QueryViewID = defaults[0]
			}
		}
		var records []management.Record
		if pkg.Knowledge != nil {
			records, err = mergeReleaseKnowledge(id, s.Knowledge, *current.Knowledge, *pkg.Knowledge, p)
			if err != nil {
				return nil, err
			}
		}
		if d.Config == nil {
			return nil, errors.New("目标库缺少查询配置")
		}
		if err := d.Config.Validate(); err != nil {
			p.Issues = append(p.Issues, err.Error())
		}
		if err := validateActions(d); err != nil {
			p.Issues = append(p.Issues, err.Error())
		}
		if len(p.Issues) == 0 {
			checks := &ClonePreview{}
			checkCloneDependencies(ctx, st, &d, actual, checks)
			p.Issues = append(p.Issues, checks.Issues...)
		}
		digest, err := json.Marshal([]any{pkg, id, s.Token, actual})
		if err != nil {
			return nil, err
		}
		p.Confirmation = fmt.Sprintf("%x", sha256.Sum256(digest))
		if !commit {
			return nil, nil
		}
		if confirmation != p.Confirmation {
			return nil, errors.New("配置包、目标配置或结构已变化，请重新预览")
		}
		if len(p.Issues) > 0 {
			return nil, fmt.Errorf("无法发布：%s", strings.Join(p.Issues, "；"))
		}
		for _, change := range p.Changes {
			if change.Status == "added" || change.Status == "modified" {
				d.Revision++
				raw, err := json.Marshal(d)
				if err != nil {
					return nil, err
				}
				if hasHMAC(d.Discovery) && !hadHMAC {
					if _, err := c.Management.MaskingKey(id, true); err != nil {
						return nil, err
					}
				}
				p.Applied = true
				return &management.CloneReplacement{Database: raw, Knowledge: records}, nil
			}
		}
		return nil, nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func mergeReleaseQuery(d *Database, old, in *ReleaseQuery, actual []store.TableSchema, p *ReleasePreview) {
	d.Config.Schemes = mergeRelease("scheme", old.Schemes, in.Schemes, func(s rewrite.SchemeInfo) string { return string(s.Scheme) }, p)
	tables := mergeRelease("policy", old.Tables, in.Tables, func(t rewrite.Policy) string { return strings.ToLower(t.Table) }, p)
	d.Config.Tables = nil
	live := map[string]map[string]bool{}
	for _, t := range actual {
		cols := map[string]bool{}
		for _, c := range t.Columns {
			cols[strings.ToLower(c.Name)] = true
		}
		live[strings.ToLower(t.Name)] = cols
	}
	check := func(t, c string) {
		cols := live[strings.ToLower(t)]
		if cols == nil {
			p.Issues = append(p.Issues, "目标缺少或未登记表 "+t)
		} else if c != "" && !cols[strings.ToLower(c)] {
			p.Issues = append(p.Issues, "目标缺少字段 "+t+"."+c)
		}
	}
	for i := range tables {
		t := &tables[i]
		check(t.Table, "")
		for _, col := range t.Columns {
			check(t.Table, col)
		}
		d.Config.Tables = append(d.Config.Tables, t)
	}
	if d.Discovery == nil {
		if len(in.Relationships) == 0 && len(in.Fields) == 0 {
			return
		}
		d.Discovery = &Discovery{}
	}
	dis := d.Discovery
	dis.Relationships = mergeRelease("relationship", old.Relationships, in.Relationships, func(r store.Relationship) string { return r.ID }, p)
	if _, err := mergeRelationships(actual, nil, dis.Relationships); err != nil {
		p.Issues = append(p.Issues, err.Error())
	}
	mergeRelease("field", old.Fields, in.Fields, fieldKey, p)
	for _, f := range in.Fields {
		check(f.Table, f.Column)
		if (f.Annotation == nil) == (f.Mask == nil) {
			p.Issues = append(p.Issues, "字段配置需要一项注释或脱敏规则")
			continue
		}
		if f.Annotation != nil {
			if len(f.Annotation.DisplayName) > 512 || (f.Annotation.Comment != nil && len(*f.Annotation.Comment) > 20000) {
				p.Issues = append(p.Issues, "名称或说明过长 "+f.Table+"."+f.Column)
				continue
			}
			if dis.Annotations == nil {
				dis.Annotations = map[string]store.TableAnnotation{}
			}
			a := dis.Annotations[f.Table]
			if f.Column == "" {
				a.Annotation = *f.Annotation
			} else {
				if a.Columns == nil {
					a.Columns = map[string]store.Annotation{}
				}
				a.Columns[f.Column] = *f.Annotation
			}
			dis.Annotations[f.Table] = a
		} else {
			if err := f.Mask.Validate(); err != nil {
				p.Issues = append(p.Issues, err.Error())
				continue
			}
			found := false
			for i := range dis.Tables {
				t := &dis.Tables[i]
				if t.Name == f.Table {
					for j := range t.Columns {
						if t.Columns[j].Name == f.Column {
							t.Columns[j].Masking = f.Mask
							found = true
						}
					}
				}
			}
			if !found {
				p.Issues = append(p.Issues, "请先同步目标脱敏字段 "+f.Table+"."+f.Column)
			}
		}
	}
}

func mergeReleaseKnowledge(id string, existing []management.Record, current, incoming []ReleaseKnowledge, p *ReleasePreview) ([]management.Record, error) {
	mergeRelease("knowledge", current, incoming, func(k ReleaseKnowledge) string { return k.ID }, p)
	records := append([]management.Record{}, existing...)
	indices := map[string]int{}
	for i, r := range records {
		indices[r.Key] = i
	}
	for _, change := range p.Changes {
		k, ok := change.After.(ReleaseKnowledge)
		if !ok {
			continue
		}
		if strings.Contains(k.ID, "/") || k.Name == "" || len(k.Content) > 200000 {
			p.Issues = append(p.Issues, "无效的知识条目 "+k.ID)
			continue
		}
		saved := cloneKnowledge{ID: k.ID, DatabaseID: id, Name: k.Name, Description: k.Description, Content: k.Content, Published: k.Published, Revision: 1}
		key := id + "/" + k.ID
		i, exists := indices[key]
		if exists {
			var old cloneKnowledge
			if err := json.Unmarshal([]byte(records[i].Data), &old); err != nil {
				return nil, err
			}
			saved.Revision = old.Revision + 1
		}
		raw, err := json.Marshal(saved)
		if err != nil {
			return nil, err
		}
		r := management.Record{Key: key, Data: string(raw)}
		if exists {
			records[i] = r
		} else {
			records = append(records, r)
		}
	}
	return records, nil
}
