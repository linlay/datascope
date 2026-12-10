package adminapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"datascope-server/internal/management"
	"github.com/golang-jwt/jwt/v5"
)

func TestWorkbookEditorCollaboratorName(t *testing.T) {
	office := &workbookOffice{secret: []byte("workbook-editor-test-key")}
	for _, tc := range []struct{ name, want string }{
		{" 张三 ", "张三"},
		{"", "10086"},
		{"  ", "10086"},
	} {
		user := management.User{ID: 7, Name: tc.name, Username: "10086"}
		response := httptest.NewRecorder()
		if err := office.editor(response, workbookInfo{ID: "book"}, user, "zh"); err != nil {
			t.Fatal(err)
		}
		var config struct {
			EditorConfig struct{ User struct{ ID, Name string } }
		}
		if err := json.Unmarshal(response.Body.Bytes(), &config); err != nil {
			t.Fatal(err)
		}
		if got := config.EditorConfig.User; got.ID != "7" || got.Name != tc.want {
			t.Errorf("name %q: got user %+v, want ID 7 and name %q", tc.name, got, tc.want)
		}
	}
}

func TestWorkbookEditorLanguageIsSigned(t *testing.T) {
	office := &workbookOffice{secret: []byte("workbook-language-test-key"), callbackBase: "https://datascope.test", public: "https://office.test"}
	for _, test := range []struct{ language, want string }{{"", "zh"}, {"zh-CN", "zh"}, {"zh", "zh"}, {"en", "en"}, {"unsupported", "zh"}} {
		t.Run(test.language, func(t *testing.T) {
			response := httptest.NewRecorder()
			if err := office.editor(response, workbookInfo{ID: "book", Title: "Budget"}, management.User{ID: 1, Username: "editor"}, test.language); err != nil {
				t.Fatal(err)
			}
			var config struct {
				Token        string `json:"token"`
				EditorConfig struct {
					Lang string `json:"lang"`
				} `json:"editorConfig"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &config); err != nil {
				t.Fatal(err)
			}
			if config.EditorConfig.Lang != test.want {
				t.Fatalf("language=%q, want %q", config.EditorConfig.Lang, test.want)
			}
			token, err := jwt.Parse(config.Token, func(*jwt.Token) (any, error) { return office.secret, nil }, jwt.WithValidMethods([]string{"HS256"}))
			if err != nil {
				t.Fatal(err)
			}
			claims := token.Claims.(jwt.MapClaims)
			if got := claims["editorConfig"].(map[string]any)["lang"]; got != test.want {
				t.Fatalf("signed language=%v, want %s", got, test.want)
			}
		})
	}
}
