package platform_test

import (
	"context"
	"datascope-server/internal/adminapi"
	"datascope-server/internal/application"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"errors"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
)

func TestOrganizationSourceLifecycle(t *testing.T) {
	f := setup(t)
	ctx := f.readerContext()
	snapshot, e := management.PreviewOrganizationMigration(ctx, f.m.Path)
	must(t, e)
	orgs, err := f.m.Organizations(ctx, f.reader)
	must(t, err)
	if len(orgs) != 2 || orgs[0].ID != management.LegacyOrganization || !orgs[1].Personal {
		t.Fatalf("unexpected migrated groups: %+v", orgs)
	}
	afterMigration, e := management.PreviewOrganizationMigration(ctx, f.m.Path)
	must(t, e)
	if !reflect.DeepEqual(snapshot, afterMigration) {
		t.Fatal("migration changed source IDs or grants")
	}
	before, err := f.m.Grant(ctx, f.reader.ID, "default")
	must(t, err)
	team, err := f.m.CreateTeam(f.ctx, "Team", f.admin.ID)
	must(t, err)
	in := application.Input{OrganizationID: team.ID, RequestID: "create-once", Database: &catalog.Database{Name: "Team SQLite", Driver: "sqlite"}, CreateSQLite: true}
	_, err = f.app.Call(ctx, "create_database", in)
	if !errors.Is(err, management.ErrDenied) {
		t.Fatalf("nonmember registration: %v", err)
	}
	member := application.Input{OrganizationID: team.ID, Username: f.reader.Username}
	_, err = f.app.Call(f.ctx, "add_member", member)
	must(t, err)
	out, err := f.app.Call(ctx, "create_database", in)
	must(t, err)
	db := out.(application.DatabaseView)
	if db.OrganizationID != team.ID || db.CanRemove || !slices.Equal(db.Permissions, management.Permissions) {
		t.Fatalf("incorrect initial grant: %+v", db.Permissions)
	}
	teammate, err := f.m.CreateUser(ctx, "teammate", "Teammate", "teammate-password")
	must(t, err)
	_, err = f.app.Call(f.ctx, "add_member", application.Input{OrganizationID: team.ID, Username: teammate.Username})
	must(t, err)
	_, err = f.app.Call(ctx, "grant_database_permissions", application.Input{DatabaseID: db.ID, UserID: teammate.ID, Permissions: []string{"raw_query"}})
	must(t, err)
	if !f.m.Can(ctx, teammate.ID, db.ID, "raw_query") || f.m.Can(ctx, teammate.ID, db.ID, "grant") {
		t.Fatal("creator's delegation did not grant exactly the requested access")
	}
	out, err = f.app.Call(ctx, "create_database", in)
	must(t, err)
	if out.(application.DatabaseView).ID != db.ID {
		t.Fatal("duplicate registration")
	}
	_, err = f.app.Call(ctx, "remove_database", application.Input{DatabaseID: db.ID})
	if !errors.Is(err, management.ErrDenied) {
		t.Fatal("member removed team source")
	}
	web := httptest.NewServer(adminapi.PlatformHandler(f.app, adminapi.ManagedHandler(f.c, &adminapi.Inspector{})))
	defer web.Close()
	client := login(t, web.URL, "reader", "reader-test-password")
	session := managementSession(t, f, f.reader.ID)
	checkAccess := func(allowed bool) {
		t.Helper()
		code, _ := request(t, client, "GET", web.URL+"/api/databases/"+db.ID, nil)
		want := 403
		if allowed {
			want = 200
		}
		if code != want {
			t.Fatalf("existing Web session: got %d, want %d", code, want)
		}
		result, e := callMCP(t, session, "datascope_query", map[string]any{"action": "get", "args": map[string]any{"resourceType": "database", "database_id": db.ID}})
		must(t, e)
		if result.IsError == allowed {
			t.Fatalf("existing management MCP session: allowed=%t, error=%t", allowed, result.IsError)
		}
	}
	checkAccess(true)
	second := in
	second.RequestID = "second-source"
	other, err := f.app.Call(ctx, "create_database", second)
	must(t, err)
	secondID := other.(application.DatabaseView).ID
	must(t, f.m.SaveGrant(f.ctx, f.admin.ID, management.Grant{DatabaseID: secondID, UserID: f.reader.ID, BusinessUserID: 31, Permissions: []string{"query"}}))
	_, err = f.app.Call(ctx, "get_database", application.Input{DatabaseID: db.ID, OrganizationID: orgs[1].ID})
	if !errors.Is(err, management.ErrDenied) {
		t.Fatal("accepted database ID belonging to a different organization")
	}

	_, err = f.app.Call(f.ctx, "remove_member", member)
	must(t, err)
	_, err = f.app.Call(ctx, "get_database", application.Input{DatabaseID: db.ID})
	if !errors.Is(err, management.ErrDenied) {
		t.Fatal("revoked member retained access")
	}
	checkAccess(false)
	_, err = f.app.Call(f.ctx, "add_member", member)
	must(t, err)
	checkAccess(false)
	if f.m.Can(ctx, f.reader.ID, db.ID, "query") {
		t.Fatal("rejoining restored old grants")
	}
	if f.m.Can(ctx, f.reader.ID, secondID, "query") {
		t.Fatal("rejoining restored another team source")
	}
	if _, err := f.m.BusinessID(ctx, f.reader.ID, secondID); err == nil {
		t.Fatal("rejoining restored the previous business identity")
	}
	if _, err := f.app.Call(ctx, "create_database", in); !errors.Is(err, management.ErrDenied) {
		t.Fatalf("registration replay after removal: %v", err)
	}
	after, err := f.m.Grant(ctx, f.reader.ID, "default")
	must(t, err)
	if before.BusinessUserID != after.BusinessUserID || !slices.Equal(before.Permissions, after.Permissions) {
		t.Fatal("removed unrelated legacy grant")
	}
	_, err = f.app.Call(f.ctx, "transfer_organization", member)
	must(t, err)
	_, err = f.app.Call(ctx, "list_database_grants", application.Input{DatabaseID: db.ID})
	must(t, err)
	for _, action := range []string{"list_business_accounts", "list_database_grants"} {
		target := db.ID
		if action == "list_database_grants" {
			target = "default"
		}
		_, e := f.app.Call(ctx, action, application.Input{DatabaseID: target})
		if !errors.Is(e, management.ErrDenied) {
			t.Fatalf("%s unexpectedly accessible: %v", action, e)
		}
	}
	_, err = f.app.Call(ctx, "grant_database_permissions", application.Input{DatabaseID: db.ID, UserID: f.reader.ID, Permissions: []string{"source.write"}})
	if !errors.Is(err, management.ErrDenied) {
		t.Fatal("owner delegated platform-controlled capability")
	}
	_, err = f.app.Call(ctx, "grant_database_permissions", application.Input{DatabaseID: db.ID, UserID: f.reader.ID, Permissions: []string{"config.read"}})
	must(t, err)
	_, err = f.app.Call(ctx, "remove_database", application.Input{DatabaseID: db.ID})
	must(t, err)
}
func TestPersonalOrganizationConcurrentCreation(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := f.m.EnsurePersonal(context.Background(), f.reader.ID); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	var n int
	must(t, f.m.DB.QueryRow("SELECT COUNT(*) FROM ORGANIZATION WHERE PERSONAL_=1 AND OWNER_=?", f.reader.ID).Scan(&n))
	if n != 1 {
		t.Fatalf("got %d personal spaces", n)
	}
}

