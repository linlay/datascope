package platform_test

import (
	"bytes"
	"database/sql"
	"datascope-server/internal/application"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"datascope-server/internal/adminapi"
	"github.com/golang-jwt/jwt/v5"
	"github.com/xuri/excelize/v2"
)

func TestLocalWorkbookOwnerAndSave(t *testing.T) {
	const key = "local-workbook-test-signing-key"
	t.Run("file", func(t *testing.T) {
		keyfile := filepath.Join(t.TempDir(), "secret")
		must(t, os.WriteFile(keyfile, []byte(key), 0600))
		t.Setenv("ONLYOFFICE_JWT_SECRET", "")
		t.Setenv("ONLYOFFICE_JWT_SECRET_FILE", keyfile)
		checkWorkbookOwnerAndSave(t, key)
	})
	t.Run("environment", func(t *testing.T) {
		t.Setenv("ONLYOFFICE_JWT_SECRET", key)
		t.Setenv("ONLYOFFICE_JWT_SECRET_FILE", filepath.Join(t.TempDir(), "unmounted"))
		checkWorkbookOwnerAndSave(t, key)
	})
}

func checkWorkbookOwnerAndSave(t *testing.T, key string) {
	f := setup(t)
	workbook := excelize.NewFile()
	defer workbook.Close()
	must(t, workbook.SetCellValue("Sheet1", "A1", "saved"))
	content, err := workbook.WriteToBuffer()
	must(t, err)
	downloads := 0
	office := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cache/files/result.xlsx" {
			http.NotFound(w, r)
			return
		}
		downloads++
		w.Write(content.Bytes())
	}))
	defer office.Close()
	t.Setenv("DOCUMENTSERVER_PUBLIC_ORIGIN", office.URL)
	t.Setenv("DOCUMENTSERVER_INTERNAL_ORIGIN", office.URL)
	server := httptest.NewUnstartedServer(nil)
	t.Setenv("DATASCOPE_OFFICE_CALLBACK_BASE_URL", "http://"+server.Listener.Addr().String())
	server.Config.Handler = adminapi.PlatformHandler(f.app, http.NotFoundHandler())
	server.Start()
	defer server.Close()
	login := func(username, password string) *http.Client {
		jar, err := cookiejar.New(nil)
		must(t, err)
		c := &http.Client{Jar: jar}
		status, _ := request(t, c, "POST", server.URL+"/api/auth/login", map[string]string{"username": username, "password": password})
		if status != 200 {
			t.Fatal(status)
		}
		return c
	}
	owner := login("reader", "reader-test-password")
	other := login("admin", "admin-test-password")
	files := server.URL + "/api/personal-files"
	check := func(c *http.Client, method, path string, input any, want int) []byte {
		t.Helper()
		code, body := request(t, c, method, path, input)
		if code != want {
			t.Fatalf("%s: status %d, want %d", method, code, want)
		}
		return body
	}
	var file struct{ ID string }
	must(t, json.Unmarshal(check(owner, "POST", files+"?name=mine.xlsx", nil, 201), &file))
	path := files + "/" + file.ID
	check(other, "GET", path+"/download", nil, 404)
	check(other, "POST", path+"/editor-config", nil, 404)
	if bytes.Contains(check(other, "GET", files, nil, 200), []byte(file.ID)) {
		t.Fatal("exposed another owner's workbook")
	}
	var config struct {
		Document     struct{ Key, URL string }
		EditorConfig struct{ CallbackURL, Lang string }
	}
	checkLanguage := func(endpoint string) {
		t.Helper()
		for _, locale := range []struct{ query, want string }{{"", "zh"}, {"?lang=en", "en"}, {"?lang=zh-CN", "zh"}} {
			must(t, json.Unmarshal(check(owner, "POST", endpoint+locale.query, nil, 200), &config))
			if config.EditorConfig.Lang != locale.want {
				t.Fatalf("%s: language=%q, want %q", endpoint+locale.query, config.EditorConfig.Lang, locale.want)
			}
		}
	}
	checkLanguage(path + "/editor-config")
	must(t, json.Unmarshal(check(owner, "POST", path+"/editor-config", nil, 200), &config))
	check(http.DefaultClient, "GET", config.Document.URL, nil, 200)
	cb := map[string]any{"status": 2, "key": config.Document.Key, "url": office.URL + "/cache/files/result.xlsx"}
	callback := config.EditorConfig.CallbackURL
	check(http.DefaultClient, "POST", callback, cb, 403)
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"payload": cb}).SignedString([]byte(key))
	must(t, err)
	cb["token"] = signed
	cb["url"] = office.URL + "/cache/files/other.xlsx"
	check(http.DefaultClient, "POST", callback, cb, 403)
	cb["url"] = office.URL + "/cache/files/result.xlsx"
	check(http.DefaultClient, "POST", callback, cb, 200)
	check(http.DefaultClient, "POST", callback, cb, 200)
	if downloads != 1 {
		t.Fatalf("downloaded result %d times", downloads)
	}
	check(http.DefaultClient, "GET", config.Document.URL, nil, 404)
	if !bytes.Equal(check(owner, "GET", path+"/download", nil, 200), content.Bytes()) {
		t.Fatal("saved bytes differ")
	}
	var reopened struct{ Document struct{ Key, URL string } }
	must(t, json.Unmarshal(check(owner, "POST", path+"/editor-config", nil, 200), &reopened))
	if reopened.Document.Key == config.Document.Key || !bytes.Equal(check(http.DefaultClient, "GET", reopened.Document.URL, nil, 200), content.Bytes()) {
		t.Fatal("reopened stale workbook")
	}

	t.Run("database workbook", func(t *testing.T) {
		response, err := owner.Post(server.URL+"/api/databases/import?name=Budget&format=xlsx", "application/octet-stream", bytes.NewReader(content.Bytes()))
		must(t, err)
		defer response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("import status %d", response.StatusCode)
		}
		var source application.DatabaseView
		must(t, json.NewDecoder(response.Body).Decode(&source))
		if !source.Workbook {
			t.Fatal("missing workbook capability")
		}
		db, err := sql.Open("sqlite", source.Path)
		must(t, err)
		defer db.Close()
		base := server.URL + "/api/databases/" + source.ID + "/workbook"
		checkLanguage(base + "/editor-config")
		check(owner, "GET", files+"/source-"+source.ID+"/download", nil, 404)
		save := func() {
			must(t, json.Unmarshal(check(owner, "POST", base+"/editor-config", nil, 200), &config))
			cb := map[string]any{"status": 2, "key": config.Document.Key, "url": office.URL + "/cache/files/result.xlsx"}
			token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"payload": cb}).SignedString([]byte(key))
			must(t, err)
			cb["token"] = token
			check(http.DefaultClient, "POST", config.EditorConfig.CallbackURL, cb, 200)
		}
		must(t, workbook.SetCellValue("Sheet1", "A2", "updated"))
		content, err = workbook.WriteToBuffer()
		must(t, err)
		save()
		var value string
		must(t, db.QueryRow("SELECT saved FROM Sheet1").Scan(&value))
		if value != "updated" {
			t.Fatal(value)
		}
		must(t, workbook.SetCellValue("Sheet1", "A1", "incompatible"))
		content, err = workbook.WriteToBuffer()
		must(t, err)
		save()
		if !bytes.Contains(check(owner, "GET", base+"/status", nil, 200), []byte("Sheet1")) {
			t.Fatal("missing synchronization error")
		}
		must(t, db.QueryRow("SELECT saved FROM Sheet1").Scan(&value))
		if value != "updated" {
			t.Fatal("lost previously synchronized data")
		}
	})
	for _, format := range []string{"csv", "tsv"} {
		t.Run(format, func(t *testing.T) {
			input := "id,note,empty\n001,=2+2,\n,,\n"
			if format == "tsv" {
				input = strings.ReplaceAll(input, ",", "\t")
			}
			res, err := owner.Post(server.URL+"/api/databases/import?name=Text&format="+format, "application/octet-stream", strings.NewReader(input))
			must(t, err)
			defer res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatal(res.Status)
			}
			var source application.DatabaseView
			must(t, json.NewDecoder(res.Body).Decode(&source))
			if !source.Workbook {
				t.Fatal("missing workbook")
			}
			base := server.URL + "/api/databases/" + source.ID + "/workbook"
			must(t, json.Unmarshal(check(owner, "POST", base+"/editor-config", nil, 200), &config))
			data := check(http.DefaultClient, "GET", config.Document.URL, nil, 200)
			converted, err := excelize.OpenReader(bytes.NewReader(data))
			must(t, err)
			defer converted.Close()
			value, err := converted.GetCellValue("data", "A2")
			must(t, err)
			if value != "001" {
				t.Fatal(value)
			}
			value, err = converted.GetCellValue("data", "B2")
			must(t, err)
			formula, err := converted.GetCellFormula("data", "B2")
			must(t, err)
			if formula != "" || value != "=2+2" {
				t.Fatalf("expected literal text, got %q, formula %q", value, formula)
			}
			must(t, converted.SetCellStr("data", "B2", "changed"))
			content, err = converted.WriteToBuffer()
			must(t, err)
			cb := map[string]any{"status": 2, "key": config.Document.Key, "url": office.URL + "/cache/files/result.xlsx"}
			token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"payload": cb}).SignedString([]byte(key))
			must(t, err)
			cb["token"] = token
			check(http.DefaultClient, "POST", config.EditorConfig.CallbackURL, cb, 200)
			db, err := sql.Open("sqlite", source.Path)
			must(t, err)
			defer db.Close()
			var matches int
			must(t, db.QueryRow("SELECT COUNT(*) FROM data WHERE (id='001' AND note='changed' OR id='' AND note='') AND empty=''").Scan(&matches))
			if matches != 2 {
				t.Fatalf("unexpected synchronized rows: %d", matches)
			}
		})
	}
}

