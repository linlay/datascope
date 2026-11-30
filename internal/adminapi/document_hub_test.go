package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"datascope-server/internal/management"
)

func TestDocumentHubOwnerDelegation(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	var identity = "owner"
	var anonymous bool
	writes := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "Bearer sso-test" {
			t.Error("unexpected forwarded credentials")
		}
		switch r.URL.Path {
		case "/api/v1/me":
			json.NewEncoder(w).Encode(map[string]any{"anonymous": anonymous, "user": map[string]string{"username": identity, "subject": "sub-1"}})
		case "/api/v1/documents":
			if r.Method == "GET" {
				if r.URL.Query().Get("scope") != "owned" {
					t.Error("wrong list scope")
				}
				w.Write([]byte(`{"items":[{"id":"` + id + `","fileType":"xlsx"},{"id":"` + id + `","fileType":"docx"}]}`))
				return
			}
			writes++
			w.Write([]byte(`{"id":"` + id + `","fileType":"xlsx"}`))
		case "/api/v1/documents/upload":
			writes++
			f, h, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			if h.Filename != "a.xlsx" || r.FormValue("title") != "a" {
				t.Error("invalid multipart")
			}
			w.Write([]byte(`{"id":"` + id + `","fileType":"xlsx"}`))
		case "/api/v1/documents/" + id + "/editor-config":
			if r.Method != "POST" {
				t.Error("wrong editor config method")
			}
			w.Write([]byte(`{"editorConfig":{"mode":"edit"}}`))
		case "/api/v1/documents/" + id + "/versions":
			w.Write([]byte(`{"items":[{"versionNumber":1},{"versionNumber":2}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	t.Setenv("DOCUMENT_HUB_BASE_URL", upstream.URL)
	t.Setenv("DOCUMENT_HUB_PUBLIC_ORIGIN", "https://docs.example")
	t.Setenv("DOCUMENT_HUB_ENABLED", "true")
	hub := newDocumentHub()
	call := func(method, path string, authenticated bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, personalFilesPath+path, strings.NewReader("xlsx bytes"))
		r.AddCookie(&http.Cookie{Name: "platform_session", Value: "private"})
		token := ""
		if authenticated {
			token = "sso-test"
		}
		w := httptest.NewRecorder()
		hub.serve(w, r, management.User{Username: "owner"}, nil, token)
		return w
	}
	if w := call("GET", "", false); w.Code != 403 {
		t.Fatal("missing user token accepted")
	}
	if w := call("GET", "", true); w.Code != 200 || strings.Contains(w.Body.String(), "docx") {
		t.Fatalf("list: %s", w.Body.String())
	}
	for _, method := range []string{"POST", "PUT"} {
		if w := call(method, "?name=a.xlsx", true); w.Code != 201 {
			t.Fatalf("write: %d", w.Code)
		}
	}
	if w := call("GET", "/"+id+"/open", true); w.Code != 200 || !strings.Contains(w.Body.String(), "https://docs.example/documents/"+id) || !strings.Contains(w.Body.String(), `"revision":2`) {
		t.Fatalf("editor: %s", w.Body.String())
	}
	if w := call("POST", "/"+id+"/editor-config", true); w.Code != 200 || !strings.Contains(w.Body.String(), "edit") {
		t.Fatal("editor configuration unavailable")
	}
	identity = "other"
	if w := call("POST", "?name=a.xlsx", true); w.Code != 403 {
		t.Fatal("identity mismatch accepted")
	}
	identity = "owner"
	anonymous = true
	if w := call("POST", "?name=a.xlsx", true); w.Code != 403 {
		t.Fatal("anonymous identity accepted")
	}
	if writes != 2 {
		t.Fatal("unexpected writes", writes)
	}
}
