package platform

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMountPublicPaths(t *testing.T) {
	if MCPRoute("/ds/custom") != "/custom" || MCPRoute("/custom") != "/custom" {
		t.Fatal("unexpected custom MCP route")
	}
	const base = "https://example.test/datascope"
	issuer := Issuer(base)
	resource := MCPURL(base+"/mcp", "/mcp")
	if issuer != base+"/ds" || resource != issuer+"/mcp" ||
		Issuer(issuer) != issuer || MCPURL(resource, "/mcp") != resource {
		t.Fatal(issuer, resource)
	}
	handler := Mount(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Route", r.URL.RequestURI())
	}), issuer, resource)
	for public, internal := range map[string]string{
		"/ds/api/auth/me":                "/api/auth/me",
		"/ds/actions/confirm?token=test": "/actions/confirm?token=test",
		"/ds/healthz":                    "/healthz",
		"/ds/mcp/spaces/a":               "/mcp/spaces/a",
		"/ds/oauth/token":                "/oauth/token",
		"/ds/auth/databases/db/token":    "/auth/databases/db/token",
		"/.well-known/oauth-authorization-server/datascope/ds":      "/.well-known/oauth-authorization-server",
		"/.well-known/oauth-protected-resource/datascope/ds/mcp/db": "/.well-known/oauth-protected-resource/datascope/ds/mcp/db",
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", public, nil))
		if got := w.Header().Get("Route"); got != internal {
			t.Errorf("%s routed to %q, want %q", public, got, internal)
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/auth/me", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("old route returned %d", w.Code)
	}
}
