// Package managementmcp exposes domain actions, never arbitrary internal SQL.
package managementmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"datascope-server/internal/application"
	"datascope-server/internal/audit"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type input struct {
	Action string                     `json:"action"`
	Args   map[string]json.RawMessage `json:"args"`
}

type operation struct {
	resource, action, domain string
	required, optional       string
}

// The matrix is both a routing and argument allowlist. Grouping never changes
// the application's per-action authorization, revision checks or audit.
var operations = map[string][]operation{
	"datascope_query": {
		{"data_source", "list", "list_data_sources", "database_id", ""},
		{"import_run", "get", "get_import_run", "database_id id", ""},
		{"ddl", "list", "list_ddl_objects", "database_id", "object_type query limit offset"},
		{"ddl", "get", "get_ddl_object", "database_id object_type name", ""},
		{"ddl", "execution", "get_ddl_execution", "database_id execution_id", ""},
		{"ddl", "history", "list_ddl_executions", "database_id", "limit offset"},
		{"authentication", "get", "get_auth_config", "", ""},
		{"discovery", "candidates", "list_table_candidates", "database_id", "query limit offset"},
		{"database", "schemas", "list_schemas", "database_id", ""},
		{"discovery", "get", "get_discovery", "database_id", ""},
		{"organization", "list", "list_organizations", "", "query"},
		{"organization", "settings", "organization_settings", "organization_id", ""},
		{"business_grant", "list", "list_space_source_grants", "organization_id database_id", ""},
		{"database", "list", "list_databases", "", "organization_id"},
		{"database", "get", "get_database", "database_id", ""},
		{"policy", "get", "get_policy", "database_id", ""},
		{"grant", "list", "list_database_grants", "database_id", ""},
		{"user", "list", "list_users", "", ""},
		{"knowledge", "list", "list_knowledge", "database_id", "query"},
		{"knowledge", "get", "get_knowledge", "database_id id", ""},
		{"knowledge", "search", "search_knowledge", "database_id", "keyword query cursor"},
		{"knowledge", "read", "read_knowledge", "database_id id", ""},
		{"view", "templates", "list_view_templates", "database_id", ""},
		{"action", "list", "list_actions", "database_id", ""},
		{"action", "describe", "describe_action", "database_id name", ""},
		{"audit", "search", "search_audit_events", "", "database_id request_id actor_id platform_only kind source status tool query started_from started_to min_duration_ms sort limit offset"},
		{"audit", "page", "get_audit_page", "", "database_id request_id actor_id platform_only kind source status tool query started_from started_to min_duration_ms sort limit offset"},
	},
	"datascope_manage": {
		{"organization", "create", "create_organization", "name", "description"},
		{"organization", "update", "update_organization", "organization_id name", "description"},
		{"organization", "delete", "delete_organization", "organization_id", ""},
		{"organization", "add_member", "add_member", "organization_id username", ""},
		{"organization", "remove_member", "remove_member", "organization_id username", ""},
		{"organization", "transfer", "transfer_organization", "organization_id username", ""},
		{"database", "import_file", "create_database", "name format content_base64", "organization_id request_id"},
		{"source_connection", "save", "save_source_connection", "database_id source_connection", "password"},
		{"source_connection", "delete", "delete_source_connection", "database_id id", ""},
		{"import_task", "save", "save_import_task", "database_id import_task", ""},
		{"import_task", "delete", "delete_import_task", "database_id id", ""},
		{"import_task", "trial", "trial_import_task", "database_id id", "parameters"},
		{"import_task", "run", "run_import_task", "database_id id", "parameters"},
		{"import_run", "stop", "stop_import_run", "database_id id", ""},
		{"capability", "set", "configure_capability", "database_id capability enabled revision", "database write_password"},
		{"ddl", "apply", "apply_ddl", "database_id plan_id request_id", ""},
		{"discovery", "enroll", "enroll_tables", "database_id revision table_names", ""},
		{"database", "clone_configuration", "clone_configuration", "database_id clone", ""},
		{"authentication", "save", "save_auth_config", "auth_config", ""},
		{"view", "save", "configure_views", "database_id database", ""},
		{"action", "save", "configure_actions", "database_id database", "write_password"},
		{"discovery", "refresh", "discover_database", "database_id", ""},
		{"discovery", "apply", "apply_discovery", "database_id id revision", "resolutions"},
		{"annotation", "save", "save_annotation", "database_id table revision annotation", "column"},
		{"database", "create", "create_database", "database", "password organization_id create_sqlite request_id"},
		{"database", "save", "save_database", "database_id database", ""},
		{"database", "update", "update_database", "database_id database", ""},
		{"database", "edit_connection", "edit_database_connection", "database_id database", "password"},
		{"database", "remove", "remove_database", "database_id", ""},
		{"policy", "save", "save_policy", "database_id database", ""},
		{"mcp", "save", "configure_mcp", "database_id database", ""},
		{"grant", "grant", "grant_database_permissions", "database_id user_id permissions business_user_id", ""},
		{"grant", "revoke", "revoke_database_permissions", "database_id user_id", ""},
		{"user", "create", "create_user", "username name password", ""},
		{"business_grant", "save", "save_space_source_grant", "organization_id database_id account revision", ""},
		{"user", "enable", "enable_user", "user_id", ""},
		{"user", "disable", "disable_user", "user_id", ""},
		{"user", "reset_password", "reset_password", "user_id password", ""},
		{"knowledge", "save", "save_knowledge", "database_id id name description content published revision", "summary"},
	},
	"datascope_inspect": {
		{"source_connection", "inspect", "inspect_source_connection", "database_id", "id source_connection password table"},
		{"ddl", "preview", "preview_ddl", "database_id", "sql changes"},
		{"database", "preview_clone_configuration", "preview_clone_configuration", "database_id clone", ""},
		{"action", "try", "try_action", "database_id name arguments request_id", "business_user_id business_username"},
		{"connection", "test", "test_database_connection", "database", "password"},
		{"database", "test_connection", "test_connection", "database_id", ""},
		{"database", "test_edited_connection", "test_edited_database_connection", "database_id database", "password"},
		{"policy", "validate", "validate_policy", "database_id database", ""},
		{"policy", "preview_rewrite", "preview_rewrite", "database_id sql", "business_user_id business_username parameters"},
	},
}

