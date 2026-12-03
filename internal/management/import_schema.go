package management

import (
	"context"
	"encoding/json"
	"strings"
)

// ImportTable keeps source names independent of the SQL projection.
type ImportTable struct {
	Source  string         `json:"source"`
	Name    string         `json:"name"`
	Columns []ImportColumn `json:"columns"`
}

type ImportColumn struct {
	Source  string `json:"source"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Comment string `json:"comment,omitempty"`
}

type ImportComments map[string]map[string]string

func (comments ImportComments) add(schema []ImportTable) {
	for _, table := range schema {
		for _, col := range table.Columns {
			if value := strings.TrimSpace(col.Comment); value != "" {
				if comments[table.Name] == nil {
					comments[table.Name] = map[string]string{}
				}
				comments[table.Name][col.Name] = value
			}
		}
	}
}

func NewWorkbookComments(ctx context.Context) ImportComments {
	reg, _ := ctx.Value(registrationKey{}).(Registration)
	comments := ImportComments{}
	for _, book := range reg.Workbooks {
		comments.add(book.Schema)
	}
	return comments
}

func (s *Store) WorkbookComments(ctx context.Context, source string) (ImportComments, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT IMPORT_SCHEMA_ FROM SOURCE_WORKBOOK WHERE SOURCE_=?`, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	comments := ImportComments{}
	for rows.Next() {
		var mapping []byte
		if err := rows.Scan(&mapping); err != nil {
			return nil, err
		}
		var schema []ImportTable
		if err := json.Unmarshal(mapping, &schema); err != nil {
			return nil, err
		}
		comments.add(schema)
	}
	return comments, rows.Err()
}

type importSchemaKey struct{}

func WithImportSchema(ctx context.Context, schema []ImportTable) context.Context {
	return context.WithValue(ctx, importSchemaKey{}, schema)
}

func ImportSchema(ctx context.Context) []ImportTable {
	schema, _ := ctx.Value(importSchemaKey{}).([]ImportTable)
	return schema
}
