package platform_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"datascope-server/internal/adminapi"
	"datascope-server/internal/management"
	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWorkbookMCP(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	org, err := f.m.SourceOrganization(f.ctx, "second")
	must(t, err)
	ctx := management.WithRegistration(f.ctx, org, f.admin.ID, "workbook-mcp-test")
	d, err := f.c.ImportFile(ctx, "Book", "csv", strings.NewReader("id,note\n1,old\n"))
	must(t, err)
	d.MCPEnabled = true
	d.Tools = []string{"read_workbook_range", "update_workbook_cells"}
	must(t, f.c.Save(f.ctx, *d))
	token, err := f.m.IssueDirectoryToken(f.ctx, org, f.admin, "Excel", 3600)
	must(t, err)
	session := connectMCP(t, fmt.Sprintf("%s/spaces/%s/member/%d", env.resource, org, f.admin.ID), token)
	invoke := func(s *mcp.ClientSession, name string, args map[string]any, ok bool) string {
		t.Helper()
		res, err := callMCP(t, s, name, args)
		if err != nil {
			if ok {
				t.Fatal(err)
			}
			return err.Error()
		}
		b, _ := json.Marshal(res.Content)
		if ok == res.IsError {
			t.Fatalf("%s: %s", name, b)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	call := func(name string, args map[string]any, ok bool) string {
		t.Helper()
		args["source_id"] = d.ID
		return invoke(session, name, args, ok)
	}
	const read = "read_workbook_range"
	const write = "update_workbook_cells"
	var list struct {
		Workbooks []struct {
			ID       string `json:"workbook_id"`
			Sheets   []string
			Revision int64
		}
	}
	must(t, json.Unmarshal([]byte(call(read, map[string]any{}, true)), &list))
	if len(list.Workbooks) != 1 || len(list.Workbooks[0].Sheets) != 1 {
		t.Fatal(list)
	}
	b := list.Workbooks[0]
	query := map[string]any{"workbook_id": b.ID, "sheet": b.Sheets[0], "range": "A1:B2"}
	if text := call(read, query, true); !strings.Contains(text, "old") {
		t.Fatal(text)
	}
	args := map[string]any{"workbook_id": b.ID, "sheet": b.Sheets[0], "revision": b.Revision}
	cells := func(last string) []map[string]any {
		return []map[string]any{{"cell": "B2", "value": "001"}, {"cell": last, "value": "x"}}
	}
	args["cells"] = cells("A1")
	call(write, args, false)
	args["cells"] = cells("B3")
	const key = "workbook-mcp-editor-test-secret"
	web := httptest.NewUnstartedServer(nil)
	t.Setenv("ONLYOFFICE_JWT_SECRET", key)
	t.Setenv("DOCUMENTSERVER_PUBLIC_ORIGIN", "https://office.example")
	t.Setenv("DATASCOPE_OFFICE_CALLBACK_BASE_URL", "http://"+web.Listener.Addr().String())
	web.Config.Handler = adminapi.PlatformHandler(f.app, http.NotFoundHandler())
	web.Start()
	defer web.Close()
	owner := login(t, web.URL, "admin", "admin-test-password")
	code, raw := request(t, owner, "POST", web.URL+"/api/databases/"+d.ID+"/workbook/editor-config?book="+b.ID, nil)
	if code != 200 {
		t.Fatalf("editor config: %d %s", code, raw)
	}
	var config struct {
		Document     struct{ Key, URL string }
		EditorConfig struct{ CallbackURL string }
	}
	must(t, json.Unmarshal(raw, &config))
	if code, _ := request(t, http.DefaultClient, "GET", config.Document.URL, nil); code != 200 {
		t.Fatalf("editor download: %d", code)
	}
	if text := call(write, args, false); !strings.Contains(text, "在线编辑") {
		t.Fatal(text)
	}
	callback := jwt.MapClaims{"status": 4, "key": config.Document.Key}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"payload": callback}).SignedString([]byte(key))
	must(t, err)
	callback["token"] = signed
	if code, body := request(t, http.DefaultClient, "POST", config.EditorConfig.CallbackURL, callback); code != 200 {
		t.Fatalf("editor close: %d %s", code, body)
	}
	db, err := sql.Open("sqlite", d.Path)
	must(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TRIGGER reject_insert BEFORE INSERT ON data BEGIN SELECT RAISE(FAIL,'sync rejected'); END")
	must(t, err)
	if text := call(write, args, false); !strings.Contains(text, "sync rejected") {
		t.Fatal(text)
	}
	if text := call(read, query, true); !strings.Contains(text, "old") {
		t.Fatal(text)
	}
	_, err = db.Exec("DROP TRIGGER reject_insert")
	must(t, err)
	if text := call(write, args, true); !strings.Contains(text, "synced") {
		t.Fatal(text)
	}
	if text := call(write, args, false); !strings.Contains(text, "版本冲突") {
		t.Fatal(text)
	}
	var value string
	must(t, db.QueryRow("SELECT note FROM data WHERE id='1'").Scan(&value))
	if value != "001" {
		t.Fatal(value)
	}
	if text := call(read, query, true); !strings.Contains(text, "001") {
		t.Fatal(text)
	}
	must(t, f.m.ChangeMember(f.ctx, org, f.admin, f.reader.Username, "add_member"))
	grant := management.Grant{UserID: f.reader.ID, DatabaseID: d.ID, Permissions: []string{"raw_query"}}
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, grant))
	token, err = f.m.IssueDirectoryToken(f.ctx, org, f.reader, "Read only", 3600)
	must(t, err)
	reader := connectMCP(t, fmt.Sprintf("%s/spaces/%s/member/%d", env.resource, org, f.reader.ID), token)
	invoke(reader, read, query, true)
	args["revision"] = b.Revision + 1
	invoke(reader, write, args, false)
	grant.Permissions = []string{"query"}
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, grant))
	invoke(reader, read, query, false)

	// Both calls carry the same revision; only one may publish a new workbook.
	outcomes := make(chan string, 2)
	for _, value := range []string{"first", "second"} {
		go func() {
			result, err := callMCP(t, session, write, map[string]any{"source_id": d.ID, "workbook_id": b.ID, "sheet": b.Sheets[0], "revision": b.Revision + 1, "cells": []map[string]string{{"cell": "B2", "value": value}}})
			if err != nil {
				outcomes <- err.Error()
				return
			}
			if result.IsError {
				outcomes <- result.Content[0].(*mcp.TextContent).Text
				return
			}
			outcomes <- "saved"
		}()
	}
	first, second := <-outcomes, <-outcomes
	if !(first == "saved" && strings.Contains(second, "版本冲突") || second == "saved" && strings.Contains(first, "版本冲突")) {
		t.Fatalf("concurrent writes: %q, %q", first, second)
	}

}
