package store

import (
	"errors"
	"regexp"
	"strings"
)

type BIField struct {
	Role               string `json:"role,omitempty" yaml:"role,omitempty"`
	DefaultAggregation string `json:"default_aggregation,omitempty" yaml:"defaultAggregation,omitempty"`
	Format             string `json:"format,omitempty" yaml:"format,omitempty"`
}

var numericType = regexp.MustCompile(`(?i)^(tinyint|smallint|mediumint|bigint|int[248]?|integer|decimal|numeric|number|real|float[48]?|double|money)(\b|\()`)
var nativeDateType = regexp.MustCompile(`(?i)^(date|datetime|timestamp)`)
var textDateType = regexp.MustCompile(`(?i)^(char|nchar|character|n?varchar2?|(?:tiny|medium|long)?text|n?clob)\b`)

var identifierName = regexp.MustCompile(`(?i)(^|_)(id|no|code|number)$|编号$|编码$|标识码$`)
var dateName = regexp.MustCompile(`(?i)(^|_)(date|time|datetime|timestamp|at)$|日期$|时间$`)
var camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func (c Column) NumericBIField() bool { return numericType.MatchString(strings.TrimSpace(c.Type)) }
func (c Column) NativeBIDate() bool   { return nativeDateType.MatchString(strings.TrimSpace(c.Type)) }
func (c Column) CanBindBIDate() bool {
	return c.NativeBIDate() || textDateType.MatchString(strings.TrimSpace(c.Type))
}

func (c Column) ResolveBI(model BIField) (BIField, error) {
	name := camelBoundary.ReplaceAllString(c.Name, "${1}_${2}")
	if model.Role == "" {
		switch {
		case c.PrimaryKey || c.References != "" || identifierName.MatchString(name) || identifierName.MatchString(c.DisplayName):
			model.Role = "identifier"
		case c.NativeBIDate() || c.CanBindBIDate() && (dateName.MatchString(name) || dateName.MatchString(c.DisplayName)):
			model.Role = "date"
		case c.NumericBIField():
			model.Role = "measure"
		default:
			model.Role = "dimension"
		}
	}
	switch model.Role {
	case "measure":
		if !c.NumericBIField() {
			return BIField{}, errors.New("度量需要数值字段")
		}
	case "date":
		if !c.CanBindBIDate() {
			return BIField{}, errors.New("日期角色需要日期或文本字段")
		}
	case "identifier", "dimension":
	default:
		return BIField{}, errors.New("未知的 BI 业务角色")
	}
	if model.DefaultAggregation == "" {
		model.DefaultAggregation = "distinct"
		if model.Role == "measure" {
			model.DefaultAggregation = "sum"
		}
	}
	switch model.DefaultAggregation {
	case "distinct":
	case "sum", "avg", "min", "max":
		if model.Role != "measure" {
			return BIField{}, errors.New("数值聚合需要度量角色")
		}
	default:
		return BIField{}, errors.New("未知的 BI 默认聚合")
	}
	switch model.Format {
	case "":
	case "isoDate", "yearMonth":
		if model.Role != "date" {
			return BIField{}, errors.New("日期显示格式需要日期角色")
		}
	case "integer", "decimal2", "percent", "cny":
		if !c.NumericBIField() || model.Role == "identifier" {
			return BIField{}, errors.New("数值显示格式需要非标识符的数值字段")
		}
	default:
		return BIField{}, errors.New("未知的 BI 显示格式")
	}
	return model, nil
}