func decode(tool string, in input) (string, application.Input, error) {
	var out application.Input
	var resource string
	if err := json.Unmarshal(in.Args["resourceType"], &resource); err != nil || resource == "" {
		return "", out, fmt.Errorf("args.resourceType 必须是非空字符串")
	}
	for _, op := range operations[tool] {
		if resource != op.resource || in.Action != op.action {
			continue
		}
		allowed := strings.Fields(op.required + " " + op.optional)
		args := make(map[string]json.RawMessage, len(in.Args))
		for key, value := range in.Args {
			if key == "resourceType" {
				continue
			}
			if !slices.Contains(allowed, key) {
				return "", out, fmt.Errorf("%s %s.%s 不接受参数 %s", tool, resource, in.Action, key)
			}
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return "", out, fmt.Errorf("参数 %s 不能为 null", key)
			}
			args[key] = value
		}
		if op.domain == "save_knowledge" {
			if _, ok := args["description"]; !ok {
				if legacy, exists := args["summary"]; exists {
					args["description"] = legacy
				}
			}
			delete(args, "summary")
		}
		for _, key := range strings.Fields(op.required) {
			value, exists := args[key]
			if !exists || (slices.Contains([]string{"database_id", "id", "username", "name", "password", "sql", "query"}, key) && bytes.Equal(bytes.TrimSpace(value), []byte(`""`))) {
				return "", out, fmt.Errorf("缺少参数 %s", key)
			}
		}
		if op.action == "import_file" {
			out, err := decodeFileImport(args)
			return op.domain, out, err
		}
		if op.domain == "inspect_source_connection" && (args["id"] == nil) == (args["source_connection"] == nil) {
			return "", out, fmt.Errorf("请提供 id 或 source_connection 其中一项")
		}
		raw, err := json.Marshal(args)
		if err != nil {
			return "", out, err
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&out); err != nil {
			return "", out, fmt.Errorf("管理参数无效: %w", err)
		}
		if (out.ActorID != nil && *out.ActorID < 0) || out.UserID < 0 || (slices.Contains(strings.Fields(op.required), "user_id") && out.UserID == 0) || out.BusinessUserID < 0 || out.Revision < 0 || out.Limit < 0 || out.Offset < 0 {
			return "", out, fmt.Errorf("用户 ID 必须为正整数，业务身份、版本和分页参数不能为负数")
		}
		if out.Database != nil && op.domain != "create_database" && op.domain != "test_database_connection" {
			if out.Database.ID != out.DatabaseID || out.Database.Revision <= 0 {
				return "", out, fmt.Errorf("database.id 必须与 database_id 一致，且 database.revision 必须为最新正整数版本")
			}
		}
		if out.Database != nil {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(args["database"], &fields); err != nil {
				return "", out, err
			}
			required := databaseRequiredFields(op.domain)
			switch op.domain {
			case "create_database", "test_database_connection":
				if out.Database.Driver == "sqlite" && !out.CreateSQLite {
					required += " path"
				} else if out.Database.Driver != "sqlite" {
					required += " connection"
				}
			case "update_database":
				if fields["ddl_enabled"] == nil && fields["description"] == nil && fields["documentation"] == nil {
					required += " name"
				}
			}
			for _, key := range strings.Fields(required) {
				value, exists := fields[key]
				if !exists || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
					return "", out, fmt.Errorf("缺少 database.%s 或值为 null", key)
				}
			}
		}
		return op.domain, out, nil
	}
	return "", out, fmt.Errorf("%s 不支持 %s.%s，请用 datascope_describe 查询可用动作", tool, resource, in.Action)
}

