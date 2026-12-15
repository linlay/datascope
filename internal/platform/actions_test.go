package platform_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"datascope-server/internal/action"
	"datascope-server/internal/application"
	"datascope-server/internal/audit"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func setupAction(t *testing.T, confirm bool) (*fixture, context.Context) {
	t.Helper()
	f := setup(t)
	d, e := f.c.Get("default")
	must(t, e)
	d.WriteEnabled = true
	d.Tools = append(d.Tools, "list_actions", "describe_action", "invoke_action")
	d.Actions = []action.Definition{{Name: "rename_item", Title: "Rename", Description: "Rename owned item", Confirm: confirm, Parameters: map[string]action.Parameter{"id": {Type: "integer"}, "name": {Type: "string"}}, Script: "function run(args,ctx){if(!my.one`SELECT id FROM items WHERE id=${args.id}`)deny('invisible');const n=db.exec`UPDATE items SET name=${args.name} WHERE id=${args.id} AND owner_id=${ctx.userId}`;if(n!==1)deny('changed');return {id:args.id,name:args.name}}"}}
	must(t, f.c.Save(f.ctx, *d))
	a, e := seedSourceIdentity(f.m, f.ctx, management.BusinessAccount{DatabaseID: "default", Username: "E1", Name: "Employee", BusinessUserID: 10, Active: true, Permissions: []string{"action"}}, 0)
	must(t, e)
	f.confirmationToken = directoryTestToken(t, f, "default", a.Username)
	org, e := f.m.SourceOrganization(f.ctx, "default")
	must(t, e)
	grants, e := f.m.DirectoryTokenGrants(f.ctx, org, f.confirmationToken)
	must(t, e)
	a = grants[0]
	ctx := guard.WithBusiness(audit.With(context.Background(), audit.Metadata{Source: "test"}), a)
	return f, ctx
}

func TestActionPublicationControlsLiveAccess(t *testing.T) {
	f, ctx := setupAction(t, true)
	// Legacy definitions have no publication field and must remain callable.
	listed, err := f.app.ListActions(ctx, "default")
	must(t, err)
	if len(listed.(map[string]any)["actions"].([]map[string]any)) != 1 {
		t.Fatal("legacy action disappeared")
	}
	args := map[string]any{"id": 1, "name": "publication-test"}
	pending, err := f.app.InvokeAction(ctx, "default", "rename_item", "pending-before-unpublish", args)
	must(t, err)
	if pending.Status != "confirm_required" {
		t.Fatal(pending)
	}
	d, err := f.c.Get("default")
	must(t, err)
	published := false
	d.Actions[0].Published = &published
	_, err = f.app.Call(f.ctx, "configure_actions", application.Input{DatabaseID: "default", Database: d})
	must(t, err)
	d, err = f.c.Get("default")
	must(t, err)
	if d.Actions[0].IsPublished() {
		t.Fatal("publication state was not persisted")
	}
	listed, err = f.app.ListActions(ctx, "default")
	must(t, err)
	if len(listed.(map[string]any)["actions"].([]map[string]any)) != 0 {
		t.Fatal("unpublished action still listed")
	}
	if _, err = f.app.DescribeAction(ctx, "default", "rename_item"); err == nil {
		t.Fatal("unpublished action still described")
	}
	for _, request := range []string{"pending-before-unpublish", "new-after-unpublish"} {
		if _, err = f.app.InvokeAction(ctx, "default", "rename_item", request, args); err == nil {
			t.Fatal("unpublished action invoked", request)
		}
	}
	if _, err = f.app.ConfirmAction(f.ctx, pending.ConfirmationToken, f.confirmationToken); err == nil {
		t.Fatal("unpublished action confirmed")
	}
	// Editors can still inspect and dry-run a draft before publishing it.
	_, err = f.app.InspectAction(f.ctx, "default", "rename_item")
	must(t, err)
	_, err = f.app.Call(f.ctx, "try_action", application.Input{DatabaseID: "default", Name: "rename_item", RequestID: "draft-preview", BusinessUserID: 10, Arguments: args})
	must(t, err)
	rows, err := f.st.Query(ctx, "SELECT name FROM items WHERE id=1", 1)
	must(t, err)
	if rows.Rows[0]["name"] != "one" {
		t.Fatal("draft or expired confirmation committed a write")
	}
	published = true
	d.Actions[0].Published = &published
	_, err = f.app.Call(f.ctx, "configure_actions", application.Input{DatabaseID: "default", Database: d})
	must(t, err)
	_, err = f.app.DescribeAction(ctx, "default", "rename_item")
	must(t, err)
	res, err := f.app.InvokeAction(ctx, "default", "rename_item", "republished", args)
	must(t, err)
	if res.Status != "confirm_required" {
		t.Fatal(res)
	}
}

