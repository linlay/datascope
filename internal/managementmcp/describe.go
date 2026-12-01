package managementmcp

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"sync"

	"datascope-server/internal/application"
	"datascope-server/internal/catalog"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var toolNames = []string{"datascope_query", "datascope_manage", "datascope_inspect"}

type describeInput struct {
	Tool     string `json:"tool,omitempty" jsonschema:"管理工具名，可省略以列出所有工具的动作"`
	Resource string `json:"resourceType,omitempty" jsonschema:"资源类型，例如 database"`
	Action   string `json:"action,omitempty" jsonschema:"动作名，例如 import_file。三个筛选条件齐全时返回 args 的 JSON Schema"`
}

type operationInfo struct {
	Tool       string             `json:"tool"`
	Resource   string             `json:"resourceType"`
	Action     string             `json:"action"`
	ArgsSchema *jsonschema.Schema `json:"argsSchema,omitempty"`
}

func addDescribeTool(server *mcp.Server, app *application.Service) {
	mcp.AddTool(server, &mcp.Tool{Name: "datascope_describe", Description: "列出管理工具支持的资源与动作。用 tool、resourceType、action 精确查询一次调用的 args JSON Schema（含嵌套字段、必填项和参数类型）。", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in describeInput) (*mcp.CallToolResult, any, error) {
		if _, err := currentUser(ctx, req, app); err != nil {
			return nil, nil, err
		}
		entries, err := describe(in)
		return nil, map[string]any{"operations": entries}, err
	})
}

func describe(in describeInput) ([]operationInfo, error) {
	var result []operationInfo
	for _, tool := range toolNames {
		if in.Tool != "" && in.Tool != tool {
			continue
		}
		for _, op := range operations[tool] {
			if (in.Resource != "" && in.Resource != op.resource) || (in.Action != "" && in.Action != op.action) {
				continue
			}
			info := operationInfo{Tool: tool, Resource: op.resource, Action: op.action}
			if in.Tool != "" && in.Resource != "" && in.Action != "" {
				schema, err := argsSchema(op)
				if err != nil {
					return nil, err
				}
				info.ArgsSchema = schema
			}
			result = append(result, info)
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("没有匹配的管理动作：%s %s.%s", in.Tool, in.Resource, in.Action)
	}
	return result, nil
}

// Go marshaling tags describe stored/output records. On input the decoder uses
// the operation's requirements; a field without omitempty can still be omitted.
func clearOutputRequirements(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	s.Required = nil
	for _, child := range s.Properties {
		clearOutputRequirements(child)
	}
	clearOutputRequirements(s.Items)
	clearOutputRequirements(s.AdditionalProperties)
}

var inputFields = sync.OnceValues(func() (map[string]*jsonschema.Schema, error) {
	schema, err := jsonschema.For[application.Input](nil)
	if err != nil {
		return nil, err
	}
	clearOutputRequirements(schema)
	fields := schema.Properties
	formats := make([]any, len(catalog.ImportFormats))
	for i, format := range catalog.ImportFormats {
		formats[i] = format
	}
	fields["format"] = &jsonschema.Schema{Type: "string", Enum: formats}
	fields["content_base64"] = &jsonschema.Schema{Type: "string", ContentEncoding: "base64", MinLength: jsonschema.Ptr(1), MaxLength: jsonschema.Ptr(base64.StdEncoding.EncodedLen(catalog.MaxImportFileBytes)), Description: "客户端读取本机文件字节，按标准 Base64 编码，原文件最大 20 MiB。"}
	return fields, nil
})

func databaseRequiredFields(domain string) string {
	switch domain {
	case "create_database":
		return "name driver"
	case "test_database_connection":
		return "driver"
	case "edit_database_connection", "test_edited_database_connection":
		return "id revision connection"
	case "save_database":
		return "id revision name driver path config mcp_enabled mcp_path tools"
	case "save_policy", "validate_policy":
		return "id revision config"
	case "configure_views":
		return "id revision views"
	case "configure_actions":
		return "id revision actions write_enabled"
	case "configure_mcp":
		return "id revision mcp_enabled mcp_path tools"
	default:
		return "id revision"
	}
}

func requireAny(keys ...string) []*jsonschema.Schema {
	var branches []*jsonschema.Schema
	for _, key := range keys {
		branches = append(branches, &jsonschema.Schema{Required: []string{key}})
	}
	return branches
}

func describeConnectionLocation(s *jsonschema.Schema) {
	s.If = &jsonschema.Schema{Properties: map[string]*jsonschema.Schema{"driver": {Const: jsonschema.Ptr[any]("sqlite")}}}
	s.Then = &jsonschema.Schema{Required: []string{"path"}}
	s.Else = &jsonschema.Schema{Required: []string{"connection"}}
}

func argsSchema(op operation) (*jsonschema.Schema, error) {
	fields, err := inputFields()
	if err != nil {
		return nil, err
	}
	props := map[string]*jsonschema.Schema{"resourceType": {Type: "string", Const: jsonschema.Ptr[any](op.resource)}}
	s := &jsonschema.Schema{
		Type: "object", Properties: props,
		Required:             append([]string{"resourceType"}, strings.Fields(op.required)...),
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
	}
	for _, key := range strings.Fields(op.required + " " + op.optional) {
		field := fields[key]
		if field == nil {
			return nil, fmt.Errorf("管理参数 %s 没有类型定义", key)
		}
		p := field.CloneSchemas()
		// Explicit null is rejected for every top-level argument.
		if len(p.Types) == 2 && slices.Contains(p.Types, "null") {
			p.Type = slices.DeleteFunc(p.Types, func(t string) bool { return t == "null" })[0]
			p.Types = nil
		}
		props[key] = p
	}
	if db := props["database"]; db != nil {
		db.Required = strings.Fields(databaseRequiredFields(op.domain))
		switch op.domain {
		case "create_database", "test_database_connection":
			describeConnectionLocation(db)
			if op.domain == "create_database" {
				db.Then = nil
			}
		case "update_database":
			db.AnyOf = requireAny("name", "ddl_enabled", "description", "documentation")
		}
	}
	switch op.domain {
	case "inspect_source_connection":
		s.OneOf = requireAny("id", "source_connection")
	case "save_source_connection":
		source := props["source_connection"]
		source.Required = []string{"id", "name", "driver"}
		source.Properties["has_password"].ReadOnly = true
		describeConnectionLocation(source)
	case "save_import_task":
		task := props["import_task"]
		task.Required = []string{"id", "name", "script", "schedule"}
		for _, field := range []string{"owner", "next_run", "checkpoint", "last_run"} {
			task.Properties[field].ReadOnly = true
		}
		task.Properties["schedule"].Required = []string{"mode"}
		task.Properties["schedule"].Properties["mode"].Enum = []any{"manual", "once", "interval", "daily"}
	case "preview_ddl":
		s.OneOf = requireAny("sql", "changes")
	case "save_knowledge":
		s.Required = slices.DeleteFunc(s.Required, func(key string) bool { return key == "description" })
		s.AnyOf = requireAny("description", "summary")
		props["summary"].Deprecated = true
	case "preview_clone_configuration":
		props["clone"].Required = []string{"source_database_id"}
	case "clone_configuration":
		props["clone"].Required = strings.Fields("source_database_id source_revision target_revision source_token target_token confirmation confirmed")
	}
	return s, nil
}