func New(app *application.Service) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "datascope-management", Version: "2.1.0", Title: "DataScope 管理平台"}, &mcp.ServerOptions{
		Instructions: "用 datascope_describe 列出管理动作和参数。其余工具使用 {action,args}，args.resourceType 指定资源。本机文件导入使用 database.import_file。逐库连接与任务从 data_source.list 开始。DDL 使用 ddl.preview 生成计划，再用 ddl.apply 执行。网络连接编辑先 test_edited_connection，再 edit_connection。先读取当前配置与 revision，校验后保存并回读。业务查询使用独立数据库 MCP。",
		Capabilities: &mcp.ServerCapabilities{},
	})
	addDescribeTool(server, app)
	for _, name := range toolNames {
		description := map[string]string{
			"datascope_query":   "查询数据库、外部来源、导入任务和运行记录、SQLite DDL 对象与执行记录、策略、用户、授权、动作、视图模板、知识和审计。",
			"datascope_manage":  "导入 XLSX、CSV、TSV、JSON、JSONL、NDJSON、JSON-LD 或 SQLite 文件、管理数据源与导入任务、执行 SQLite DDL 计划，管理策略、MCP 配置、授权、用户、动作、视图和知识。",
			"datascope_inspect": "检查外部来源的表和字段，测试数据库连接，校验策略，试运行业务动作，预览配置克隆、SQL 改写和 SQLite DDL 计划。",
		}[name]
		actions, resources := []string{}, []string{}
		for _, op := range operations[name] {
			if !slices.Contains(actions, op.action) {
				actions = append(actions, op.action)
			}
			if !slices.Contains(resources, op.resource) {
				resources = append(resources, op.resource)
			}
		}
		mcp.AddTool(server, &mcp.Tool{Name: name, Description: description + " 用 datascope_describe 查询本工具的动作和参数。", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: name != "datascope_manage"}, InputSchema: map[string]any{
			"type": "object", "required": []string{"action", "args"}, "additionalProperties": false,
			"properties": map[string]any{
				"action": map[string]any{"type": "string", "enum": actions},
				"args": map[string]any{"type": "object", "required": []string{"resourceType"}, "properties": map[string]any{
					"resourceType": map[string]any{"type": "string", "enum": resources},
				}, "description": "调用 datascope_describe，传 tool、resourceType、action 获取此处所需的参数结构。"},
			},
		}}, func(ctx context.Context, req *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
			u, err := currentUser(ctx, req, app)
			if err != nil {
				return nil, nil, err
			}
			action, args, err := decode(name, in)
			if err != nil {
				return nil, nil, err
			}
			audit.SetManagementCall(ctx, name, in.Action, in.Args)
			ctx = guard.WithUser(audit.With(ctx, audit.Metadata{RequestID: audit.From(ctx).RequestID, ActorID: u.ID, DatabaseID: args.DatabaseID, Source: "management-mcp", Tool: action}), u)
			out, err := app.Call(ctx, action, args)
			return nil, out, err
		})
	}
	return server
}

func currentUser(ctx context.Context, req *mcp.CallToolRequest, app *application.Service) (management.User, error) {
	if req.Extra == nil || req.Extra.TokenInfo == nil {
		return management.User{}, management.ErrDenied
	}
	uid, err := strconv.ParseInt(req.Extra.TokenInfo.UserID, 10, 64)
	if err != nil {
		return management.User{}, err
	}
	u, err := app.Management.User(ctx, uid)
	if err != nil || !u.Active {
		return management.User{}, management.ErrDenied
	}
	return u, nil
}
