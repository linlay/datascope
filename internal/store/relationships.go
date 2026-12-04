package store

import (
	"fmt"
	"slices"
	"strings"
)

type ColumnPair struct {
	From string `json:"from" yaml:"from"`
	To   string `json:"to" yaml:"to"`
}
type ForeignKey struct {
	Key    string       `json:"key" yaml:"key"`
	Target string       `json:"target" yaml:"target"`
	Pairs  []ColumnPair `json:"pairs" yaml:"pairs"`
}

func (t *TableSchema) addForeignKey(key, target, from, to string) {
	n := len(t.ForeignKeys)
	if n == 0 || t.ForeignKeys[n-1].Key != key {
		t.ForeignKeys = append(t.ForeignKeys, ForeignKey{Key: key, Target: target})
	}
	fk := &t.ForeignKeys[len(t.ForeignKeys)-1]
	fk.Pairs = append(fk.Pairs, ColumnPair{from, to})
}

type Relationship struct {
	ID          string       `json:"id" yaml:"id"`
	Name        string       `json:"name" yaml:"name"`
	ReverseName string       `json:"reverse_name,omitempty" yaml:"reverseName,omitempty"`
	From        string       `json:"from" yaml:"from"`
	To          string       `json:"to" yaml:"to"`
	Pairs       []ColumnPair `json:"pairs" yaml:"pairs"`
	Cardinality string       `json:"cardinality" yaml:"cardinality"`
	ForeignKey  string       `json:"foreign_key,omitempty" yaml:"foreignKey,omitempty"`
	Enabled     bool         `json:"enabled" yaml:"enabled"`
}

func typeFamily(typ string) string {
	typ = strings.ToUpper(strings.TrimSpace(strings.Split(typ, "(")[0]))
	switch typ {
	case "INT", "INTEGER", "BIGINT", "SMALLINT", "TINYINT", "INT2", "INT4", "INT8", "NUMBER", "NUMERIC", "DECIMAL", "REAL", "FLOAT", "DOUBLE", "DOUBLE PRECISION":
		return "numeric"
	case "CHAR", "NCHAR", "TEXT", "VARCHAR", "VARCHAR2", "NVARCHAR", "NVARCHAR2", "CHARACTER", "CHARACTER VARYING":
		return "text"
	}
	return typ
}
func (r Relationship) Validate(tables []TableSchema) error {
	fields := func(table string) map[string]string {
		m := map[string]string{}
		for _, t := range tables {
			if t.Name == table {
				for _, c := range t.Columns {
					m[c.Name] = c.Type
				}
				break
			}
		}
		return m
	}
	left, right := fields(r.From), fields(r.To)
	if len(r.Pairs) == 0 {
		return fmt.Errorf("请添加字段映射")
	}
	seenFrom, seenTo := map[string]bool{}, map[string]bool{}
	for _, p := range r.Pairs {
		a, ok := left[p.From]
		if !ok {
			return fmt.Errorf("字段未登记：%s.%s", r.From, p.From)
		}
		b, ok := right[p.To]
		if !ok {
			return fmt.Errorf("字段未登记：%s.%s", r.To, p.To)
		}
		if seenFrom[p.From] || seenTo[p.To] {
			return fmt.Errorf("重复的字段映射")
		}
		seenFrom[p.From], seenTo[p.To] = true, true
		if r.ForeignKey == "" && a != "" && b != "" && typeFamily(a) != typeFamily(b) {
			return fmt.Errorf("字段类型不匹配：%s / %s", a, b)
		}
	}
	if r.ForeignKey != "" {
		for _, t := range tables {
			if t.Name == r.From && slices.ContainsFunc(t.ForeignKeys, func(f ForeignKey) bool {
				return f.Key == r.ForeignKey && f.Target == r.To && slices.Equal(f.Pairs, r.Pairs)
			}) {
				return nil
			}
		}
		return fmt.Errorf("外键约束已变更，请复核")
	}
	return nil
}
func (r Relationship) Reverse() Relationship {
	r.From, r.To = r.To, r.From
	if r.ReverseName != "" {
		r.Name, r.ReverseName = r.ReverseName, r.Name
	}
	if r.Cardinality == "many_to_one" {
		r.Cardinality = "one_to_many"
	} else if r.Cardinality == "one_to_many" {
		r.Cardinality = "many_to_one"
	}
	r.Pairs = slices.Clone(r.Pairs)
	for i, p := range r.Pairs {
		r.Pairs[i] = ColumnPair{p.To, p.From}
	}
	return r
}
