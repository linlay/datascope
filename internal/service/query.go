// Package service wires the rewriter to the database: resolve the trusted
// user, rewrite the statement, check configured guards, execute with binds.
package service

import (
	"context"
	"database/sql"
	"datascope-server/internal/identity"
	"fmt"
	"slices"
	"strings"
	"time"

	"datascope-server/internal/audit"
	"datascope-server/internal/management"
	"datascope-server/internal/queryparams"
	"datascope-server/internal/rewrite"
	"datascope-server/internal/sqlinspect"
	"datascope-server/internal/store"
)

// QueryService executes AI-generated SQL only after permission rewriting.
type QueryService struct {
	Management    *management.Store
	Audit         *audit.Store
	DatabaseID    string
	PolicyVersion int
	Store         *store.Store
	Rewriter      *rewrite.Rewriter
	// AsOf is the reference time for grant expiry, bound as ${asOf}. Fixed by
	// default so the permission fixtures are reproducible.
	AsOf time.Time
}

// New builds a QueryService. It fails if the rewrite config does not cover
// exactly the database's tables.
func New(ctx context.Context, st *store.Store, cfg *rewrite.Config, asOf time.Time) (*QueryService, error) {
	var names []string
	if st.Driver() != "sqlite" && st.RegisteredSchema != nil {
		for _, t := range st.RegisteredSchema {
			names = append(names, t.Name)
		}
	} else {
		var err error
		names, err = st.TableNames(ctx)
		if err != nil {
			return nil, err
		}
	}
	for _, pol := range cfg.Tables {
		if st.Driver() != "sqlite" {
			if pol.CompiledSQL != "" {
				if err := st.ValidatePortable(pol.CompiledSQL, pol.Params); err != nil {
					return nil, fmt.Errorf("表 %s 策略不兼容: %w", pol.Table, err)
				}
			}
			if pol.CompiledGuard != "" {
				if err := st.ValidatePortable(rewrite.GuardQuery(pol.CompiledGuard), pol.GuardParams); err != nil {
					return nil, fmt.Errorf("表 %s 前置检查不兼容: %w", pol.Table, err)
				}
			}
		}
		if len(pol.Columns) == 0 {
			continue
		}
		columns, err := st.ValidationColumns(ctx, pol.Table)
		if err != nil {
			return nil, err
		}
		known := map[string]bool{}
		for _, name := range columns {
			key := name
			if st.Driver() == "sqlite" {
				key = strings.ToLower(key)
			}
			known[key] = true
		}
		for _, c := range pol.Columns {
			key := c
			if st.Driver() == "sqlite" {
				key = strings.ToLower(key)
			}
			if !known[key] {
				return nil, fmt.Errorf("表 %s 没有字段 %s", pol.Table, c)
			}
		}
	}
	rw, err := rewrite.New(cfg, names)
	if err != nil {
		return nil, err
	}
	rw.DefaultSchema = st.DefaultSchema()
	rw.AllowQualified = st.Driver() != "sqlite"
	if st.Driver() != "sqlite" {
		rw.Columns = map[string][]string{}
		for _, t := range st.RegisteredSchema {
			p, ok := cfg.Lookup(t.Name)
			if !ok {
				continue
			}
			cols := []string{}
			for _, col := range t.Columns {
				if p.Columns == nil || slices.Contains(p.Columns, col.Name) {
					cols = append(cols, col.Name)
				}
			}
			rw.Columns[strings.ToLower(t.Name)] = cols
		}
	}
	return &QueryService{Store: st, Rewriter: rw, AsOf: asOf}, nil
}

// Config returns the rewrite configuration in use.
func (s *QueryService) Config() *rewrite.Config { return s.Rewriter.Config() }

// Bindings returns the trusted values for every template variable.
func (s *QueryService) Bindings(subject identity.Subject) map[string]any {
	var asOf any = s.AsOf.UTC().Format("2006-01-02T15:04:05Z")
	if s.Store.Driver() != "sqlite" {
		asOf = s.AsOf.UTC()
	}
	return map[string]any{
		rewrite.VarUserID: subject.Value(),
		rewrite.VarAsOf:   asOf,
	}
}

func namedArgs(values map[string]any, names []string) []any {
	args := make([]any, 0, len(names))
	for _, name := range names {
		args = append(args, sql.Named(name, values[name]))
	}
	return args
}

// Rewritten is a rewritten statement plus the bind values for one user.
type Rewritten struct {
	diagnostic  *sqlinspect.Command
	OriginalSQL string           `json:"-"`
	Subject     identity.Subject `json:"-"`
	*rewrite.Result
	Binds map[string]any `json:"binds"`
	args  []any
}

