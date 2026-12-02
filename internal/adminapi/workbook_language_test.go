package adminapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"datascope-server/internal/management"
	"github.com/golang-jwt/jwt/v5"
)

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
