package platform_test

import (
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"datascope-server/internal/oauth"
)

func enterpriseAccountTestProvider(t *testing.T, username, password string) management.AuthProvider {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var credentials map[string]string
		if json.NewDecoder(r.Body).Decode(&credentials) != nil || credentials["username"] != username || credentials["password"] != password {
			http.Error(w, "denied", 401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"sub": username, "username": username, "employee_id": 10, "active": true})
	}))
	t.Cleanup(srv.Close)
	return management.AuthProvider{ID: "enterprise-test", Name: "Enterprise", Type: "ENTERPRISE_ACCOUNT_API", Enabled: true, AccountURL: srv.URL, SubjectClaim: "sub", UsernameClaim: "username", BusinessIDClaim: "employee_id"}
}
func enterpriseLoginFixture(t *testing.T) (*fixture, *httptest.Server) {
	f, srv := setupWorkbenchProxy(t, "ACCOUNT")
	p := enterpriseAccountTestProvider(t, "E1", "business-password")
	d, err := f.c.Get("default")
	must(t, err)
	d.Authentication = &catalog.Authentication{Type: "local", Source: "DATABASE", Provider: &p, Access: &management.AuthPolicy{ID: "enterprise", Name: "Enterprise", Mode: "ACCOUNT", ProviderID: p.ID, Permissions: []string{"query", "action"}}}
	must(t, f.c.Save(f.ctx, *d))
	return f, srv
}
func TestPublicBusinessLoginInfo(t *testing.T) {
	f, server := enterpriseLoginFixture(t)
	response, err := http.Get(server.URL + "/auth/databases/default/login-info")
	must(t, err)
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	must(t, err)
	if response.StatusCode != 200 || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("login info status/cache: %d %s", response.StatusCode, raw)
	}
	var info struct {
		ID       string `json:"database_id"`
		Name     string `json:"name"`
		Endpoint string `json:"mcp_endpoint"`
		Expires  int    `json:"expires_in"`
	}
	must(t, json.Unmarshal(raw, &info))
	if info.ID != "default" || info.Name == "" || info.Endpoint != f.app.MCPBase+"/default" || info.Expires != 3600 {
		t.Fatalf("invalid public details: %s", raw)
	}
	for _, secret := range []string{"password", "secret_env", "accounts", "provider", "permissions"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("exposed private configuration: %s", secret)
		}
	}
	for _, path := range []string{"missing", "other"} {
		code, _ := request(t, http.DefaultClient, "GET", server.URL+"/auth/databases/"+path+"/login-info", nil)
		if code != 404 {
			t.Fatalf("unknown/disabled database exposed: %d", code)
		}
	}
	d, err := f.c.Get("default")
	must(t, err)
	d.Authentication.Provider = nil
	d.Authentication.Source = "GLOBAL"
	d.Authentication.Access.Mode = "NONE"
	d.Authentication.Access.ProviderID = ""
	must(t, f.c.Save(f.ctx, *d))
	code, _ := request(t, http.DefaultClient, "GET", server.URL+"/auth/databases/default/login-info", nil)
	if code != 400 {
		t.Fatalf("non-account database allowed login: %d", code)
	}
	d, err = f.c.Get("default")
	must(t, err)
	d.MCPEnabled = false
	must(t, f.c.Save(f.ctx, *d))
	code, _ = request(t, http.DefaultClient, "GET", server.URL+"/auth/databases/default/login-info", nil)
	if code != 404 {
		t.Fatalf("disabled database allowed login: %d", code)
	}
}

func TestPublicBusinessTokenLifetimes(t *testing.T) {
	f, server := enterpriseLoginFixture(t)
	v := &oauth.Verifier{Catalog: f.c, Management: f.m, DatabaseID: "default", Issuer: server.URL + "/auth/databases/default", Resource: f.app.MCPBase + "/default"}
	for _, seconds := range []int64{-1, 60, 3600, 86400, 604800, 2592000, 7776000, 31536000, 5400, 0} {
		// -1 represents the legacy request with no lifetime field.
		body := map[string]any{"username": "E1", "password": "business-password"}
		want := seconds
		if seconds == -1 {
			want = 3600
		} else {
			body["expires_in"] = seconds
		}
		before := time.Now().Unix()
		status, raw := request(t, http.DefaultClient, "POST", server.URL+"/auth/databases/default/token", body)
		if status != 200 {
			t.Fatalf("lifetime %d: status %d %s", seconds, status, raw)
		}
		var result struct {
			Token   string `json:"access_token"`
			Expires int64  `json:"expires_in"`
		}
		must(t, json.Unmarshal(raw, &result))
		if result.Expires != want {
			t.Fatalf("lifetime %d returned %d", seconds, result.Expires)
		}
		payload, err := base64.RawURLEncoding.DecodeString(strings.Split(result.Token, ".")[1])
		must(t, err)
		var claims struct {
			Exp       *int64 `json:"exp"`
			Permanent bool   `json:"non_expiring"`
		}
		must(t, json.Unmarshal(payload, &claims))
		info, err := v.Verify(f.ctx, result.Token, nil)
		must(t, err)
		if want == 0 {
			if claims.Exp != nil || !claims.Permanent || !info.Expiration.IsZero() {
				t.Fatal("permanent token has an expiration")
			}
			spaceToken := directoryTestToken(t, f, "default", "E1")
			session := connectMCP(t, f.app.MCPBase+"/spaces/legacy", spaceToken)
			out, err := callMCP(t, session, "list_actions", map[string]any{})
			must(t, err)
			if out.IsError {
				t.Fatalf("permanent token could not call MCP: %+v", out)
			}
			session.Close()
		} else if claims.Exp == nil || claims.Permanent || *claims.Exp < before+want || *claims.Exp > time.Now().Unix()+want || info.Expiration.Unix() != *claims.Exp {
			t.Fatalf("incorrect finite expiry: %s", payload)
		}
	}
}

func TestPublicBusinessTokenRejectsInvalidLifetimes(t *testing.T) {
	_, server := enterpriseLoginFixture(t)
	for _, value := range []any{-1, 1, 59, 31536001, 1.5, "forever", 9223372036854775807} {
		status, _ := request(t, http.DefaultClient, "POST", server.URL+"/auth/databases/default/token", map[string]any{"username": "E1", "password": "business-password", "expires_in": value})
		if status != 400 {
			t.Fatalf("invalid lifetime %v: status %d", value, status)
		}
	}
	status, _ := request(t, http.DefaultClient, "POST", server.URL+"/auth/databases/default/token", map[string]any{"username": "E1", "password": "wrong", "expires_in": 0})
	if status != 401 {
		t.Fatalf("permanent token bypassed password: %d", status)
	}
}

func TestSpaceAuthRejectsRetiredDatabasePassword(t *testing.T) {
	_, srv := setupWorkbenchProxy(t, "ACCOUNT")
	code, _ := request(t, http.DefaultClient, "POST", srv.URL+"/auth/databases/default/token", map[string]string{"username": "E1", "password": "business-password"})
	if code != 400 {
		t.Fatalf("unexpected token exchange status %d", code)
	}
}