// Rewrite rewrites sql for userID and evaluates the configured deny_unless
// guards of every referenced table. It does not execute the statement.
func (s *QueryService) Rewrite(ctx context.Context, query string, userID int64) (*Rewritten, error) {
	return s.RewriteWithParameters(ctx, query, userID, nil)
}
func (s *QueryService) RewriteWithParameters(ctx context.Context, query string, userID int64, parameters map[string]any) (*Rewritten, error) {
	return s.RewriteForSubject(ctx, query, identity.Resolve(userID, ""), parameters)
}
func (s *QueryService) RewriteForSubject(ctx context.Context, query string, subject identity.Subject, parameters map[string]any) (out *Rewritten, err error) {
	if err := queryparams.Validate(parameters); err != nil {
		return nil, err
	}
	m := audit.From(ctx)
	m.DatabaseID = s.DatabaseID
	m.SubjectID, m.SubjectUsername = subject.Number, subject.Username
	m.PolicyVersion = s.PolicyVersion
	ctx = audit.With(ctx, m)
	event, err := s.Audit.Start(ctx, "sql.rewrite", query)
	if err != nil {
		return nil, err
	}
	defer func() {
		if event != nil && out != nil {
			event.RewrittenSQL = out.RewrittenSQL
			event.Binds = out.Binds
		}
		err = audit.Join(err, s.Audit.Finish(event, err))
	}()
	names := []string{}
	for name := range parameters {
		names = append(names, name)
	}
	inner := query
	diagnostic, e := sqlinspect.Parse(query)
	if e != nil {
		return nil, e
	}
	if diagnostic != nil {
		if diagnostic.Kind != "explain" {
			if diagnostic.Kind != "tables" {
				name := diagnostic.Table
				if s.Store.Driver() != "sqlite" && !strings.Contains(name, ".") {
					name = s.Store.DefaultSchema() + "." + name
				}
				pol, ok := s.Config().Lookup(name)
				if !ok || (pol.Enabled != nil && !*pol.Enabled) {
					return nil, &rewrite.DeniedError{Reason: "表不可访问"}
				}
			}
			return &Rewritten{Subject: subject, OriginalSQL: query, Result: &rewrite.Result{RewrittenSQL: query}, diagnostic: diagnostic}, nil
		}
		inner = diagnostic.Query
	}
	res, err := s.Rewriter.RewriteWithParameters(inner, names)
	if err != nil {
		return nil, err
	}
	if err := s.Store.ValidatePortable(res.RewrittenSQL, res.Params); err != nil {
		return nil, err
	}
	if event != nil {
		event.RewrittenSQL = res.RewrittenSQL
	}
	values := s.Bindings(subject)
	for name, value := range parameters {
		values[name] = value
	}
	for _, g := range res.Guards {
		ok, err := s.Store.QueryBool(ctx, rewrite.GuardQuery(g.SQL), namedArgs(values, g.Params)...)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, &rewrite.DeniedError{Reason: "无权查询表 " + g.Table + "（" + g.Message + "）"}
		}
	}
	binds := make(map[string]any, len(res.Params))
	for _, name := range res.Params {
		binds[name] = values[name]
	}
	if diagnostic != nil {
		res.RewrittenSQL = diagnostic.Prefix + res.RewrittenSQL
	}
	return &Rewritten{Subject: subject, OriginalSQL: query, Result: res, Binds: binds, args: namedArgs(values, res.Params)}, nil
}

// Result is a rewritten statement plus its rows.
type Result struct {
	*Rewritten
	*store.QueryResult
}

// Query rewrites sql for userID and runs the rewritten statement.
func (s *QueryService) Query(ctx context.Context, query string, userID int64, maxRows int) (*Result, error) {
	return s.QueryWithParameters(ctx, query, userID, maxRows, nil)
}

// Execute runs an already rewritten statement with its binds.
func (s *QueryService) Execute(ctx context.Context, r *Rewritten, maxRows int) (*store.QueryResult, error) {
	requested := maxRows
	if maxRows <= 0 {
		maxRows = store.DefaultMaxRows
	}
	for _, name := range r.TableNames() {
		if pol, ok := s.Config().Lookup(name); ok && pol.MaxRows > 0 {
			maxRows = min(maxRows, pol.MaxRows)
		}
	}
	m := audit.From(ctx)
	m.DatabaseID = s.DatabaseID
	m.SubjectID, m.SubjectUsername = r.Subject.Number, r.Subject.Username
	m.PolicyVersion = s.PolicyVersion
	ctx = audit.With(ctx, m)
	ctx = audit.WithSQL(ctx, r.OriginalSQL, r.RewrittenSQL)
	if r.diagnostic != nil {
		visible := map[string][]string{}
		for _, pol := range s.Config().Tables {
			if pol.Enabled == nil || *pol.Enabled {
				visible[strings.ToLower(pol.Table)] = pol.Columns
			}
		}
		return s.Store.InspectMetadata(ctx, r.OriginalSQL, r.diagnostic, visible, requested)
	}
	result, err := s.Store.Query(ctx, r.RewrittenSQL, maxRows, r.args...)
	if err == nil {
		result.SetRowLimit(requested)
		if maxRows < result.EffectiveMaxRows {
			result.EffectiveMaxRows, result.LimitSource = maxRows, "table_policy"
			for _, name := range r.TableNames() {
				if pol, ok := s.Config().Lookup(name); ok && pol.MaxRows == maxRows {
					result.LimitingTables = append(result.LimitingTables, name)
				}
			}
		}
	}
	return result, err
}

// QueryWithParameters executes direct SELECT with explicit bound values.
func (s *QueryService) QueryWithParameters(ctx context.Context, query string, userID int64, maxRows int, parameters map[string]any) (*Result, error) {
	return s.QueryForSubject(ctx, query, identity.Resolve(userID, ""), maxRows, parameters)
}
func (s *QueryService) QueryForSubject(ctx context.Context, query string, subject identity.Subject, maxRows int, parameters map[string]any) (*Result, error) {
	m := audit.From(ctx)
	m.SubjectID, m.SubjectUsername = subject.Number, subject.Username
	m.DatabaseID = s.DatabaseID
	m.PolicyVersion = s.PolicyVersion
	ctx = audit.With(ctx, m)
	r, e := s.RewriteForSubject(ctx, query, subject, parameters)
	if e != nil {
		return nil, e
	}
	rows, e := s.Execute(ctx, r, maxRows)
	if e != nil {
		return nil, e
	}
	return &Result{Rewritten: r, QueryResult: rows}, nil
}
