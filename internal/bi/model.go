package bi

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
)

// Models are installed by the operator. Page authors select stable binding IDs.
type Choice struct {
	NativeDate   bool   `json:"-"`
	DateEligible bool   `json:"dateEligible,omitempty"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Unit         string `json:"unit,omitempty"`
	Expr         string `json:"expr,omitempty"`
	Label        string `json:"label,omitempty"`
}
type Model struct {
	DateField  string   `json:"date_field,omitempty"`
	DateName   string   `json:"date_name,omitempty"`
	Database   string   `json:"database"`
	Name       string   `json:"name"`
	Filter     string   `json:"filter"`
	Dimensions []Choice `json:"dimensions"`
	Metrics    []Choice `json:"metrics"`
	Options    string   `json:"options"`
	Group      string   `json:"group"`
	Details    string   `json:"details"`
	Lines      string   `json:"lines"`
}

func (m Model) SupportsDates() bool {
	if m.DateField == "" || m.Group == "" {
		return false
	}
	for _, query := range []string{m.Group, m.Options, m.Details, m.Lines} {
		if query != "" && !strings.Contains(query, "{date_range}") {
			return false
		}
	}
	return true
}

var ErrDisabled = errors.New("此库没有专用 BI 模型")

func Load(id string) (Model, error) {
	var m Model
	path := os.Getenv("DATASCOPE_BI_MODEL")
	if path == "" {
		return m, ErrDisabled
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &m) != nil || len(m.Dimensions) == 0 || len(m.Metrics) == 0 {
		return m, errors.New("BI 数据绑定配置不可用")
	}
	if id != m.Database {
		return m, ErrDisabled
	}
	return m, nil
}
