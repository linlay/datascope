// Package store provides bounded, audited read-only access to business databases.
package store

import (
	"cmp"
	"context"
	"database/sql"
	"datascope-server/internal/audit"
	"datascope-server/internal/dialect"
	"datascope-server/internal/queryparams"
	"datascope-server/internal/requesttiming"
	"datascope-server/internal/sqlinspect"
	"encoding/base64"
	"errors"
	"fmt"
	dm "gitee.com/chunanyong/dm"
	ora "github.com/sijms/go-ora/v2"
	"net/url"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const (
	DefaultMaxRows        = 200
	HardMaxRows           = 1000
	DefaultQueryTimeout   = 30 * time.Second
	DefaultConnectTimeout = 10 * time.Second
)

// Store is the shared execution facade; engine selects the network SQL adapter.
type Store struct {
	RegisteredSchema []TableSchema
	MaskingKey       []byte
	ImportComments   map[string]map[string]string
	Relationships    []Relationship
	Annotations      map[string]TableAnnotation
	engine           *dialect.Engine
	Audit            *audit.Store
	db               *sql.DB
	path             string
	queryTimeout     time.Duration
}

// Open opens path in read-only mode with query_only enforced on every
// connection. The file must already exist.
func Open(path string, queryTimeout time.Duration) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{
		Scheme:   "file",
		Path:     abs,
		RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=foreign_keys(1)",
	}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("打开 SQLite 数据库 %s 失败: %w", abs, err)
	}
	if queryTimeout <= 0 {
		queryTimeout = DefaultQueryTimeout
	}
	return &Store{db: db, path: abs, queryTimeout: queryTimeout}, nil
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// QueryResult is a bounded result set.
type QueryResult struct {
	EffectiveMaxRows int              `json:"effective_max_rows" yaml:"effectiveMaxRows"`
	LimitSource      string           `json:"limit_source" yaml:"limitSource"`
	LimitingTables   []string         `json:"limiting_tables,omitempty" yaml:"limitingTables,omitempty"`
	Columns          []string         `json:"columns" yaml:"columns"`
	Rows             []map[string]any `json:"rows" yaml:"rows"`
	RowCount         int              `json:"row_count" yaml:"rowCount"`
	Truncated        bool             `json:"truncated" yaml:"truncated"`
}

