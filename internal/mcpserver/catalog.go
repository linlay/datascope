package mcpserver

import (
	"context"
	"datascope-server/internal/audit"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"datascope-server/internal/requesttiming"
	"datascope-server/internal/service"
	"datascope-server/internal/store"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// ManagedHTTPHandler resolves current configuration on every request. Stateless
// sessions ensure a previously connected client cannot retain revoked tools.
// Identity verification follows each database's configured account realm.
func ManagedHTTPHandler(c *catalog.Catalog, identity *store.Store, opts Options, mode, issuer, resource, path string) (http.Handler, error) {
	// Validate authentication configuration at startup using the existing handler.
	if _, err := HTTPHandler(nil, identity, mode, issuer, resource, path, true); err != nil {
		return nil, err
	}
	const metadataRoot = "/.well-known/oauth-protected-resource"
	resourceURL, err := url.Parse(resource)
	if err != nil {
		return nil, err
	}
	publicMeta := metadataRoot + strings.TrimRight(resourceURL.Path, "/")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Stateless HTTP requests share no configuration snapshots. Long-lived
		// stdio transports keep resolving their live configuration on each call.
		r = r.WithContext(management.WithRequestSnapshot(r.Context()))
		if c.Management != nil {
			spacePrefix := strings.TrimRight(path, "/") + "/spaces/"
			if rest, ok := strings.CutPrefix(r.URL.Path, spacePrefix); ok {
				if serveConfiguredSpace(w, r, c, opts, rest, resource) {
					return
				}
				if strings.Contains(rest, "/") {
					serveSpaceProfile(w, r, c, opts, rest, resource, issuer)
				} else {
					serveSpace(w, r, c, opts, rest)
				}
				return
			}
			for _, prefix := range []string{metadataRoot + spacePrefix, publicMeta + "/spaces/"} {
				if rest, ok := strings.CutPrefix(r.URL.Path, prefix); ok {
					if r.Method != "GET" {
						http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
						return
					}
					if serveConfiguredSpace(w, r, c, opts, rest, resource) {
						return
					}
					serveSpaceProfile(w, r, c, opts, rest, resource, issuer)
					return
				}
			}
		}
		if r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"status":"ok"}`))
			return
		}
		segment := ""
		prefix := strings.TrimRight(path, "/") + "/"
		metaPrefix := metadataRoot + prefix
		switch {
		case r.URL.Path == path:
		case strings.HasPrefix(r.URL.Path, prefix):
			segment = strings.TrimPrefix(r.URL.Path, prefix)
		case r.URL.Path == metadataRoot || r.URL.Path == metadataRoot+path:
		case strings.HasPrefix(r.URL.Path, metaPrefix) && !strings.Contains(strings.TrimPrefix(r.URL.Path, metaPrefix), "/"):
			segment = strings.TrimPrefix(r.URL.Path, metaPrefix)
		case r.URL.Path == publicMeta:
		case resourceURL.Path != "" && strings.HasPrefix(r.URL.Path, publicMeta+"/"):
			segment = strings.TrimPrefix(r.URL.Path, publicMeta+"/")
		default:
			http.NotFound(w, r)
			return
		}
		var d *catalog.Database
		var err error
		routeDone := requesttiming.Start(r.Context(), "route_lookup")
		if segment == "" {
			d, err = c.GetContext(r.Context(), "default")
		} else {
			d, err = c.ByMCPPathContext(r.Context(), segment)
		}
		routeDone()
		if err != nil {
			http.Error(w, "数据库不存在", 404)
			return
		}
		audit.UpdateRequest(r.Context(), d.ID, 0)
		if !d.MCPEnabled {
			http.Error(w, "该数据库未开启 MCP", 403)
			return
		}
		selected := opts
		selected.Catalog = c
		selected.IdentityStore = identity
		selected.Tools = d.Tools
		selected.DatabaseID = d.ID
		selected.DatabaseDriver = d.Driver
		selected.Managed = true
		endpoint := path
		if segment != "" {
			endpoint = prefix + segment
		}
		// Discovery, authorization resource and token audience identify the exact
		// endpoint. Build from the pinned public URL, never the request Host.
		endpointResource := resource
		if segment != "" {
			endpointResource = strings.TrimRight(resource, "/") + "/" + segment
		}
		endpointIssuer := issuer
		authMode := mode
		var selectedAuth *management.ResolvedAuth
		if c.Management != nil {
			resolved, e := c.Management.ResolveAuth(r.Context(), "DATABASE", d.ID)
			if e != nil {
				http.Error(w, "认证配置不可用", 503)
				return
			}
			selectedAuth = &resolved
			if resolved.Local() {
				http.NotFound(w, r)
				return
			}
			authMode = "none"
		}
		selected.AuthMode = authMode
		// Open a query service only for tool calls. Knowledge tools and protocol
		// discovery do not depend on query policies or a live data connection.
		buildDone := requesttiming.Start(r.Context(), "handler_build")
		h, err := HTTPHandlerWithManagement(ManagedServer(c, d.ID, nil, selected), identity, authMode, endpointIssuer, endpointResource, endpoint, true, opts.Management, d.ID, c)
		buildDone()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if selectedAuth != nil && selectedAuth.Provider.Type != "DEMO_OAUTH" {
			h = policyAuthentication(h, c, d, *selectedAuth, endpointResource, issuer, endpoint)
		}

		h.ServeHTTP(w, r)
	})
	return timingHandler(audit.HTTPHandler(c.Audit, "database-mcp", handler)), nil
}

// ManagedServer applies the same live catalog rules to long-lived transports
// such as stdio. Request-local services avoid races between concurrent calls.
func ManagedServer(c *catalog.Catalog, id string, svc *service.QueryService, opts Options) *mcp.Server {
	opts.Managed = true
	opts.Catalog = c
	opts.DatabaseID = id
	opts.Tools = catalog.Tools
	server := New(svc, opts)
	server.AddReceivingMiddleware(sourceMiddleware(c, id))
	return server
}
func sourceMiddleware(c *catalog.Catalog, id string) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			requesttiming.Method(ctx, method)
			getDone := requesttiming.Start(ctx, "middleware_get")
			d, err := c.GetContext(ctx, id)
			getDone()
			if err != nil {
				return nil, err
			}
			if !d.MCPEnabled {
				return nil, fmt.Errorf("该数据库未开启 MCP")
			}
			enabled := func(name string) bool {
				if name == "search_knowledge" || name == "read_knowledge" {
					return d.KnowledgeAvailable()
				}
				return slices.Contains(d.Tools, name)
			}
			switch method {
			case "tools/list":
				res, err := next(ctx, method, req)
				if err != nil {
					return nil, err
				}
				list := res.(*mcp.ListToolsResult)
				allowed := []*mcp.Tool{}
				for _, tool := range list.Tools {
					if enabled(tool.Name) {
						allowed = append(allowed, tool)
					}
				}
				list.Tools = allowed
				return list, nil
			case "tools/call":
				call := req.(*mcp.CallToolRequest)
				requesttiming.Tool(ctx, call.Params.Name)
				if !enabled(call.Params.Name) {
					return nil, fmt.Errorf("该数据库未开启接口 %s", call.Params.Name)
				}
				// Knowledge reads use configuration only, independently of SQL access.
				if call.Params.Name == "search_knowledge" || call.Params.Name == "read_knowledge" {
					return next(ctx, method, req)
				}
				meta := audit.From(ctx)
				meta.DatabaseID, meta.PolicyVersion = d.ID, d.Revision
				ctx = audit.With(ctx, meta)
				auditor := c.Audit
				if c.Management != nil {
					auditor = c.Management.AuditFor(d.ID)
				}
				event, _ := auditor.Start(ctx, "query.initialize", "")
				initializeDone := requesttiming.Start(ctx, "query_initialize")
				var current *service.QueryService
				var release func()
				var hit bool
				if call.Params.Name == "query" || call.Params.Name == "raw_query" || call.Params.Name == "list_tables" || call.Params.Name == "describe_table" {
					current, release, hit, err = c.AcquireQuery(ctx, d)
				} else {
					current, err = c.Open(ctx, d)
					if err == nil {
						release = func() { current.Store.Close() }
					}
				}
				initializeDone()
				requesttiming.QueryCache(ctx, hit)
				if event != nil {
					event.Detail = map[string]any{"cache_hit": hit}
				}
				_ = auditor.Finish(event, err)
				if err != nil {
					return nil, err
				}
				defer func() {
					defer requesttiming.Start(ctx, "query_release")()
					release()
				}()
				ctx = context.WithValue(ctx, serviceContextKey{}, current)
			}
			return next(ctx, method, req)
		}
	}
}

type serviceContextKey struct{}
type businessContextKey struct{}

func (h handlers) current(ctx context.Context) handlers {
	if svc, ok := ctx.Value(serviceContextKey{}).(*service.QueryService); ok {
		h.svc = svc
	}
	return h
}
