package audit

import (
	"bytes"
	"context"
	"datascope-server/internal/requesttiming"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

type responseStatus struct {
	http.ResponseWriter
	status int
}

func (w *responseStatus) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *responseStatus) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(p)
}
func (w *responseStatus) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *responseStatus) Flush() {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// HTTPHandler captures rejected MCP SQL before authentication, including revoked tokens.
func HTTPHandler(s *Store, source string, next http.Handler) http.Handler {
	if s == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			next.ServeHTTP(w, r)
			return
		}
		var raw []byte
		var largeManagementRequest bool
		// File imports stream directly to the handler that enforces the upload limit.
		fileImport := source == "web" && webFileImport(r.URL.Path)
		if !fileImport {
			var e error
			raw, e = io.ReadAll(io.LimitReader(r.Body, 1048577))
			if e != nil {
				http.Error(w, "invalid body", 400)
				return
			}
			largeManagementRequest = source == "management-mcp" && len(raw) > 1048576
			if len(raw) > 1048576 && !largeManagementRequest {
				http.Error(w, "request too large", 413)
				return
			}
			// Peek only a bounded prefix before authentication. The MCP transport
			// enforces the full request limit, including on chunked uploads.
			r.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(raw), r.Body), r.Body}
		}
		var request struct {
			Method string `json:"method"`
			SQL    string `json:"sql"`
			Params struct {
				Name      string                     `json:"name"`
				Arguments map[string]json.RawMessage `json:"arguments"`
			} `json:"params"`
		}
		if !fileImport && !largeManagementRequest {
			_ = json.Unmarshal(raw, &request)
		}
		requesttiming.Method(r.Context(), request.Method)
		meta := From(r.Context())
		meta.Source = source
		meta.Tool = request.Params.Name
		r = r.WithContext(With(r.Context(), meta))
		var original string
		_ = json.Unmarshal(request.Params.Arguments["sql"], &original)
		if original == "" {
			original = request.SQL
		}
		kind := "http.request"
		if source != "web" {
			kind = "mcp.request"
		}
		event, e := s.Start(r.Context(), kind, original)
		if e != nil {
			http.Error(w, "audit unavailable", 503)
			return
		}
		if kind == "mcp.request" {
			detail := map[string]any{"method": request.Method}
			if request.Method == "tools/call" {
				detail["arguments"] = requestArguments(request.Params.Arguments)
			}
			event.Detail = detail
		}
		r = r.WithContext(context.WithValue(r.Context(), httpEventKey{}, event))
		status := &responseStatus{ResponseWriter: w}
		next.ServeHTTP(status, r)
		var failed error
		if status.status >= 400 {
			failed = fmt.Errorf("HTTP %d", status.status)
		}
		if e = s.Finish(event, failed); e != nil { // Response may already have been delivered; the running event remains durable.
			slog.Error("MCP audit completion failed", "error", e)
			return
		}
	})
}

func webFileImport(path string) bool {
	if path == "/api/databases/import" {
		return true
	}
	rest, ok := strings.CutPrefix(path, "/api/databases/")
	if !ok {
		return false
	}
	database, endpoint, ok := strings.Cut(rest, "/")
	return ok && database != "" && endpoint == "workbooks"
}

// Preserve scalar routing and query options. Dynamic payloads may contain
// credentials or business data, so record their field names only.
func requestArguments(args map[string]json.RawMessage) map[string]any {
	out := map[string]any{}
	for key, raw := range args {
		switch key {
		case "table", "view_id", "max_rows", "user_id", "as_of", "id", "name", "request_id", "result_only", "keyword", "action", "resourceType", "database_id", "limit", "offset":
			var scalar any
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			if len(raw) <= 2048 && decoder.Decode(&scalar) == nil {
				switch scalar.(type) {
				case string, json.Number, bool:
					out[key] = scalar
				}
			}
		case "args", "arguments", "parameters":
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) == nil {
				names := make(map[string]string, len(fields))
				for field := range fields {
					names[field] = "[redacted]"
				}
				out[key] = names
			}
		}
	}
	return out
}

type httpEventKey struct{}

// The HTTP prefix of a large upload may end inside the file payload. Complete
// its routing metadata after the authenticated tool has decoded the envelope.
func SetManagementCall(ctx context.Context, tool, action string, args map[string]json.RawMessage) {
	event, ok := ctx.Value(httpEventKey{}).(*Event)
	if !ok || event.Tool != "" {
		return
	}
	keys := make(map[string]string, len(args))
	for key := range args {
		keys[key] = "[redacted]"
	}
	event.Tool = tool
	event.Detail = map[string]any{"method": "tools/call", "arguments": map[string]any{"action": action, "args": keys}}
	requesttiming.Method(ctx, "tools/call")
}

func SetRequestBusinessIdentity(ctx context.Context, accountID, subjectID int64, username string, subjectUsername string) {
	if event, ok := ctx.Value(httpEventKey{}).(*Event); ok {
		event.SubjectID = subjectID
		event.SubjectUsername = subjectUsername
		event.BusinessUsername = username
		if accountID != 0 {
			event.BusinessAccountID = strconv.FormatInt(accountID, 10)
		}
	}
}

func UpdateRequest(ctx context.Context, database string, actor int64) {
	if event, ok := ctx.Value(httpEventKey{}).(*Event); ok {
		if database != "" {
			event.DatabaseID = database
		}
		if actor > 0 {
			event.ActorID = actor
		}
	}
}
