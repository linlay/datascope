package managementmcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"datascope-server/internal/application"
	"datascope-server/internal/catalog"
)

// MCP carries the bytes inline. Only the catalog chooses a server-side path.
func decodeFileImport(args map[string]json.RawMessage) (application.Input, error) {
	var name, format, content string
	if err := json.Unmarshal(args["name"], &name); err != nil || strings.TrimSpace(name) == "" {
		return application.Input{}, errors.New("需要数据源名称 name")
	}
	if err := json.Unmarshal(args["format"], &format); err != nil || !catalog.SupportsImportFormat(format) {
		return application.Input{}, errors.New("format 必须为 " + strings.Join(catalog.ImportFormats, ", "))
	}
	if err := json.Unmarshal(args["content_base64"], &content); err != nil || content == "" {
		return application.Input{}, errors.New("content_base64 需要非空的标准 Base64 文件内容")
	}
	limitErr := errors.New("文件不能超过 20 MiB")
	if len(content) > base64.StdEncoding.EncodedLen(catalog.MaxImportFileBytes) {
		return application.Input{}, limitErr
	}
	data, err := base64.StdEncoding.Strict().DecodeString(content)
	if err != nil || len(data) == 0 {
		return application.Input{}, errors.New("content_base64 不是有效的 Base64 文件内容")
	}
	if len(data) > catalog.MaxImportFileBytes {
		return application.Input{}, limitErr
	}
	in := application.Input{}
	for key, dst := range map[string]*string{"organization_id": &in.OrganizationID, "request_id": &in.RequestID} {
		if raw := args[key]; raw != nil {
			if err := json.Unmarshal(raw, dst); err != nil {
				return in, err
			}
		}
	}
	return application.Input{RequestID: in.RequestID, OrganizationID: in.OrganizationID, Database: &catalog.Database{Name: strings.TrimSpace(name)}, Kind: format, Upload: bytes.NewReader(data)}, nil
}
