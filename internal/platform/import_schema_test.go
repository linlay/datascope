package platform_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"testing"

	"datascope-server/internal/application"
	"datascope-server/internal/management"
	"datascope-server/internal/mcpserver"
	"datascope-server/internal/rewrite"
	"datascope-server/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xuri/excelize/v2"
)

func TestEditableImportSchema(t *testing.T) {
	f := setup(t)
	srv := api(t, f)
	client := login(t, srv.URL, "admin", "admin-test-password")
	send := func(method, path, filename string, content []byte, schema [][]management.ImportTable, want int, field ...string) []byte {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		// Put schema after the file to verify multipart ordering is immaterial.
		key := "files"
		if len(field) > 0 {
			key = field[0]
		}
		part, err := form.CreateFormFile(key, filename)
		must(t, err)
		_, err = part.Write(content)
		must(t, err)
		if schema != nil {
			encoded, err := json.Marshal(schema)
			must(t, err)
			must(t, form.WriteField("schema", string(encoded)))
		}
		must(t, form.Close())
		req, err := http.NewRequest(method, srv.URL+path, &body)
		must(t, err)
		req.Header.Set("Content-Type", form.FormDataContentType())
		res, err := client.Do(req)
		must(t, err)
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		must(t, err)
		if res.StatusCode != want {
			t.Fatalf("%s: got %d want %d: %s", path, res.StatusCode, want, data)
		}
		return data
	}
	checkComments := func(source, table string, want map[string]string) {
		t.Helper()
		d, err := f.c.Get(source)
		must(t, err)
		st, err := f.c.OpenStore(f.ctx, d)
		must(t, err)
		names, err := st.TableNames(f.ctx)
		st.Close()
		must(t, err)
		d.Config.Tables = nil
		for _, name := range names {
			enabled := name == table
			d.Config.Tables = append(d.Config.Tables, &rewrite.Policy{Table: name, Scheme: "NONE", Passthrough: true, Enabled: &enabled})
		}
		svc, err := f.c.Open(f.ctx, d)
		must(t, err)
		defer svc.Store.Close()
		server := mcpserver.New(svc, mcpserver.Options{DefaultUserID: 1})
		left, right := mcp.NewInMemoryTransports()
		ss, err := server.Connect(f.ctx, left, nil)
		must(t, err)
		defer ss.Close()
		client := mcp.NewClient(&mcp.Implementation{Name: "import-test", Version: "1"}, nil)
		session, err := client.Connect(f.ctx, right, nil)
		must(t, err)
		defer session.Close()
		result, err := session.CallTool(f.ctx, &mcp.CallToolParams{Name: "describe_table", Arguments: map[string]any{"table": table}})
		must(t, err)
		if result.IsError {
			t.Fatalf("describe_table: %v", result.Content)
		}
		data, err := json.Marshal(result.StructuredContent)
		must(t, err)
		var schema store.TableSchema
		must(t, json.Unmarshal(data, &schema))
		got := map[string]string{}
		for _, col := range schema.Columns {
			got[col.Name] = col.Comment
		}
		for name, comment := range want {
			if actual, ok := got[name]; !ok || actual != comment {
				t.Fatalf("%s.%s: got %q, want %q", table, name, actual, comment)
			}
		}
	}
	var preview []struct{ Schema []management.ImportTable }
	csv := []byte("编号,Customer ID,金额,有效,日期\n001,C01,12.5,true,2026-12-02\n002,C02,,0,\n")
	create := "/api/databases/import?name=Mapped"
	must(t, json.Unmarshal(send("POST", create+"&preview=1", "订单.csv", csv, nil, 200), &preview))
	if len(preview) != 1 || preview[0].Schema[0].Name != "data" || preview[0].Schema[0].Columns[0].Name != "c_001" || preview[0].Schema[0].Columns[1].Name != "customer_id" {
		t.Fatalf("unexpected default mapping: %#v", preview)
	}
	plan := preview[0].Schema
	plan[0].Name = "orders"
	plan[0].Columns[0].Name = "code"
	plan[0].Columns[2].Name = "amount"
	plan[0].Columns[2].Type = "REAL"
	plan[0].Columns[2].Comment = "实收金额（元）"
	plan[0].Columns[3].Name = "active"
	plan[0].Columns[3].Type = "BOOLEAN"
	plan[0].Columns[4].Name = "created_on"
	plan[0].Columns[4].Type = "DATE"
	var source application.DatabaseView
	must(t, json.Unmarshal(send("POST", create, "订单.csv", csv, [][]management.ImportTable{plan}, 200), &source))
	db, err := sql.Open("sqlite", source.Path)
	must(t, err)
	defer db.Close()
	check := func(query string, want int) {
		t.Helper()
		var count int
		must(t, db.QueryRow(query).Scan(&count))
		if count != want {
			t.Fatalf("%s: got %d want %d", query, count, want)
		}
	}
	check("SELECT count(*) FROM orders WHERE code='001' AND typeof(code)='text' AND typeof(amount)='real' AND amount=12.5 AND active=1 AND created_on='2026-12-02'", 1)
	check("SELECT count(*) FROM orders WHERE code='002' AND amount IS NULL AND active=0 AND created_on IS NULL", 1)
	check("SELECT count(*) FROM pragma_table_info('orders') WHERE (name='amount' AND type='REAL') OR (name='active' AND type='INTEGER')", 2)
	base := "/api/databases/" + source.ID + "/workbooks"
	_, data := request(t, client, "GET", srv.URL+base, nil)
	var books []struct{ ID string }
	must(t, json.Unmarshal(data, &books))
	// A replacement file with a different name retains the persisted mapping.
	send("PUT", base+"/"+books[0].ID, "renamed.tsv", []byte("编号\tCustomer ID\t金额\t有效\t日期\n003\tC03\t9.25\tfalse\t2026-12-03\n"), nil, 200)
	check("SELECT count(*) FROM orders WHERE code='003' AND amount=9.25 AND active=0", 1)
	send("PUT", base+"/"+books[0].ID, "invalid.csv", []byte("编号,Customer ID,金额,有效,日期\n004,C04,oops,true,2026-12-03\n"), nil, 400)
	check("SELECT count(*) FROM orders WHERE code='003' AND amount=9.25", 1)
	checkComments(source.ID, "orders", map[string]string{"amount": "实收金额（元）", "code": ""})
	// Append preview avoids existing SQL names, and append applies its edited schema.
	must(t, json.Unmarshal(send("POST", base+"?preview=1", "订单.csv", csv, nil, 200), &preview))
	appendPlan := preview[0].Schema
	appendPlan[0].Name = "archived_orders"
	send("POST", base, "订单.csv", csv, [][]management.ImportTable{appendPlan}, 200)
	check("SELECT count(*) FROM archived_orders", 2)
	// The new Excel dialog sends editable worksheet text through the upload flow.
	draft := []byte("Code\tName\n")
	must(t, json.Unmarshal(send("POST", base+"?preview=1", "blank.xlsx", draft, nil, 200, "worksheet_tsv"), &preview))
	draftPlan := preview[0].Schema
	draftPlan[0].Name = "new_sheet"
	draftPlan[0].Columns[0].Comment = "  客户编号  "
	send("POST", base, "blank.xlsx", draft, [][]management.ImportTable{draftPlan}, 200, "worksheet_tsv")
	check("SELECT count(*) FROM new_sheet", 0)
	check("SELECT count(*) FROM pragma_table_info('new_sheet') WHERE name IN ('code','name')", 2)
	checkComments(source.ID, "new_sheet", map[string]string{"code": "客户编号", "name": ""})
	var draftSource application.DatabaseView
	must(t, json.Unmarshal(send("POST", "/api/databases/import?name=Draft", "draft.xlsx", []byte("code\n001\n"), nil, 200, "worksheet_tsv"), &draftSource))
	draftDB, err := sql.Open("sqlite", draftSource.Path)
	must(t, err)
	defer draftDB.Close()
	var code string
	must(t, draftDB.QueryRow("SELECT code FROM data").Scan(&code))
	if code != "001" {
		t.Fatalf("draft cell changed: %q", code)
	}
	before, err := filepath.Glob(filepath.Join(f.c.LocalSQLiteRoot(), "upload-*"))
	must(t, err)
	invalid := []management.ImportTable{{Source: "data", Name: "bad", Columns: []management.ImportColumn{{Source: "id", Name: "id", Type: "INTEGER"}}}}
	send("POST", create, "bad.csv", []byte("id\n9223372036854775808\n"), [][]management.ImportTable{invalid}, 400)
	invalid[0].Columns[0].Type = "TEXT); DROP TABLE orders; --"
	send("POST", create, "bad.csv", []byte("id\n1\n"), [][]management.ImportTable{invalid}, 400)
	invalid[0].Columns[0].Type = "TEXT"
	invalid[0].Columns[0].Name = "select"
	send("POST", create, "bad.csv", []byte("id\n1\n"), [][]management.ImportTable{invalid}, 400)
	after, err := filepath.Glob(filepath.Join(f.c.LocalSQLiteRoot(), "upload-*"))
	must(t, err)
	if len(before) != len(after) {
		t.Fatal("failed mapped import left a database file")
	}
	// JSON preview and final import share the same editable schema contract.
	jsonData := []byte(`[{"编号":"001","amount":2.5},{"编号":"002"}]`)
	must(t, json.Unmarshal(send("POST", create+"&preview=1", "记录.json", jsonData, nil, 200), &preview))
	jsonPlan := preview[0].Schema
	jsonPlan[0].Name = "records"
	jsonPlan[0].Columns[0].Type = "REAL"
	jsonPlan[0].Columns[1].Name = "code"
	jsonPlan[0].Columns[1].Comment = "订单编号"
	var jsonSource application.DatabaseView
	must(t, json.Unmarshal(send("POST", create, "记录.json", jsonData, [][]management.ImportTable{jsonPlan}, 200), &jsonSource))
	checkComments(jsonSource.ID, "records", map[string]string{"code": "订单编号"})
	jsonDB, err := sql.Open("sqlite", jsonSource.Path)
	must(t, err)
	defer jsonDB.Close()
	var count int
	must(t, jsonDB.QueryRow("SELECT count(*) FROM records WHERE code='001' AND amount=2.5 AND typeof(amount)='real'").Scan(&count))
	if count != 1 {
		t.Fatal("JSON mapping was not applied")
	}
	// XLSX: preserve source sheet names and ignore truly empty visible sheets.
	book := excelize.NewFile()
	defer book.Close()
	must(t, book.SetSheetName("Sheet1", "明细"))
	_, err = book.NewSheet("Empty")
	must(t, err)
	must(t, book.SetCellValue("明细", "A1", "编号"))
	must(t, book.SetCellValue("明细", "A2", "001"))
	content, err := book.WriteToBuffer()
	must(t, err)
	must(t, json.Unmarshal(send("POST", create+"&preview=1", "订单.xlsx", content.Bytes(), nil, 200), &preview))
	if preview[0].Schema[0].Name != "t_001" {
		t.Fatalf("Chinese table did not use fallback: %#v", preview)
	}
	preview[0].Schema[0].Columns[0].Comment = "员工编号"
	var workbook application.DatabaseView
	must(t, json.Unmarshal(send("POST", create, "订单.xlsx", content.Bytes(), [][]management.ImportTable{preview[0].Schema}, 200), &workbook))
	checkComments(workbook.ID, "t_001", map[string]string{"c_001": "员工编号"})
}
