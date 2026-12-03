package adminapi

import (
	"datascope-server/internal/management"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestXiaojunUsesSessionIdentityAndFixedDestination(t *testing.T) {
	store, err := management.Open(filepath.Join(t.TempDir(), "management.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/api/design/connector-packages" || r.Header.Get("Authorization") != "Bearer session-jwt" || r.Header.Get("Cookie") != "" || string(body) != "multipart payload" || r.Header.Get("Content-Type") != "multipart/form-data; boundary=boundary" {
			t.Errorf("unexpected forwarded package request")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		io.WriteString(w, `{"code":0,"data":{"packageId":"p"}}`)
	}))
	defer upstream.Close()
	t.Setenv("XIAOJUN_CHAT_URL", "https://chat.example/new")
	t.Setenv("XIAOJUN_API_BASE_URL", upstream.URL+"/api/design")
	for _, tc := range []struct {
		method, path, token string
		status              int
	}{
		{"GET", "config", "session-jwt", 200}, {"GET", "config", "", 403},
		{"POST", "connector-packages", "session-jwt", 201}, {"DELETE", "connectors/datascope-test", "session-jwt", 404},
	} {
		r := httptest.NewRequest(tc.method, xiaojunPrefix+tc.path, strings.NewReader("multipart payload"))
		r.Header.Set("Authorization", "Bearer browser-value")
		r.Header.Set("Cookie", "platform_session=private")
		r.Header.Set("X-DataScope-Client", "xiaojun")
		r.Header.Set("Content-Type", "multipart/form-data; boundary=boundary")
		w := httptest.NewRecorder()
		xiaojun(w, r, tc.token, store, false)
		if w.Code != tc.status {
			t.Errorf("%s: got %d, want %d", tc.path, w.Code, tc.status)
		}
	}
	if calls != 1 {
		t.Fatalf("unexpected upstream calls: %d", calls)
	}
}

func TestXiaojunChatSettings(t *testing.T) {
	db := filepath.Join(t.TempDir(), "management.db")
	open := func() *management.Store {
		s, err := management.Open(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	store := open()
	defer func() { store.Close() }()
	t.Setenv("XIAOJUN_CHAT_URL", "https://old.example/chat")
	call := func(method, path, chat, token string, admin bool, status int) string {
		t.Helper()
		payload, _ := json.Marshal(xiaojunConfig{ChatURL: chat})
		req := httptest.NewRequest(method, xiaojunPrefix+path, strings.NewReader(string(payload)))
		res := httptest.NewRecorder()
		xiaojun(res, req, token, store, admin)
		if res.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, res.Code, res.Body)
		}
		var result xiaojunConfig
		if status == 200 {
			if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
		}
		return result.ChatURL
	}
	if got := call("GET", "settings", "", "", true, 200); got != "https://old.example/chat" {
		t.Fatal(got)
	}
	const chat = "https://ai.example/app/#/new"
	call("PUT", "settings", chat, "jwt", false, 403)
	call("PUT", "settings", chat, "", true, 200)
	call("PUT", "settings", "javascript:alert(1)", "", true, 400)
	if got := call("GET", "config", "", "jwt", false, 200); got != chat {
		t.Fatal(got)
	}
	store.Close()
	store = open()
	if got := call("GET", "settings", "", "", true, 200); got != chat {
		t.Fatal(got)
	}
}
