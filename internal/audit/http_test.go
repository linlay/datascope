package audit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestHTTPAuditStreamsWorkbookUploads(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "audit.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	payload := bytes.Repeat([]byte("private-upload-content\n"), 100000)
	for _, tc := range []struct {
		source, path string
		want         int
	}{
		{"web", "/api/databases/import?preview=1", 200},
		{"web", "/api/databases/db_test/workbooks?preview=1", 200},
		{"web", "/api/databases/db_test/workbooks", 200},
		{"web", "/api/databases/db_test/workbooks/other", 413},
		{"web", "/api/databases/db_test/query", 413},
		{"database-mcp", "/api/databases/db_test/workbooks", 413},
	} {
		t.Run(tc.source+tc.path, func(t *testing.T) {
			requestID := ID()
			body := bytes.NewReader(payload)
			called := false
			handler := HTTPHandler(s, tc.source, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				if body.Len() != len(payload) {
					t.Fatal("audit read upload content before the upload handler")
				}
				got, err := io.ReadAll(r.Body)
				if err != nil || !bytes.Equal(got, payload) {
					t.Fatalf("upload content changed: %v", err)
				}
				w.WriteHeader(200)
			}))
			r := httptest.NewRequest("POST", tc.path, body)
			r.Header.Set("Content-Type", "multipart/form-data; boundary=test")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, r.WithContext(With(r.Context(), Metadata{RequestID: requestID})))
			if response.Code != tc.want || called != (tc.want == 200) {
				t.Fatalf("status %d, handler called %v; want %d", response.Code, called, tc.want)
			}
			if called {
				events, err := s.List(t.Context(), "", requestID, 1, 0)
				if err != nil || len(events) != 1 || events[0].Status != "success" {
					t.Fatalf("missing upload audit: %+v, %v", events, err)
				}
				raw, _ := json.Marshal(events[0])
				if strings.Contains(string(raw), "private-upload-content") {
					t.Fatal("file content leaked into audit")
				}
			}
		})
	}
}

func TestMCPRequestAuditIdentityAndArguments(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "audit.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	handler := HTTPHandler(s, "database-mcp", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		UpdateRequest(r.Context(), "sales", 0)
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		SetRequestBusinessIdentity(r.Context(), 17, 25, "employee", "")
	}))
	for _, authenticated := range []bool{true, false} {
		body := `{"method":"tools/call","params":{"name":"query","arguments":{"sql":"select :arg_x","user_id":777,"max_rows":12,"password":"secret-value","parameters":{"arg_x":"secret-value"}}}}`
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
		if authenticated {
			r.Header.Set("Authorization", "secret-value")
		}
		requestID := ID()
		handler.ServeHTTP(httptest.NewRecorder(), r.WithContext(With(r.Context(), Metadata{RequestID: requestID})))
		events, err := s.List(t.Context(), "sales", requestID, 1, 0)
		if err != nil || len(events) != 1 {
			t.Fatalf("missing event: %v %v", events, err)
		}
		event := events[0]
		if authenticated && (event.BusinessAccountID != "17" || event.SubjectID != 25 || event.BusinessUsername != "employee") {
			t.Fatalf("wrong identity: %+v", event)
		}
		if !authenticated && (event.SubjectID != 0 || event.BusinessUsername != "" || event.BusinessAccountID != "" || event.Status != "failed") {
			t.Fatalf("unverified identity: %+v", event)
		}
		raw, _ := json.Marshal(event)
		if event.ActorID != 0 || event.Tool != "query" || event.OriginalSQL != "select :arg_x" || !strings.Contains(string(raw), `"max_rows":12`) || strings.Contains(string(raw), "secret-value") {
			t.Fatalf("unexpected audit record: %s", raw)
		}
	}
}
