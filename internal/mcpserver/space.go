package mcpserver

import (
	"context"
	"database/sql"
	"datascope-server/internal/audit"
	"datascope-server/internal/catalog"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
	"encoding/json"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type SourceSelection struct {
	SourceID string `json:"source_id,omitempty" jsonschema:"list_sources 返回的数据源 ID，仅一个数据源时可省略"`
}

func (s SourceSelection) selectedSource() string { return s.SourceID }

type spaceSource struct {
	ID          string   `json:"source_id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Tools       []string `json:"tools"`
	account     management.BusinessAccount
}

func spaceToolAllowed(a management.BusinessAccount, d *catalog.Database, tool string) bool {
	permission := "query"
	switch tool {
	case "read_knowledge", "search_knowledge":
		return d.KnowledgeAvailable() && slices.Contains(a.Permissions, "knowledge.read")
	case "invoke_action", "list_actions", "describe_action":
		if !d.WriteEnabled {
			return false
		}
		permission = "action"
	case "update_workbook_cells":
		return slices.Contains(d.Tools, tool) && slices.Contains(a.Permissions, "raw_query") && slices.Contains(a.Permissions, "workbook.write")
	case "raw_query", "customer_scope", "read_workbook_range":
		permission = "raw_query"
	}
	return slices.Contains(d.Tools, tool) && slices.Contains(a.Permissions, permission)
}

// The member endpoint always authenticates an individual. Other subpaths are invalid.
func serveConfiguredSpace(w http.ResponseWriter, r *http.Request, c *catalog.Catalog, opts Options, rest, base string) {
	org, suffix, subpath := strings.Cut(rest, "/")
	profile, id, bound := strings.Cut(suffix, "/")
	var memberID int64
	if bound {
		parsed, err := strconv.ParseInt(id, 10, 64)
		if err != nil || parsed <= 0 || strconv.FormatInt(parsed, 10) != id {
			http.NotFound(w, r)
			return
		}
		memberID = parsed
	}
	oauthMember := profile == "oauth-member" && bound
	if profile == "cutej" && bound && org != "" && !strings.HasPrefix(r.URL.Path, "/.well-known/") {
		w.Header().Set("Cache-Control", "private, no-store")
		fields := strings.Fields(r.Header.Get("Authorization"))
		if len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
			accounts, err := c.Management.CuteJGrants(r.Context(), org, memberID, fields[1])
			if err == nil {
				serveSpaceAccounts(w, r, c, opts, accounts)
				return
			}
			if !errors.Is(err, management.ErrDenied) {
				http.Error(w, "无法读取空间授权", 503)
				return
			}
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="DataScope"`)
		http.Error(w, "空间认证失败", 401)
		return
	}
	if (subpath && profile != "member" && !oauthMember) || org == "" {
		http.NotFound(w, r)
		return
	}
	p, err := c.Management.SpaceAuthentication(r.Context(), org)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "无法读取空间认证配置", 503)
		return
	}

	w.Header().Set("Cache-Control", "private, no-store")
	resource := strings.TrimRight(base, "/") + "/spaces/" + org
	if subpath {
		auth := p.MemberAuthentication()
		p = &auth
		resource += "/" + suffix
		if oauthMember && auth.Mode != "OAUTH" || !oauthMember && bound && auth.Mode != "ACCOUNT" {
			http.NotFound(w, r)
			return
		}
	}
	u, _ := url.Parse(resource)
	metadata := u.Scheme + "://" + u.Host + "/.well-known/oauth-protected-resource" + u.Path
	if strings.HasPrefix(r.URL.Path, "/.well-known/") {
		if oauthMember || p.Mode != "OAUTH" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"resource": resource, "authorization_servers": []string{p.Issuer}, "bearer_methods_supported": []string{"header"}})
		return
	}
	fields := strings.Fields(r.Header.Get("Authorization"))
	var token string
	if len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
		token = fields[1]
	}
	if p.Mode == "TOKEN" && p.HeaderName != "" {
		token = r.Header.Get(p.HeaderName)
	}
	var accounts []management.BusinessAccount
	if oauthMember {
		accounts, err = c.Management.ChatOAuthGrants(r.Context(), org, *p, memberID, token)
	} else if bound {
		accounts, err = c.Management.MemberTokenGrants(r.Context(), org, token, memberID)
	} else {
		accounts, err = c.Management.SpaceConnectorGrants(r.Context(), org, *p, token)
	}
	if errors.Is(err, management.ErrDenied) {
		if p.Mode == "OAUTH" && !oauthMember {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+metadata+`"`)
		} else {
			w.Header().Set("WWW-Authenticate", `Bearer realm="DataScope"`)
		}
		http.Error(w, "空间认证失败", 401)
		return
	}
	if err != nil {
		http.Error(w, "无法读取空间授权", 503)
		return
	}
	serveSpaceAccounts(w, r, c, opts, accounts)
	return
}