func TestActionMemoryIdempotencyAndPermission(t *testing.T) {
	f, ctx := setupAction(t, false)
	args := map[string]any{"id": 1, "name": "after"}
	out, e := f.app.InvokeAction(ctx, "default", "rename_item", "request-1", args)
	must(t, e)
	if out.Status != "done" {
		t.Fatal(out)
	}
	d, e := f.c.Get("default")
	must(t, e)
	writer, e := f.c.OpenWriter(ctx, d)
	must(t, e)
	tx, e := writer.BeginAction(ctx)
	must(t, e)
	_, e = tx.Exec(ctx, "UPDATE items SET name='external' WHERE id=1")
	must(t, e)
	must(t, tx.Commit())
	writer.Close()
	// Replay within this runtime uses the in-memory receipt.
	again, e := f.app.InvokeAction(ctx, "default", "rename_item", "request-1", args)
	must(t, e)
	if again.Status != "done" {
		t.Fatal(again)
	}
	other, e := management.Open(f.m.Path, f.a)
	must(t, e)
	defer other.Close()
	account, _ := guard.Business(ctx)
	_, fresh, e := other.ReserveAction(ctx, management.ActionRequest{DatabaseID: "default", Actor: fmt.Sprintf("business:%d", account.ID), RequestID: "request-1", State: "running"})
	must(t, e)
	if !fresh {
		t.Fatal("new runtime inherited a persisted receipt")
	}
	rows, e := f.st.Query(ctx, "SELECT name FROM items WHERE id=1", 1)
	must(t, e)
	if rows.Rows[0]["name"] != "external" {
		t.Fatal("duplicate write")
	}
	if _, e = f.app.InvokeAction(ctx, "default", "rename_item", "request-1", map[string]any{"id": 1, "name": "different"}); e == nil {
		t.Fatal("reused id accepted")
	}
	if _, e = f.app.InvokeAction(f.readerContext(), "default", "rename_item", "unauthorized", args); e == nil {
		t.Fatal("platform substituted business account")
	}
	out, e = f.app.InvokeAction(ctx, "default", "rename_item", "invisible", map[string]any{"id": 2, "name": "attack"})
	must(t, e)
	if out.Status != "denied" {
		t.Fatal(out)
	}
	if _, e = f.app.InvokeAction(ctx, "default", "rename_item", "schema", map[string]any{"id": 1}); e == nil || !strings.Contains(e.Error(), "additionalProperties") {
		t.Fatal(e)
	}
}
func TestActionConfirmationAndConcurrentReplay(t *testing.T) {
	f, ctx := setupAction(t, true)
	args := map[string]any{"id": 1, "name": "confirmed"}
	out, e := f.app.InvokeAction(ctx, "default", "rename_item", "confirm", args)
	must(t, e)
	if out.Status != "confirm_required" || out.ConfirmationToken == "" {
		t.Fatal(out)
	}
	rows, e := f.st.Query(ctx, "SELECT name FROM items WHERE id=1", 1)
	must(t, e)
	if rows.Rows[0]["name"] != "one" {
		t.Fatal("preview wrote data")
	}
	if _, e = f.app.ConfirmAction(ctx, out.ConfirmationToken, "wrong"); e == nil {
		t.Fatal("password bypass")
	}
	var wg sync.WaitGroup
	success := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := f.app.ConfirmAction(context.Background(), out.ConfirmationToken, f.confirmationToken)
			success <- e == nil && r.Status == "done"
		}()
	}
	wg.Wait()
	close(success)
	n := 0
	for ok := range success {
		if ok {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("expected one confirmation, got %d", n)
	}
	again, e := f.app.InvokeAction(ctx, "default", "rename_item", "confirm", args)
	must(t, e)
	if again.Status != "done" {
		t.Fatal(again)
	}
	if _, e = f.app.ConfirmAction(ctx, out.ConfirmationToken, f.confirmationToken); e == nil {
		t.Fatal("token replay")
	}
}
func TestActionExpiredChangedAndRevokedConfirmation(t *testing.T) {
	for _, mode := range []string{"expired", "config", "account", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			f, ctx := setupAction(t, true)
			out, e := f.app.InvokeAction(ctx, "default", "rename_item", "pending", map[string]any{"id": 1, "name": "blocked"})
			must(t, e)
			switch mode {
			case "expired":
				rec, err := f.m.ActionToken(ctx, out.ConfirmationToken)
				must(t, err)
				e = f.m.TransitionAction(ctx, rec, "pending", "pending", rec.Data, rec.Token, 0)
			case "config":
				d, err := f.c.Get("default")
				must(t, err)
				d.Name = "Changed"
				e = f.c.Save(f.ctx, *d)
			case "account":
				e = f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: "default"})
			case "disabled":
				d, err := f.c.Get("default")
				must(t, err)
				d.MCPEnabled = false
				e = f.c.Save(f.ctx, *d)
			}
			must(t, e)
			if _, e = f.app.ConfirmAction(ctx, out.ConfirmationToken, f.confirmationToken); e == nil {
				t.Fatal("stale confirmation accepted")
			}
			rows, e := f.st.Query(ctx, "SELECT name FROM items WHERE id=1", 1)
			must(t, e)
			if rows.Rows[0]["name"] != "one" {
				t.Fatal("stale confirmation wrote data")
			}
		})
	}
}
func TestActionHTTPConfirmationCannotBeInvokedByMCP(t *testing.T) {
	f, ctx := setupAction(t, true)
	server := api(t, f)
	f.app.ManagementMCPURL = server.URL + "/mcp/admin"
	out, e := f.app.InvokeAction(ctx, "default", "rename_item", "http", map[string]any{"id": 1, "name": "http-confirmed"})
	must(t, e)
	// The confirmation route accepts a browser nonce cookie and password, not a
	// JSON tool argument or possession of the model-visible token alone.
	status, _ := request(t, http.DefaultClient, "POST", server.URL+"/actions/confirm", map[string]any{"token": out.ConfirmationToken})
	if status != 403 {
		t.Fatal(status)
	}
	jar, e := cookiejar.New(nil)
	must(t, e)
	client := &http.Client{Jar: jar}
	status, _, body := formRequest(t, client, "GET", out.ConfirmationURL, nil)
	if status != 200 || !strings.Contains(body, "确认并执行") {
		t.Fatal(status, body)
	}
	nonce := regexp.MustCompile(`name="nonce" value="([a-f0-9]+)"`).FindStringSubmatch(body)
	if len(nonce) != 2 {
		t.Fatal(body)
	}
	status, _, body = formRequest(t, client, "POST", out.ConfirmationURL, url.Values{"token": {out.ConfirmationToken}, "nonce": {nonce[1]}, "password": {f.confirmationToken}})
	if status != 200 || !strings.Contains(body, "done") {
		t.Fatal(status, body)
	}
}
func TestActionWritePermissionAndDryRun(t *testing.T) {
	f, ctx := setupAction(t, false)
	d, e := f.c.Get("default")
	must(t, e)
	// mcp.write alone cannot replace JavaScript or enable a write account.
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: f.reader.ID, DatabaseID: "default", BusinessUserID: 10, Permissions: []string{"config.read", "mcp.write"}}))
	candidate := *d
	candidate.Actions = nil
	if _, e = f.app.Call(f.readerContext(), "save_database", application.Input{DatabaseID: "default", Database: &candidate}); e == nil {
		t.Fatal("mcp.write edited actions")
	}
	if _, e = f.app.Call(f.readerContext(), "configure_actions", application.Input{DatabaseID: "default", Database: &candidate}); e == nil {
		t.Fatal("action.write bypass")
	}
	out, e := f.app.Call(f.ctx, "try_action", application.Input{DatabaseID: "default", Name: "rename_item", BusinessUserID: 10, RequestID: "trial", Arguments: map[string]any{"id": 1, "name": "trial"}})
	must(t, e)
	result := out.(*application.ActionResponse)
	if result.Status != "preview" || len(result.SQL) == 0 {
		t.Fatal(result)
	}
	rows, e := f.st.Query(ctx, "SELECT name FROM items WHERE id=1", 1)
	must(t, e)
	if rows.Rows[0]["name"] != "one" {
		t.Fatal("trial committed")
	}
}
func TestActionMCPToolsAndLiveRevocation(t *testing.T) {
	env := setupRealms(t)
	f := env.f
	d, e := f.c.Get("default")
	must(t, e)
	d.WriteEnabled = true
	d.Tools = append(d.Tools, "list_actions", "describe_action", "invoke_action")
	d.Actions = []action.Definition{{Name: "noop", Title: "Noop", Description: "Noop", Parameters: map[string]action.Parameter{}, Script: "function run(){return {ok:true}}"}}
	must(t, f.c.Save(f.ctx, *d))
	a := env.accounts["default"]
	a.Permissions = []string{"action"}
	a, e = seedSourceIdentity(f.m, f.ctx, a, a.AuthVersion)
	must(t, e)
	session := spaceSession(t, env, "default")
	defer session.Close()
	listed, e := session.ListTools(context.Background(), nil)
	must(t, e)
	names := []string{}
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	if len(names) != 4 {
		t.Fatal(names)
	}
	list, e := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_actions", Arguments: map[string]any{}})
	must(t, e)
	listRaw, _ := json.Marshal(list)
	if list.IsError || !strings.Contains(string(listRaw), "noop") || strings.Contains(string(listRaw), "additionalProperties") {
		t.Fatal(string(listRaw))
	}
	if out, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "describe_action", Arguments: map[string]any{}}); err == nil && !out.IsError {
		t.Fatal("describe_action must require a name; use list_actions for the list")
	}
	res, e := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "describe_action", Arguments: map[string]any{"name": "noop"}})
	must(t, e)
	raw, _ := json.Marshal(res)
	if res.IsError || !strings.Contains(string(raw), "additionalProperties") {
		t.Fatal(string(raw))
	}
	res, e = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "invoke_action", Arguments: map[string]any{"name": "noop", "arguments": map[string]any{}, "request_id": "mcp"}})
	must(t, e)
	raw, _ = json.Marshal(res)
	if res.IsError || !strings.Contains(string(raw), "done") {
		t.Fatal(string(raw))
	}
	e = f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{DatabaseID: "default", UserID: f.reader.ID})
	must(t, e)
	if res, e = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "describe_action", Arguments: map[string]any{}}); e == nil && !res.IsError {
		t.Fatal("revoked action still callable")
	}
	if res, e = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_actions", Arguments: map[string]any{}}); e == nil && !res.IsError {
		t.Fatal("revoked action list still callable")
	}
}