// Query runs a single read-only statement and returns at most maxRows rows.
// args are bind values (e.g. sql.Named) for trusted, server-built SQL.
func (s *Store) Query(ctx context.Context, rawSQL string, maxRows int, args ...any) (out *QueryResult, err error) {
	requested := maxRows
	if e := s.validateAudit(ctx, rawSQL, false); e != nil {
		return nil, e
	}
	stmt, err := NormalizeReadOnlySQL(rawSQL)
	if err != nil {
		return nil, err
	}
	if maxRows <= 0 {
		maxRows = DefaultMaxRows
	}
	maxRows = min(maxRows, HardMaxRows)
	ctx, cancel := context.WithTimeout(ctx, s.queryTimeout)
	defer cancel()
	if c, e := sqlinspect.Parse(stmt); e != nil {
		return nil, e
	} else if c != nil && c.Kind == "explain" {
		result, e := s.explain(ctx, stmt, maxRows, args...)
		if e == nil {
			result.SetRowLimit(requested)
		}
		return result, e
	}
	stmt, plan, err := s.prepareMaskingContext(ctx, stmt, false)
	if err != nil {
		return nil, err
	}
	result, err := s.read(ctx, maxRows, stmt, args...)
	if err == nil {
		result.SetRowLimit(requested)
	}
	if err == nil {
		err = s.applyMasking(result, plan)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		cause := err
		if cause == nil {
			cause = ctx.Err()
		}
		return nil, OperationError(ctx, "查询执行", s.queryTimeout, cause)
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

// QueryBool runs trusted SQL returning one value and reports whether it is
// non-zero. Used for configured deny_unless checks.
func (s *Store) QueryBool(ctx context.Context, query string, args ...any) (out bool, err error) {
	event, err := s.Audit.Start(ctx, "sql.guard", query)
	if err != nil {
		return false, err
	}
	if event != nil {
		event.ExecutedSQL = query
		event.Binds = args
	}
	defer func() { err = audit.Join(err, s.Audit.Finish(event, err)) }()
	ctx, cancel := context.WithTimeout(ctx, s.queryTimeout)
	defer cancel()
	defer func() { err = OperationError(ctx, "权限前置检查", s.queryTimeout, err) }()
	query, args, err = s.Prepare(query, args...)
	if err != nil {
		return false, err
	}
	if event != nil {
		event.ExecutedSQL = query
		event.Binds = args
	}
	var v int64
	var tx *sql.Tx
	if s.engine != nil {
		tx, err = s.beginReadOnly(ctx)
		if err != nil {
			return false, err
		}
		defer tx.Rollback()
		err = tx.QueryRowContext(ctx, query, args...).Scan(&v)
	} else {
		err = s.db.QueryRowContext(ctx, query, args...).Scan(&v)
	}
	if err != nil {
		return false, err
	}
	return v != 0, nil
}

// RawQuery runs a single read-only query or a whitelisted schema PRAGMA without rewriting. The connection is still read-only. Debug use only.
func (s *Store) RawQuery(ctx context.Context, rawSQL string, maxRows int) (*QueryResult, error) {
	return s.RawQueryWithParameters(ctx, rawSQL, maxRows, nil)
}
func (s *Store) RawQueryWithParameters(ctx context.Context, rawSQL string, maxRows int, parameters map[string]any) (*QueryResult, error) {
	requested := maxRows
	if err := queryparams.Validate(parameters); err != nil {
		return nil, err
	}
	if e := s.validateAudit(ctx, rawSQL, true); e != nil {
		return nil, e
	}
	body, err := NormalizeRawReadOnlySQL(rawSQL)
	if err != nil {
		return nil, err
	}
	if maxRows <= 0 {
		maxRows = DefaultMaxRows
	}
	maxRows = min(maxRows, HardMaxRows)
	ctx, cancel := context.WithTimeout(ctx, s.queryTimeout)
	defer cancel()
	bindSQL := body
	diagnostic, e := sqlinspect.Parse(body)
	if e != nil {
		return nil, e
	}
	if diagnostic != nil {
		if diagnostic.Kind != "explain" {
			return s.InspectMetadata(ctx, rawSQL, diagnostic, nil, requested)
		}
		bindSQL = diagnostic.Query
	}
	args, err := queryparams.Args(bindSQL, parameters)
	if err != nil {
		return nil, err
	}
	if diagnostic != nil {
		result, e := s.explain(ctx, body, maxRows, args...)
		if e == nil {
			result.SetRowLimit(requested)
		}
		return result, e
	}
	body, plan, err := s.prepareMaskingContext(ctx, body, true)
	if err != nil {
		return nil, err
	}
	result, err := s.read(ctx, maxRows, body, args...)
	if err == nil {
		result.SetRowLimit(requested)
	}
	if err == nil {
		err = s.applyMasking(result, plan)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		cause := err
		if cause == nil {
			cause = ctx.Err()
		}
		return nil, OperationError(ctx, "查询执行", s.queryTimeout, cause)
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

// TableNames lists user tables in name order.
func (s *Store) TableNames(ctx context.Context) ([]string, error) {
	if s.engine != nil {
		tables, err := s.remoteTables(ctx)
		if err != nil {
			return nil, err
		}
		names := []string{}
		mapping := map[string]string{}
		for _, t := range tables {
			key := strings.ToLower(t.Name)
			if old, ok := mapping[key]; ok && old != t.Name {
				return nil, fmt.Errorf("schema 中存在大小写冲突的表 %s 与 %s，无法安全配置权限", old, t.Name)
			}
			mapping[key] = t.Name
			names = append(names, t.Name)
		}
		s.engine.Tables = mapping
		return names, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// read executes trusted SQL with bound args. Callers outside this package must
// go through Query.
func (s *Store) read(ctx context.Context, maxRows int, query string, args ...any) (*QueryResult, error) {
	return s.readQuery(ctx, maxRows, query, false, args...)
}

// native is reserved for server-generated browsing SQL with validated identifiers.
func (s *Store) readQuery(ctx context.Context, maxRows int, query string, native bool, args ...any) (out *QueryResult, err error) {
	defer requesttiming.Start(ctx, "query_execute")()
	stage := "查询准备"

	original, rewritten := audit.SQL(ctx)
	if original == "" {
		original = query
	}
	event, err := s.Audit.Start(ctx, "sql.execute", original)
	if err != nil {
		return nil, err
	}
	if event != nil {
		event.RewrittenSQL = rewritten
		event.RowsKind = "returned"
		event.ExecutedSQL = query
		event.Binds = args
	}
	defer func() {
		if event != nil && out != nil {
			event.Rows = out.RowCount
			event.Truncated = out.Truncated
		}
		err = audit.Join(err, s.Audit.Finish(event, err))
	}()
	defer func() { err = OperationError(ctx, stage, s.queryTimeout, err) }()
	if !native {
		query = boundedQuery(query, maxRows)
	}
	var tx *sql.Tx
	var conn *sql.Conn
	if s.engine != nil {
		if !native {
			query, args, err = s.Prepare(query, args...)
			if err != nil {
				return nil, err
			}
		}
		stage = "连接或只读事务获取"
		tx, err = s.beginReadOnly(ctx)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
	} else {
		stage = "连接或只读事务获取"
		conn, err = s.db.Conn(ctx)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
	}
	if event != nil {
		event.ExecutedSQL = query
		event.Binds = args
	}
	stage = "SQL 执行与结果读取"
	var rows *sql.Rows
	if tx != nil {
		rows, err = tx.QueryContext(ctx, query, args...)
	} else {
		rows, err = conn.QueryContext(ctx, query, args...)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	result := &QueryResult{Columns: columns, Rows: []map[string]any{}}
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for i := range values {
		pointers[i] = &values[i]
	}
	for rows.Next() {
		if len(result.Rows) == maxRows {
			result.Truncated = true
			break
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(columns))
		for i, name := range columns {
			value, err := jsonValue(values[i])
			if err != nil {
				return nil, fmt.Errorf("字段 %s: %w", name, err)
			}
			row[name] = value
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result.RowCount = len(result.Rows)
	return result, nil
}

func jsonValue(v any) (any, error) {
	switch x := v.(type) {
	case []byte:
		if utf8.Valid(x) {
			return string(x), nil
		}
		return "base64:" + base64.StdEncoding.EncodeToString(x), nil
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano), nil
	case dm.DmClob:
		return jsonValue(&x)
	case *dm.DmClob:
		if x == nil || !x.Valid {
			return nil, nil
		}
		length, err := x.GetLength()
		if err != nil {
			return nil, err
		}
		if length > 1024*1024 {
			return nil, fmt.Errorf("CLOB 超过单字段 1048576 字符限制")
		}
		return x.ReadString(1, int(length))
	case dm.DmBlob:
		return jsonValue(&x)
	case *dm.DmBlob:
		if x == nil || !x.Valid {
			return nil, nil
		}
		length, err := x.GetLength()
		if err != nil {
			return nil, err
		}
		if length > 1024*1024 {
			return nil, fmt.Errorf("BLOB 超过单字段 1 MiB 限制")
		}
		data := make([]byte, int(length))
		if _, err = x.Read(data); err != nil {
			return nil, err
		}
		return jsonValue(data)
	case ora.Clob:
		if !x.Valid {
			return nil, nil
		}
		return x.String, nil
	case ora.NClob:
		if !x.Valid {
			return nil, nil
		}
		return x.String, nil
	case ora.Blob:
		return jsonValue(x.Data)
	default:
		return x, nil
	}
}

// Table describes one user table.
type Table struct {
	Schema            string `json:"schema,omitempty" yaml:"schema,omitempty"`
	TableName         string `json:"table_name,omitempty" yaml:"tableName,omitempty"`
	DisplayName       string `json:"display_name,omitempty" yaml:"displayName,omitempty"`
	Name              string `json:"name" yaml:"name"`
	Comment           string `json:"comment" yaml:"comment"`
	RowCount          int64  `json:"row_count" yaml:"rowCount"`
	RowCountEstimated bool   `json:"row_count_estimated,omitempty" yaml:"rowCountEstimated,omitempty"`
}

// Tables lists user tables with their Chinese comments and row counts.
func (s *Store) Tables(ctx context.Context) ([]Table, error) {
	defer requesttiming.Start(ctx, "metadata_tables")()
	tables, err := s.sourceTables(ctx)
	if err == nil && s.engine != nil && s.RegisteredSchema != nil {
		tables = []Table{}
		for _, t := range s.RegisteredSchema {
			tables = append(tables, Table{Name: t.Name, Schema: t.Schema, TableName: t.TableName, Comment: t.Comment, RowCountEstimated: true})
		}
	}
	for i := range tables {
		if a, ok := s.Annotations[tables[i].Name]; ok {
			tables[i].DisplayName = a.DisplayName
			if a.Comment != nil {
				tables[i].Comment = *a.Comment
			}
		}
	}
	return tables, err
}

func (s *Store) sourceTables(ctx context.Context) ([]Table, error) {
	if s.engine != nil {
		return s.remoteTables(ctx)
	}
	query := `
		SELECT m.name, COALESCE(c.comment_zh, '')
		FROM sqlite_schema m
		LEFT JOIN schema_comments c ON c.table_name = m.name AND c.column_name = ''
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'
		ORDER BY m.name`
	var hasComments int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name='schema_comments'").Scan(&hasComments); err != nil {
		return nil, err
	}
	if hasComments == 0 {
		query = "SELECT name, '' FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name"
	}
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	var tables []Table
	for rows.Next() {
		var t Table
		if err := rows.Scan(&t.Name, &t.Comment); err != nil {
			rows.Close()
			return nil, err
		}
		tables = append(tables, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range tables {
		// Table names come from sqlite_schema, so quoting them is safe.
		q := fmt.Sprintf("SELECT COUNT(*) FROM %s", quoteIdent(tables[i].Name))
		if err := s.db.QueryRowContext(ctx, q).Scan(&tables[i].RowCount); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

// Column describes one column of a table.
type Column struct {
	Masking     *Masking `json:"masking,omitempty" yaml:"masking,omitempty"`
	DisplayName string   `json:"display_name,omitempty" yaml:"displayName,omitempty"`
	Name        string   `json:"name" yaml:"name"`
	Type        string   `json:"type" yaml:"type"`
	NotNull     bool     `json:"not_null" yaml:"notNull"`
	PrimaryKey  bool     `json:"primary_key" yaml:"primaryKey"`
	Default     *string  `json:"default,omitempty" yaml:"default,omitempty"`
	References  string   `json:"references,omitempty" yaml:"references,omitempty"`
	Comment     string   `json:"comment" yaml:"comment"`
}

// TableSchema is the full description of a table.
type TableSchema struct {
	ForeignKeys []ForeignKey `json:"foreign_keys,omitempty" yaml:"foreignKeys,omitempty"`
	Schema      string       `json:"schema,omitempty" yaml:"schema,omitempty"`
	TableName   string       `json:"table_name,omitempty" yaml:"tableName,omitempty"`
	DisplayName string       `json:"display_name,omitempty" yaml:"displayName,omitempty"`
	Name        string       `json:"name" yaml:"name"`
	Comment     string       `json:"comment" yaml:"comment"`
	Columns     []Column     `json:"columns" yaml:"columns"`
	Indexes     []string     `json:"indexes" yaml:"indexes"`
	DDL         string       `json:"ddl" yaml:"ddl"`
}

var ErrTableNotFound = errors.New("表不存在")

// Describe returns columns, foreign keys, indexes and comments for table.
func (s *Store) Describe(ctx context.Context, table string) (*TableSchema, error) {
	defer requesttiming.Start(ctx, "metadata_describe")()
	out, err := s.sourceDescribe(ctx, table)
	if err == nil {
		s.applySchema(out)
	}
	return out, err
}

func (s *Store) sourceDescribe(ctx context.Context, table string) (*TableSchema, error) {
	if s.engine != nil {
		return s.remoteDescribe(ctx, table)
	}
	out := &TableSchema{Name: table, Columns: []Column{}, Indexes: []string{}}
	err := s.db.QueryRowContext(ctx,
		`SELECT name, sql FROM sqlite_schema WHERE type = 'table' AND name = ? COLLATE NOCASE AND name NOT LIKE 'sqlite_%'`,
		table).Scan(&out.Name, &out.DDL)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrTableNotFound, table)
	}
	if err != nil {
		return nil, err
	}

	// SQLite identifiers are case-insensitive; use the stored spelling for
	// annotations and metadata after resolving a normalized policy table name.
	table = out.Name
	comments := map[string]string{}
	rows, err := s.db.QueryContext(ctx, `SELECT column_name, comment_zh FROM schema_comments WHERE table_name = ?`, table)
	if err != nil {
		var count int
		if check := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_schema WHERE name='schema_comments'").Scan(&count); check != nil || count != 0 {
			return nil, err
		}
		rows, err = s.db.QueryContext(ctx, "SELECT '' AS column_name, '' AS comment_zh WHERE 0")
		if err != nil {
			return nil, err
		}
	}
	for rows.Next() {
		var col, comment string
		if err := rows.Scan(&col, &comment); err != nil {
			rows.Close()
			return nil, err
		}
		comments[col] = comment
	}
	rows.Close()
	out.Comment = comments[""]

	refs := map[string]string{}
	rows, err = s.db.QueryContext(ctx, `SELECT f.id, f."from", f."table", COALESCE(f."to",(SELECT p.name FROM pragma_table_info(f."table") p WHERE p.pk=f.seq+1)) FROM pragma_foreign_key_list(?) f ORDER BY f.id,f.seq`, table)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var from, target string
		var to sql.NullString
		var key string
		if err := rows.Scan(&key, &from, &target, &to); err != nil {
			rows.Close()
			return nil, err
		}
		out.addForeignKey(key, target, from, to.String)
		if to.Valid {
			refs[from] = target + "." + to.String
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `SELECT name, type, "notnull", dflt_value, pk FROM pragma_table_info(?) ORDER BY cid`, table)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var c Column
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&c.Name, &c.Type, &c.NotNull, &dflt, &pk); err != nil {
			rows.Close()
			return nil, err
		}
		if dflt.Valid {
			c.Default = &dflt.String
		}
		c.PrimaryKey = pk > 0
		c.References = refs[c.Name]
		c.Comment = cmp.Or(s.ImportComments[table][c.Name], comments[c.Name])
		out.Columns = append(out.Columns, c)
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type = 'index' AND tbl_name = ? AND sql IS NOT NULL ORDER BY name`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out.Indexes = append(out.Indexes, name)
	}
	return out, rows.Err()
}

func quoteIdent(name string) string {
	out := []byte{'"'}
	for i := 0; i < len(name); i++ {
		if name[i] == '"' {
			out = append(out, '"')
		}
		out = append(out, name[i])
	}
	return string(append(out, '"'))
}
