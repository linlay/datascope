package oauth

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicLoginPaths(t *testing.T) {
	for _, tc := range []struct {
		name, issuer, database, path string
	}{
		{"root", "https://example.com", "", "/oauth/authorize"},
		{"prefix", "https://example.com/datascope/", "", "/datascope/oauth/authorize"},
		{"database", "https://example.com/auth/databases/db1", "db1", "/auth/databases/db1/oauth/authorize"},
		{"prefixed database", "https://example.com/datascope/auth/databases/db1", "db1", "/datascope/auth/databases/db1/oauth/authorize"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{cfg: Config{Issuer: tc.issuer, AccountDatabase: tc.database}}
			if got := s.loginPath(); got != tc.path {
				t.Fatalf("login path = %q, want %q", got, tc.path)
			}
			// Simulate the request after the proxy and realm router strip prefixes.
			r := httptest.NewRequest("GET", "/oauth/authorize?client_id=test", nil)
			w := httptest.NewRecorder()
			s.renderLogin(w, r, "test-nonce", grant{Redirect: "https://client.example/callback"}, "", "", 200)
			if !strings.Contains(w.Body.String(), `action="`+tc.path+`"`) {
				t.Fatalf("form lost public path: %s", w.Body.String())
			}
			w = httptest.NewRecorder()
			s.loginProblem(w, r, "expired")
			if !strings.Contains(w.Body.String(), `href="`+tc.path+`?client_id=test"`) {
				t.Fatalf("retry link lost public path: %s", w.Body.String())
			}
		})
	}
}
