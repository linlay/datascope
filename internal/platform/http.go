package platform

import (
	"net/http"
	"net/url"
	"strings"
)

const APIPrefix = "/ds"

// Issuer preserves any outer deployment path supplied by the reverse proxy.
func Issuer(base string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, APIPrefix) {
		return base
	}
	return base + APIPrefix
}

// MCPRoute accepts both legacy and prefixed MCP_PATH values.
func MCPRoute(path string) string {
	if strings.HasPrefix(path, APIPrefix+"/") {
		return strings.TrimPrefix(path, APIPrefix)
	}
	return path
}

// MCPURL upgrades existing endpoint settings while preserving the deployment path.
func MCPURL(raw, route string) string {
	raw = strings.TrimRight(raw, "/")
	if base, ok := strings.CutSuffix(raw, route); ok {
		return Issuer(base) + route
	}
	return raw
}

// Mount keeps internal routes relative. OAuth discovery also uses the standard
// root-level well-known URLs with the public issuer or resource path appended.
func Mount(handler http.Handler, issuer, resource string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(APIPrefix+"/", http.StripPrefix(APIPrefix, handler))
	if u, err := url.Parse(issuer); err == nil && u.Path != "" {
		const discovery = "/.well-known/oauth-authorization-server"
		mux.HandleFunc("GET "+discovery+u.EscapedPath(), func(w http.ResponseWriter, r *http.Request) {
			r.URL.Path, r.URL.RawPath = discovery, ""
			handler.ServeHTTP(w, r)
		})
	}
	if u, err := url.Parse(resource); err == nil && u.Path != "" {
		path := "/.well-known/oauth-protected-resource" + u.EscapedPath()
		mux.Handle(path, handler)
		mux.Handle(path+"/", handler)
	}
	return mux
}