func TestOrganizationRegistrationLimits(t *testing.T) {
	f := setup(t)
	ctx := f.readerContext()
	in := application.Input{CreateSQLite: true, Database: &catalog.Database{Name: "Managed", Driver: "sqlite"}}
	t.Setenv("DATASCOPE_USER_STORAGE_BYTES", "1")
	if _, err := f.app.Call(ctx, "create_database", in); err == nil {
		t.Fatal("exceeded storage quota")
	}
	t.Setenv("DATASCOPE_USER_STORAGE_BYTES", "1048576")
	t.Setenv("DATASCOPE_USER_SOURCE_LIMIT", "1")
	_, err := f.app.Call(ctx, "create_database", in)
	must(t, err)
	_, err = f.app.Call(ctx, "create_database", in)
	if err == nil {
		t.Fatal("exceeded registration limit")
	}
	in.CreateSQLite = false
	in.Database.Path = f.st.Path()
	if _, err = f.app.Call(ctx, "create_database", in); !errors.Is(err, management.ErrDenied) {
		t.Fatal("member registered existing server path")
	}
}
func TestPlatformConsoleAccess(t *testing.T) {
	f := setup(t)
	ctx := f.readerContext()
	team, err := f.m.CreateTeam(ctx, "Directory team", f.reader.ID)
	must(t, err)
	personal, err := f.m.EnsurePersonal(ctx, f.reader.ID)
	must(t, err)
	outsider, err := f.m.CreateUser(f.ctx, "outsider", "Outsider", "outsider-test-password")
	must(t, err)
	web := httptest.NewServer(adminapi.PlatformHandler(f.app, adminapi.ManagedHandler(f.c, &adminapi.Inspector{})))
	defer web.Close()
	client := login(t, web.URL, "outsider", "outsider-test-password")
	for _, org := range []string{team.ID, personal} {
		in := application.Input{OrganizationID: org, RequestID: "admin-registration", Database: &catalog.Database{Name: "Console DB", Driver: "sqlite", Path: org + ".sqlite3"}, CreateSQLite: true}
		out, err := f.app.Call(f.ctx, "create_database", in)
		must(t, err)
		db := out.(application.DatabaseView)
		input := application.Input{OrganizationID: org, DatabaseID: db.ID}
		for _, action := range []string{"enter_platform_workspace", "get_database", "organization_settings"} {
			_, err = f.app.Call(f.ctx, action, input)
			must(t, err)
		}
		directory, err := f.app.Call(f.ctx, "platform_directory", application.Input{})
		must(t, err)
		d := directory.(*management.PlatformDirectory)
		if !slices.ContainsFunc(d.Organizations, func(o management.Organization) bool { return o.ID == org && o.OwnerUsername == f.reader.Username }) || !slices.ContainsFunc(d.Sources, func(s management.DirectorySource) bool { return s.ID == db.ID && s.Organization == org }) {
			t.Fatal("missing foreign workspace or source", d)
		}
		if f.m.Member(ctx, org, f.admin.ID) {
			t.Fatal("console access created membership")
		}
		grants, err := f.m.Grants(ctx, db.ID)
		must(t, err)
		if slices.ContainsFunc(grants, func(g management.Grant) bool { return g.UserID == f.admin.ID }) {
			t.Fatal("console access created a permanent grant")
		}
		for _, action := range []string{"platform_directory", "platform_dashboard", "enter_platform_workspace", "organization_settings", "get_database"} {
			code, _ := request(t, client, "POST", web.URL+"/api/management/call", map[string]any{"action": action, "arguments": map[string]any{"database_id": db.ID, "organization_id": org}})
			if code != 403 {
				t.Fatalf("%s returned %d for outsider", action, code)
			}
		}
		groups, err := f.m.Organizations(ctx, outsider)
		must(t, err)
		if slices.ContainsFunc(groups, func(o management.Organization) bool { return o.ID == org }) {
			t.Fatal("foreign workspace visible to outsider")
		}
	}
}
