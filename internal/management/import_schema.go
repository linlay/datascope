package management

import "context"

// ImportTable keeps source names independent of the SQL projection.
type ImportTable struct {
	Source  string         `json:"source"`
	Name    string         `json:"name"`
	Columns []ImportColumn `json:"columns"`
}

type ImportColumn struct {
	Source string `json:"source"`
	Name   string `json:"name"`
	Type   string `json:"type"`
}

type importSchemaKey struct{}

func WithImportSchema(ctx context.Context, schema []ImportTable) context.Context {
	return context.WithValue(ctx, importSchemaKey{}, schema)
}

func ImportSchema(ctx context.Context) []ImportTable {
	schema, _ := ctx.Value(importSchemaKey{}).([]ImportTable)
	return schema
}