func TestLocalWorkbookUploadWithoutEditorConfig(t *testing.T) {
	f := setup(t)
	t.Setenv("DOCUMENTSERVER_PUBLIC_ORIGIN", "https://office.example")
	t.Setenv("DATASCOPE_OFFICE_CALLBACK_BASE_URL", "")
	server := httptest.NewServer(adminapi.PlatformHandler(f.app, http.NotFoundHandler()))
	defer server.Close()
	owner := login(t, server.URL, "reader", "reader-test-password")
	book := excelize.NewFile()
	defer book.Close()
	content, err := book.WriteToBuffer()
	must(t, err)
	files := server.URL + "/api/personal-files"
	req, err := http.NewRequest("PUT", files+"?name=uploaded.xlsx", bytes.NewReader(content.Bytes()))
	must(t, err)
	res, err := owner.Do(req)
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("upload status %d", res.StatusCode)
	}
	var file struct {
		ID               string
		EditorConfigured *bool
	}
	must(t, json.NewDecoder(res.Body).Decode(&file))
	if file.EditorConfigured == nil || *file.EditorConfigured {
		t.Fatal("upload should indicate that online editing is unavailable")
	}
	path := files + "/" + file.ID
	code, data := request(t, owner, "GET", path+"/download", nil)
	if code != 200 || !bytes.Equal(data, content.Bytes()) {
		t.Fatalf("download did not return the uploaded workbook (status %d)", code)
	}
	if code, _ := request(t, owner, "POST", path+"/editor-config", nil); code != 503 {
		t.Fatalf("editor status %d", code)
	}
}
