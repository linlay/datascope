package platform_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"datascope-server/internal/action"
	"datascope-server/internal/application"
	"datascope-server/internal/catalog"
	"datascope-server/internal/store"
	"datascope-server/internal/view"
)

func TestReleaseAcrossDeployments(t *testing.T) {
	dev, prod := setup(t), setup(t)
	makeAction := func(name, title string) action.Definition {
		return action.Definition{Name: name, Title: title, Description: "Rename", Parameters: map[string]action.Parameter{}, Script: "function run(a){return db.exec`UPDATE items SET name='new' WHERE id=1`;}"}
	}
	for _, f := range []*fixture{dev, prod} {
		d, err := f.c.Get("default")
		must(t, err)
		d.Actions = []action.Definition{makeAction("rename", "Original")}
		if f == dev {
			d.Actions[0].Title = "Release"
			d.Views = []view.Definition{{ID: "report", Name: "Report", Type: "view", HTML: "<p>Report</p>", Published: true}}
		} else {
			d.Actions = append(d.Actions, makeAction("local", "Production only"))
		}
		must(t, f.c.Save(f.ctx, *d))
		_, err = f.app.Call(f.ctx, "save_knowledge", application.Input{DatabaseID: "default", ID: "guide", Name: "Guide", Content: d.Actions[0].Title})
		must(t, err)
	}
	before, err := prod.c.Get("default")
	must(t, err)
	input := application.Input{DatabaseID: "default", ReleaseScope: catalog.ReleaseScope{Query: true, Actions: true, Views: true, Knowledge: true}}
	out, err := dev.app.Call(dev.ctx, "export_release", input)
	must(t, err)
	data, err := json.Marshal(out)
	must(t, err)
	if strings.Contains(string(data), dev.dir) || strings.Contains(string(data), "\"connection\"") {
		t.Fatal("exported deployment settings")
	}
	var pkg catalog.ReleasePackage
	must(t, json.Unmarshal(data, &pkg))
	input.ReleasePackage = &pkg
	for _, op := range []string{"export_release", "preview_release", "publish_release"} {
		if _, err := prod.app.Call(prod.readerContext(), op, input); err == nil {
			t.Fatal("reader could", op)
		}
	}
	server := api(t, prod)
	client := login(t, server.URL, "admin", "admin-test-password")
	call := func(op string, success bool) *catalog.ReleasePreview {
		t.Helper()
		status, body := request(t, client, "POST", server.URL+"/api/management/release", map[string]any{"action": op, "arguments": input})
		if (status == http.StatusOK) != success {
			t.Fatalf("%s status %d: %s", op, status, body)
		}
		if !success {
			return nil
		}
		var p catalog.ReleasePreview
		must(t, json.Unmarshal(body, &p))
		return &p
	}
	files := managementFiles(t, prod, "default")
	p := call("preview_release", true)
	if len(p.Issues) > 0 {
		t.Fatal(p.Issues)
	}
	statuses := map[string]string{}
	for _, c := range p.Changes {
		statuses[c.Kind+"/"+c.ID] = c.Status
	}
	if statuses["action/rename"] != "modified" || statuses["action/local"] != "target_only" || statuses["view/report"] != "added" || statuses["knowledge/guide"] != "modified" {
		t.Fatal(statuses)
	}
	call("publish_release", false)
	if !reflect.DeepEqual(files, managementFiles(t, prod, "default")) {
		t.Fatal("preview or rejected publish changed source")
	}
	input.Confirmation = p.Confirmation
	_, err = prod.app.Call(prod.ctx, "save_knowledge", application.Input{DatabaseID: "default", ID: "local", Name: "Local", Content: "Production only"})
	must(t, err)
	call("publish_release", false)
	p = call("preview_release", true)
	input.Confirmation = p.Confirmation
	conn, err := sql.Open("sqlite", before.Path)
	must(t, err)
	_, err = conn.Exec("ALTER TABLE items ADD COLUMN production_extra TEXT")
	must(t, err)
	must(t, conn.Close())
	call("publish_release", false)
	p = call("preview_release", true)
	input.Confirmation = p.Confirmation
	pkg.Actions.Definitions[0].Title = "Tampered"
	call("publish_release", false)
	pkg.Actions.Definitions[0].Title = "Release"
	if !call("publish_release", true).Applied {
		t.Fatal("not applied")
	}
	after, err := prod.c.Get("default")
	must(t, err)
	if after.Path != before.Path || after.Revision != before.Revision+1 || len(after.Actions) != 2 || after.Actions[0].Title != "Release" || after.Actions[1].Name != "local" || len(after.Views) != 1 {
		t.Fatal("unexpected target configuration")
	}
	for id, content := range map[string]string{"guide": "Release", "local": "Production only"} {
		out, err := prod.app.Call(prod.ctx, "get_knowledge", application.Input{DatabaseID: "default", ID: id})
		must(t, err)
		if out.(application.Knowledge).Content != content {
			t.Fatal(id)
		}
	}
	p = call("preview_release", true)
	for _, c := range p.Changes {
		if c.Status != "unchanged" && c.Status != "target_only" {
			t.Fatalf("not idempotent: %+v", c)
		}
	}
	input.Confirmation = p.Confirmation
	if call("publish_release", true).Applied {
		t.Fatal("no-op published")
	}
	files = managementFiles(t, prod, "default")
	pkg.Query.Tables[0].Columns = []string{"missing_column"}
	p = call("preview_release", true)
	if len(p.Issues) == 0 {
		t.Fatal("missing column passed")
	}
	input.Confirmation = p.Confirmation
	call("publish_release", false)
	if !reflect.DeepEqual(files, managementFiles(t, prod, "default")) {
		t.Fatal("incompatible package changed target")
	}
}

func TestReleaseQueryScopeAndTargetMaskingKey(t *testing.T) {
	dev, prod := setup(t), setup(t)
	for _, f := range []*fixture{dev, prod} {
		_, err := f.c.Discover(f.ctx, "default")
		must(t, err)
	}
	setItemMask(t, dev, "name", &store.Masking{Type: "hmac"})
	setItemMask(t, prod, "secret", &store.Masking{Type: "omit"})
	pkg, err := dev.c.ExportRelease(dev.ctx, "default", catalog.ReleaseScope{Query: true})
	must(t, err)
	if pkg.Query == nil || pkg.Views != nil || pkg.Actions != nil || pkg.Knowledge != nil {
		t.Fatal("incorrect export scope")
	}
	preview, err := prod.c.PublishRelease(prod.ctx, "default", pkg, "", false)
	must(t, err)
	if len(preview.Issues) > 0 {
		t.Fatal(preview.Issues)
	}
	_, err = prod.c.PublishRelease(prod.ctx, "default", pkg, preview.Confirmation, true)
	must(t, err)
	target, err := prod.c.Get("default")
	must(t, err)
	svc, err := prod.c.Open(prod.ctx, target)
	must(t, err)
	defer svc.Store.Close()
	result, err := svc.Query(prod.ctx, "SELECT name,secret FROM items WHERE id=1", 10, 10)
	must(t, err)
	if len(result.Rows) != 1 || len(result.Columns) != 1 || !strings.HasPrefix(fmt.Sprint(result.Rows[0]["name"]), "h1:") {
		t.Fatal(result)
	}
	sourceKey, err := dev.m.MaskingKey("default", false)
	must(t, err)
	targetKey, err := prod.m.MaskingKey("default", false)
	must(t, err)
	if bytes.Equal(sourceKey, targetKey) {
		t.Fatal("masking keys shared between environments")
	}
}