func TestActionConcurrentInvokeAndUnknownReceipt(t *testing.T) {
	f, ctx := setupAction(t, false)
	args := map[string]any{"id": 1, "name": "once"}
	var wg sync.WaitGroup
	fail := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, e := f.app.InvokeAction(ctx, "default", "rename_item", "concurrent", args)
			if e != nil && !strings.Contains(e.Error(), "结果未知") {
				fail <- e
			}
			if e == nil && out.Status != "done" {
				fail <- fmt.Errorf("unexpected: %v", out)
			}
		}()
	}
	wg.Wait()
	close(fail)
	for e := range fail {
		t.Fatal(e)
	}
	events, e := f.a.List(ctx, "default", "concurrent", 100, 0)
	must(t, e)
	writes := 0
	for _, ev := range events {
		if ev.Kind == "action.sql" && strings.Contains(ev.ExecutedSQL, "UPDATE") {
			if ev.RowsKind != "affected" || ev.Rows != 1 {
				t.Fatalf("missing affected-row audit metadata: %+v", ev)
			}
			writes++
		}
	}
	if writes != 1 {
		t.Fatal("repeated business execution", writes)
	}
	// An unresolved request is never reclaimed during this runtime.
	a, _ := guard.Business(ctx)
	rec, _, e := f.m.ReserveAction(ctx, management.ActionRequest{DatabaseID: "default", Actor: fmt.Sprintf("business:%d", a.ID), RequestID: "concurrent"})
	must(t, e)
	var payload map[string]any
	must(t, json.Unmarshal([]byte(rec.Data), &payload))
	delete(payload, "response")
	raw, _ := json.Marshal(payload)
	e = f.m.TransitionAction(ctx, rec, "done", "running", string(raw), "", 0)
	must(t, e)
	if _, e = f.app.InvokeAction(ctx, "default", "rename_item", "concurrent", args); e == nil || !strings.Contains(e.Error(), "结果未知") {
		t.Fatal(e)
	}
}

