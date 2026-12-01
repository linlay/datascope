package platform_test

import (
	"bytes"
	"database/sql"
	"datascope-server/internal/application"
	"encoding/json"
	"github.com/xuri/excelize/v2"
	"io"
	"mime/multipart"
	"net/http"
	"testing"
)

func TestSourceWorkbookCollection(t *testing.T) {
	f := setup(t)
	srv := api(t, f)
	client := login(t, srv.URL, "admin", "admin-test-password")
	type upload struct{ title, col, value string }
	send := func(method, path string, want int, files ...upload) []byte {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		for _, file := range files {
			b := excelize.NewFile()
			must(t, b.SetCellValue("Sheet1", "A1", file.col))
			must(t, b.SetCellValue("Sheet1", "A2", file.value))
			part, err := form.CreateFormFile("files", file.title)
			must(t, err)
			must(t, b.Write(part))
			must(t, b.Close())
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
			t.Fatalf("%s: %d %s", path, res.StatusCode, data)
		}
		return data
	}
	a, b := upload{"orders.xlsx", "id", "1"}, upload{"customers.xlsx", "id", "1"}
	var preview []struct{ Tables []string }
	must(t, json.Unmarshal(send("POST", "/api/databases/import?name=Collection&preview=1", 200, a, b), &preview))
	if len(preview) != 2 || preview[0].Tables[0] != "orders__Sheet1" {
		t.Fatalf("unexpected preview: %#v", preview)
	}
	var source application.DatabaseView
	must(t, json.Unmarshal(send("POST", "/api/databases/import?name=Collection", 200, a, b), &source))
	base := "/api/databases/" + source.ID + "/workbooks"
	code, data := request(t, client, "GET", srv.URL+base, nil)
	var books []struct {
		ID, Title string
		Tables    []string
	}
	must(t, json.Unmarshal(data, &books))
	if code != 200 || len(books) != 2 || books[1].Tables[0] != "customers__Sheet1" {
		t.Fatalf("list %d %s", code, data)
	}
	db, err := sql.Open("sqlite", source.Path)
	must(t, err)
	defer db.Close()
	check := func(db *sql.DB, query, want string) {
		t.Helper()
		var value string
		must(t, db.QueryRow(query).Scan(&value))
		if value != want {
			t.Fatalf("%s: %s", query, value)
		}
	}
	check(db, "SELECT orders__Sheet1.id FROM orders__Sheet1 JOIN customers__Sheet1 USING(id)", "1")
	code, data = request(t, client, "GET", srv.URL+"/api/databases/"+source.ID+"/tables/customers__Sheet1/rows", nil)
	if code != 200 || !bytes.Contains(data, []byte(`"id":"1"`)) {
		t.Fatalf("browse %d %s", code, data)
	}
	send("PUT", base+"/"+books[1].ID, 200, upload{"renamed.xlsx", "id", "2"})
	send("PUT", base+"/"+books[1].ID, 400, upload{"bad.xlsx", "changed", "3"})
	check(db, "SELECT a.id||b.id FROM orders__Sheet1 a,customers__Sheet1 b", "12")
	send("POST", base, 400, upload{"extra.xlsx", "id", "3"}, a)
	check(db, "SELECT count(*) FROM sqlite_master WHERE name='extra__Sheet1'", "0")
	// The legacy raw upload uses the worksheet name directly. Its SQL view must
	// still resolve after append and after replacing its original workbook.
	old := excelize.NewFile()
	defer old.Close()
	must(t, old.SetCellValue("Sheet1", "A1", "id"))
	must(t, old.SetCellValue("Sheet1", "A2", "original"))
	content, err := old.WriteToBuffer()
	must(t, err)
	res, err := client.Post(srv.URL+"/api/databases/import?name=Legacy&format=xlsx", "application/octet-stream", content)
	must(t, err)
	defer res.Body.Close()
	var legacy application.DatabaseView
	must(t, json.NewDecoder(res.Body).Decode(&legacy))
	legacyDB, err := sql.Open("sqlite", legacy.Path)
	must(t, err)
	defer legacyDB.Close()
	_, err = legacyDB.Exec("CREATE VIEW original_view AS SELECT id FROM Sheet1")
	must(t, err)
	path := "/api/databases/" + legacy.ID + "/workbooks"
	send("POST", path, 200, a)
	check(legacyDB, "SELECT id FROM original_view", "original")
	send("PUT", path+"/source-"+legacy.ID, 200, upload{"replacement.xlsx", "id", "updated"})
	check(legacyDB, "SELECT id FROM original_view", "updated")
	check(legacyDB, "SELECT id FROM orders__Sheet1", "1")
	send("PUT", path+"/"+books[0].ID, 400, b)
}
