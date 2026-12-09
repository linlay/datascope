package platform_test

import (
	"bytes"
	"database/sql"
	"datascope-server/internal/application"
	"encoding/csv"
	"encoding/json"
	"github.com/xuri/excelize/v2"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

func TestLargeSourceWorkbookUpload(t *testing.T) {
	f := setup(t)
	srv := api(t, f)
	client := login(t, srv.URL, "admin", "admin-test-password")
	res, err := client.Post(srv.URL+"/api/databases/import?name=LargeUpload&format=csv", "application/octet-stream", strings.NewReader("id\n1\n"))
	must(t, err)
	var source application.DatabaseView
	must(t, json.NewDecoder(res.Body).Decode(&source))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("create source: %d", res.StatusCode)
	}
	book := excelize.NewFile()
	defer book.Close()
	must(t, book.SetCellStr("Sheet1", "A1", "content"))
	random := rand.New(rand.NewPCG(1, 2))
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/"
	for row := 2; row <= 129; row++ {
		cell, err := excelize.CoordinatesToCellName(1, row)
		must(t, err)
		value := make([]byte, 16384)
		for i := range value {
			value[i] = alphabet[random.IntN(len(alphabet))]
		}
		must(t, book.SetCellStr("Sheet1", cell, string(value)))
	}
	content, err := book.WriteToBuffer()
	must(t, err)
	if content.Len() <= 1<<20 {
		t.Fatal("regression workbook must exceed the ordinary audit request limit")
	}
	base := "/api/databases/" + source.ID + "/workbooks"
	for _, path := range []string{base + "?preview=1", base} {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("files", "large.xlsx")
		must(t, err)
		_, err = part.Write(content.Bytes())
		must(t, err)
		must(t, form.Close())
		res, err := client.Post(srv.URL+path, form.FormDataContentType(), &body)
		must(t, err)
		response, err := io.ReadAll(res.Body)
		res.Body.Close()
		must(t, err)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", path, res.StatusCode, response)
		}
		_, listed := request(t, client, "GET", srv.URL+base, nil)
		var books []struct{ ID string }
		must(t, json.Unmarshal(listed, &books))
		want := 1
		if path == base {
			want = 2
		}
		if len(books) != want {
			t.Fatalf("%s: got %d workbooks, want %d", path, len(books), want)
		}
	}
	db, err := sql.Open("sqlite", source.Path)
	must(t, err)
	defer db.Close()
	var count int
	must(t, db.QueryRow("SELECT count(*) FROM large__Sheet1 WHERE length(content)=16384").Scan(&count))
	if count != 128 {
		t.Fatalf("large upload rows: %d", count)
	}
}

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
			if strings.HasSuffix(strings.ToLower(file.title), ".csv") || strings.HasSuffix(strings.ToLower(file.title), ".tsv") {
				part, err := form.CreateFormFile("files", file.title)
				must(t, err)
				writer := csv.NewWriter(part)
				if strings.HasSuffix(strings.ToLower(file.title), ".tsv") {
					writer.Comma = '\t'
				}
				must(t, writer.Write([]string{file.col}))
				must(t, writer.Write([]string{file.value}))
				writer.Flush()
				must(t, writer.Error())
				continue
			}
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
	c, d := upload{"codes.CSV", "id", "001"}, upload{"notes.tsv", "id", "=1+1"}
	var preview []struct{ Tables []string }
	must(t, json.Unmarshal(send("POST", "/api/databases/import?name=Collection&preview=1", 200, a, b, c, d), &preview))
	if len(preview) != 4 || preview[0].Tables[0] != "orders__Sheet1" || preview[2].Tables[0] != "codes__data" {
		t.Fatalf("unexpected preview: %#v", preview)
	}
	var source application.DatabaseView
	must(t, json.Unmarshal(send("POST", "/api/databases/import?name=Collection", 200, a, b, c, d), &source))
	freshCode, freshData := request(t, client, "GET", srv.URL+"/api/databases/"+source.ID+"/freshness", nil)
	var fresh []struct {
		Title, At string
		Stale     bool
	}
	must(t, json.Unmarshal(freshData, &fresh))
	if freshCode != 200 || len(fresh) != 4 || fresh[0].At == "" || fresh[0].Stale {
		t.Fatalf("freshness %d %s", freshCode, freshData)
	}
	base := "/api/databases/" + source.ID + "/workbooks"
	code, data := request(t, client, "GET", srv.URL+base, nil)
	var books []struct {
		ID, Title string
		SyncedAt  string `json:"synced_at"`
		Tables    []string
	}
	must(t, json.Unmarshal(data, &books))
	if code != 200 || len(books) != 4 || books[1].Tables[0] != "customers__Sheet1" {
		t.Fatalf("list %d %s", code, data)
	}
	syncTimes := map[string]string{}
	for _, item := range fresh {
		syncTimes[item.Title] = item.At
	}
	for _, book := range books {
		if book.SyncedAt == "" || book.SyncedAt != syncTimes[book.Title] {
			t.Fatalf("missing or incorrect sync time for %s: %s", book.Title, book.SyncedAt)
		}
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
	check(db, "SELECT id FROM codes__data", "001")
	check(db, "SELECT id FROM notes__data", "=1+1")
	code, data = request(t, client, "GET", srv.URL+"/api/databases/"+source.ID+"/tables/customers__Sheet1/rows", nil)
	if code != 200 || !bytes.Contains(data, []byte(`"id":"1"`)) {
		t.Fatalf("browse %d %s", code, data)
	}
	send("PUT", base+"/"+books[1].ID, 200, upload{"renamed.xlsx", "id", "2"})
	send("PUT", base+"/"+books[1].ID, 400, upload{"bad.xlsx", "changed", "3"})
	check(db, "SELECT a.id||b.id FROM orders__Sheet1 a,customers__Sheet1 b", "12")
	send("POST", base, 400, upload{"extra.xlsx", "id", "3"}, a)
	check(db, "SELECT count(*) FROM sqlite_master WHERE name='extra__Sheet1'", "0")
	// Text formats can replace a single XLSX sheet without changing its SQL name.
	send("PUT", base+"/"+books[1].ID, 200, upload{"renamed.csv", "id", "003"})
	send("PUT", base+"/"+books[1].ID, 400, upload{"bad.tsv", "changed", "4"})
	check(db, "SELECT id FROM customers__Sheet1", "003")
	send("PUT", base+"/"+books[2].ID, 200, upload{"replacement.tsv", "id", "004"})
	check(db, "SELECT id FROM codes__data", "004")
	send("PUT", base+"/"+books[2].ID, 400, c, d)
	send("POST", base, 400, upload{"invalid.csv", "id", "\xff"})
	send("POST", base, 400, upload{"extra.csv", "id", "3"}, a)
	check(db, "SELECT count(*) FROM sqlite_master WHERE name='extra__data'", "0")
	send("POST", base, 200, upload{"added.csv", "id", "005"}, upload{"other.tsv", "id", "006"})
	check(db, "SELECT id FROM added__data", "005")
	check(db, "SELECT id FROM other__data", "006")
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