func TestActionCommitsWithUnavailableAudit(t *testing.T) {
	f, ctx := setupAction(t, false)
	must(t, f.a.Close())
	must(t, f.m.AuditFor("default").Close())
	out, e := f.app.InvokeAction(ctx, "default", "rename_item", "audit-offline", map[string]any{"id": 1, "name": "committed-without-audit"})
	must(t, e)
	if out.Status != "done" {
		t.Fatal(out)
	}
	rows, e := f.st.Query(ctx, "SELECT name FROM items WHERE id=1", 1)
	must(t, e)
	if rows.Rows[0]["name"] != "committed-without-audit" {
		t.Fatal(rows)
	}
	a, _ := guard.Business(ctx)
	rec, _, e := f.m.ReserveAction(ctx, management.ActionRequest{DatabaseID: "default", Actor: fmt.Sprintf("business:%d", a.ID), RequestID: "audit-offline"})
	must(t, e)
	if rec.State != "done" {
		t.Fatal(rec.State)
	}
}

func TestUsernameIdentityAcrossQueriesAndConfirmedActions(t *testing.T) {
	f, _ := setupAction(t, true)
	org, err := f.m.SourceOrganization(f.ctx, "default")
	must(t, err)
	d, err := f.c.Get("default")
	must(t, err)
	d.Config.Tables[0].SQL = "SELECT * FROM main.items WHERE secret=${userId}"
	d.Actions[0].Script = "function run(args,ctx){if(!my.one`SELECT id FROM items WHERE id=${args.id}`)deny('invisible');const n=db.exec`UPDATE items SET name=${args.name} WHERE id=${args.id} AND secret=${ctx.userId}`;if(n!==1)deny('wrong owner');return {owner:ctx.userId}}"
	must(t, f.c.Save(f.ctx, *d))
	db, err := sql.Open("sqlite", filepath.Join(f.dir, "business.sqlite"))
	must(t, err)
	defer db.Close()
	_, err = db.Exec("UPDATE items SET secret=CASE id WHEN 1 THEN 'A007' WHEN 2 THEN '00123' ELSE '123' END")
	must(t, err)
	server := api(t, f)
	for index, username := range []string{"A007", "00123", "123"} {
		t.Run(username, func(t *testing.T) {
			user, err := f.m.CreateUser(f.ctx, username, username, "test-password")
			must(t, err)
			must(t, f.m.ChangeMember(f.ctx, org, f.admin, username, "add_member"))
			must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{UserID: user.ID, DatabaseID: "default", Permissions: []string{"query", "action.execute"}}))
			subject, err := f.m.BusinessID(f.ctx, user.ID, "default")
			must(t, err)
			if subject.Value() != username {
				t.Fatalf("unexpected identity %#v", subject)
			}
			client := login(t, server.URL, username, "test-password")
			endpoint := server.URL + "/api/databases/default/rewrite"
			status, body := request(t, client, "POST", endpoint, map[string]any{"sql": "SELECT id FROM items"})
			var rows struct {
				Rows []struct {
					ID int `json:"id"`
				} `json:"rows"`
			}
			if status != 200 {
				t.Fatalf("query: %d %s", status, body)
			}
			must(t, json.Unmarshal(body, &rows))
			if len(rows.Rows) != 1 || rows.Rows[0].ID != index+1 {
				t.Fatalf("username scope: %s", body)
			}
			status, _ = request(t, client, "POST", endpoint, map[string]any{"sql": "SELECT id FROM items", "business_username": "other"})
			if status != 403 {
				t.Fatalf("impersonation: %d", status)
			}
			token, err := f.m.IssueDirectoryToken(f.ctx, org, user, "test", 3600)
			must(t, err)
			accounts, err := f.m.DirectoryTokenGrants(f.ctx, org, token)
			must(t, err)
			if len(accounts) != 1 || accounts[0].Subject() != subject {
				t.Fatalf("token identity: %+v", accounts)
			}
			ctx := guard.WithBusiness(context.Background(), accounts[0])
			denied, err := f.app.InvokeAction(ctx, "default", "rename_item", "wrong-owner", map[string]any{"id": (index+1)%3 + 1, "name": "forbidden"})
			must(t, err)
			if denied.Status != "denied" || denied.Message != "invisible" {
				t.Fatalf("wrong owner: %+v", denied)
			}
			args := map[string]any{"id": index + 1, "name": "updated"}
			out, err := f.app.InvokeAction(ctx, "default", "rename_item", "own-record", args)
			must(t, err)
			if out.Status != "confirm_required" {
				t.Fatal(out.Status)
			}
			result, err := f.app.ConfirmAction(context.Background(), out.ConfirmationToken, token)
			must(t, err)
			if result.Status != "done" || result.Result.(map[string]any)["owner"] != username {
				t.Fatal(result.Result)
			}
		})
	}
}