func serveSpaceAccounts(w http.ResponseWriter, r *http.Request, c *catalog.Catalog, opts Options, grants []management.BusinessAccount) {
	ctx := r.Context()
	opts.Catalog = c
	opts.Management = c.Management
	opts.Managed = true
	opts.Tools = nil
	opts.spaceSources = map[string]spaceSource{}
	list := []spaceSource{}
	for _, grant := range grants {
		if len(grant.Permissions) == 0 {
			continue
		}
		src := grant.DatabaseID
		d, e := c.GetContext(ctx, src)
		if e != nil || !d.MCPEnabled {
			continue
		}
		a, e := c.CheckSourceIdentity(ctx, d, grant)
		if e != nil {
			continue
		}
		entry := spaceSource{ID: src, Name: d.Name, account: a, Tools: []string{}}
		if d.Description != nil {
			entry.Description = *d.Description
		}
		for _, tool := range catalog.Tools {
			if spaceToolAllowed(a, d, tool) {
				entry.Tools = append(entry.Tools, tool)
				if !slices.Contains(opts.Tools, tool) {
					opts.Tools = append(opts.Tools, tool)
				}
			}
		}
		opts.spaceSources[src] = entry
		list = append(list, entry)
	}
	server := New(nil, opts)
	mcp.AddTool(server, &mcp.Tool{Name: "list_sources", Description: "列出空间内已授权且已发布的数据源及其工具。", Annotations: readOnly("数据源")}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return nil, map[string]any{"sources": list}, nil
	})
	for _, src := range list {
		selected := opts
		selected.DatabaseID = src.ID
		h := handlers{opts: selected}
		var cursor string
		for {
			result, e := h.viewResources(guard.WithBusiness(ctx, src.account), "resources/list", &mcp.ListResourcesRequest{Params: &mcp.ListResourcesParams{Cursor: cursor}})
			if e != nil {
				http.Error(w, "无法读取空间资源", 500)
				return
			}
			page := result.(*mcp.ListResourcesResult)
			for _, resource := range page.Resources {
				server.AddResource(resource, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
					out, err := h.viewResources(guard.WithBusiness(ctx, src.account), "resources/read", req)
					if err != nil {
						return nil, err
					}
					return out.(*mcp.ReadResourceResult), nil
				})
			}
			cursor = page.NextCursor
			if cursor == "" {
				break
			}
		}
	}
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true}).ServeHTTP(w, r)
}
func registerBusinessTool[I interface{ selectedSource() string }, O any](server *mcp.Server, h handlers, tool *mcp.Tool, run func(handlers, context.Context, *mcp.CallToolRequest, I) (*mcp.CallToolResult, O, error)) {
	if h.opts.spaceSources == nil {
		mcp.AddTool(server, tool, func(ctx context.Context, r *mcp.CallToolRequest, in I) (*mcp.CallToolResult, O, error) {
			if src := in.selectedSource(); src != "" && src != h.opts.DatabaseID {
				var zero O
				return nil, zero, management.ErrDenied
			}
			return run(h, ctx, r, in)
		})
		return
	}
	mcp.AddTool(server, tool, func(ctx context.Context, r *mcp.CallToolRequest, in I) (*mcp.CallToolResult, O, error) {
		source := in.selectedSource()
		var value O
		if source == "" && len(h.opts.spaceSources) == 1 {
			for id := range h.opts.spaceSources {
				source = id
			}
		}
		src, ok := h.opts.spaceSources[source]
		if !ok || !slices.Contains(src.Tools, tool.Name) {
			return nil, value, management.ErrDenied
		}
		selected := h
		selected.opts.DatabaseID = src.ID
		audit.UpdateRequest(ctx, src.ID, 0)
		audit.SetRequestBusinessIdentity(ctx, src.account.ID, src.account.BusinessUserID, src.account.Username, src.account.Subject().Username)
		ctx = guard.WithBusiness(ctx, src.account)
		ctx = audit.With(ctx, audit.Metadata{RequestID: audit.From(ctx).RequestID, Source: "space-mcp", DatabaseID: src.ID, SubjectID: src.account.BusinessUserID, SubjectUsername: src.account.Subject().Username, Tool: tool.Name})
		var result *mcp.CallToolResult
		_, err := sourceMiddleware(h.opts.Catalog, src.ID)(func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
			var err error
			result, value, err = run(selected, ctx, r, in)
			return result, err
		})(ctx, "tools/call", r)
		return result, value, err
	})
}
