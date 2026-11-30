package platform_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"datascope-server/internal/adminapi"
	"github.com/golang-jwt/jwt/v5"
	"github.com/xuri/excelize/v2"
)

func TestLocalWorkbookOwnerAndSave(t *testing.T) {
	f := setup(t)
	const key = "local-workbook-test-signing-key"
	keyfile := filepath.Join(t.TempDir(), "secret")
	must(t, os.WriteFile(keyfile, []byte(key), 0600))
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
	t.Setenv("ONLYOFFICE_JWT_SECRET_FILE", keyfile)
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
		EditorConfig struct{ CallbackURL string }
	}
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
}
