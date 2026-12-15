// Package application exposes the same authorized domain actions to HTTP and MCP.
package application

import (
	"context"
	"datascope-server/internal/ai"
	"datascope-server/internal/audit"
	"datascope-server/internal/identity"

	"datascope-server/internal/catalog"
	"datascope-server/internal/datasource"
	"datascope-server/internal/ddl"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
	"datascope-server/internal/store"
	"datascope-server/internal/view"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

type Service struct {
	APIPrefix        string
	Model            ai.Client
	Management       *management.Store
	Catalog          *catalog.Catalog
	WebURL           string
	ManagementMCPURL string
	MCPBase          string
	SecureCookies    bool
	sourceOnce       sync.Once
	sources          *datasource.Manager
}
type Input struct {
	ExpiresIn int `json:"expires_in,omitempty"`

	BusinessUsername string `json:"business_username,omitempty"`

	SpaceAuthentication *management.SpaceAuthentication `json:"space_authentication,omitempty"`

	WindowHours      int                    `json:"window_hours,omitempty"`
	OrganizationID   string                 `json:"organization_id,omitempty"`
	Capability       string                 `json:"capability,omitempty"`
	Enabled          *bool                  `json:"enabled,omitempty"`
	SourceConnection *datasource.Connection `json:"source_connection,omitempty"`
	ImportTask       *datasource.Task       `json:"import_task,omitempty"`

	Assistant      *AssistantInput                `json:"assistant,omitempty"`
	ObjectType     string                         `json:"object_type,omitempty"`
	ParentName     string                         `json:"parent_name,omitempty"`
	PlanID         string                         `json:"plan_id,omitempty"`
	ExecutionID    string                         `json:"execution_id,omitempty"`
	Changes        []ddl.Change                   `json:"changes,omitempty"`
	Workbooks      []management.ImportedWorkbook  `json:"-"`
	Upload         io.Reader                      `json:"-"`
	TableNames     []string                       `json:"table_names,omitempty"`
	CreateSQLite   bool                           `json:"create_sqlite,omitempty"`
	Parameters     map[string]any                 `json:"parameters,omitempty"`
	ReleaseScope   catalog.ReleaseScope           `json:"release_scope,omitempty"`
	ReleasePackage *catalog.ReleasePackage        `json:"release_package,omitempty"`
	Confirmation   string                         `json:"confirmation,omitempty"`
	Clone          *catalog.CloneRequest          `json:"clone,omitempty"`
	AuthConfig     *management.AuthConfig         `json:"auth_config,omitempty"`
	CuteJ          *management.CuteJConfig        `json:"cutej,omitempty"`
	PlatformOIDC   *management.PlatformOIDCConfig `json:"platform_oidc,omitempty"`
	Arguments      map[string]any                 `json:"arguments,omitempty"`
	WritePassword  string                         `json:"write_password,omitempty"`
	ActorID        *int64                         `json:"actor_id,omitempty"`
	PlatformOnly   bool                           `json:"platform_only,omitempty"`
	Kind           string                         `json:"kind,omitempty"`
	Source         string                         `json:"source,omitempty"`
	Status         string                         `json:"status,omitempty"`
	Tool           string                         `json:"tool,omitempty"`
	StartedFrom    string                         `json:"started_from,omitempty"`
	StartedTo      string                         `json:"started_to,omitempty"`
	MinDurationMS  *float64                       `json:"min_duration_ms,omitempty"`
	Sort           string                         `json:"sort,omitempty"`
	Resolutions    []catalog.AnnotationResolution `json:"resolutions,omitempty"`
	Table          string                         `json:"table,omitempty"`
	Column         string                         `json:"column,omitempty"`
	ETag           string                         `json:"etag,omitempty"`
	Relationships  []store.Relationship           `json:"relationships,omitempty"`
	Annotation     *store.Annotation              `json:"annotation,omitempty"`
	Account        *management.BusinessAccount    `json:"account,omitempty"`
	DatabaseID     string                         `json:"database_id,omitempty"`
	UserID         int64                          `json:"user_id,omitempty"`
	Username       string                         `json:"username,omitempty"`
	Name           string                         `json:"name,omitempty"`
	Password       string                         `json:"password,omitempty"`
	Database       *catalog.Database              `json:"database,omitempty"`
	Permissions    []string                       `json:"permissions,omitempty"`
	BusinessUserID int64                          `json:"business_user_id,omitempty"`
	SQL            string                         `json:"sql,omitempty"`
	Query          string                         `json:"query,omitempty"`
	Keyword        string                         `json:"keyword,omitempty"`
	ID             string                         `json:"id,omitempty"`
	Description    *string                        `json:"description,omitempty"`
	Summary        *string                        `json:"summary,omitempty"` // Legacy request alias.
	Content        string                         `json:"content,omitempty"`
	Published      bool                           `json:"published,omitempty"`
	Revision       int                            `json:"revision,omitempty"`
	Limit          int                            `json:"limit,omitempty"`
	Offset         int                            `json:"offset,omitempty"`
	RequestID      string                         `json:"request_id,omitempty"`
	Cursor         string                         `json:"cursor,omitempty"`
}
type Knowledge struct {
	ID          string `json:"id"`
	DatabaseID  string `json:"database_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content,omitempty"`
	Published   bool   `json:"published"`
	Revision    int    `json:"revision"`
}

// Stored records and old clients may still use summary; responses always use description.
func (k *Knowledge) UnmarshalJSON(raw []byte) error {
	type plain Knowledge
	var value struct {
		*plain
		Description *string `json:"description"`
		Summary     *string `json:"summary"`
	}
	*k = Knowledge{}
	value.plain = (*plain)(k)
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	if value.Description != nil {
		k.Description = *value.Description
	} else if value.Summary != nil {
		k.Description = *value.Summary
	}
	return nil
}

func (s *Service) Call(ctx context.Context, action string, in Input) (out any, err error) {
	m := audit.From(ctx)
	m.Tool = action
	m.DatabaseID = in.DatabaseID
	audit.UpdateRequest(ctx, in.DatabaseID, 0)
	ctx = audit.With(ctx, m)
	ev, e := s.Management.Audit.Start(ctx, "action."+action, "")
	if e != nil {
		return nil, e
	}
	defer func() { err = audit.Join(err, s.Management.Audit.Finish(ev, err)) }()
	if _, business := guard.Business(ctx); business {
		if action == "search_knowledge" {
			return s.SearchKnowledge(ctx, in)
		}
		if action == "read_knowledge" {
			return s.ReadKnowledge(ctx, in, true, false)
		}
		return nil, management.ErrDenied
	}
	u, ok := guard.User(ctx)
	if !ok || !u.Active {
		return nil, management.ErrDenied
	}
	if in.OrganizationID != "" && in.DatabaseID != "" {
		org, err := s.Management.SourceOrganization(ctx, in.DatabaseID)
		if err != nil {
			return nil, err
		}
		if org != in.OrganizationID {
			return nil, management.ErrDenied
		}
	}
	require := func(p string) error { return guard.Require(ctx, s.Management, in.DatabaseID, p) }
	ownsDB := func() bool { return in.DatabaseID != "" && s.Management.OwnsSource(ctx, u.ID, in.DatabaseID) }
	managesSpace := func() bool {
		o, err := s.Management.Organization(ctx, in.OrganizationID)
		return err == nil && (u.SystemAdmin || o.Owner == u.ID)
	}
	switch action {
	case "enter_platform_workspace":
		if !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		if _, err := s.Management.Organization(ctx, in.OrganizationID); err != nil {
			return nil, err
		}
		if in.DatabaseID != "" {
			if _, err := s.Catalog.Get(in.DatabaseID); err != nil {
				return nil, err
			}
		}
		if ev != nil {
			ev.Detail = map[string]string{"organization_id": in.OrganizationID}
		}
		return nil, nil
	case "platform_dashboard":
		if !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		return s.platformDashboard(ctx, u, in.WindowHours)
	case "platform_directory":
		return s.Management.PlatformDirectory(ctx, u)
	case "list_space_execution_grants":
		return s.spaceExecutionGrants(ctx, u, in.OrganizationID)
	case "get_cutej_settings", "save_cutej_settings":
		if !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		if action == "save_cutej_settings" {
			if in.CuteJ == nil {
				return nil, errors.New("需要 cuteJ 配置")
			}
			if err := s.Management.SaveCuteJConfig(ctx, *in.CuteJ); err != nil {
				return nil, err
			}
		}
		return s.Management.CuteJConfig(ctx)
	case "space_cutej_connector":
		if !s.Management.Member(ctx, in.OrganizationID, u.ID) {
			return nil, management.ErrDenied
		}
		cfg, err := s.Management.CuteJConfig(ctx)
		if err != nil {
			return nil, err
		}
		if !cfg.Enabled {
			return nil, errors.New("请联系平台管理员启用 cuteJ OneID")
		}
		return map[string]string{"mcp_endpoint": fmt.Sprintf("%s/spaces/%s/cutej/%d", strings.TrimRight(s.MCPBase, "/"), in.OrganizationID, u.ID)}, nil
	case "space_chat_connector":
		member := s.Management.Member(ctx, in.OrganizationID, u.ID)
		if !member && !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		cfg, err := s.Management.SpaceAuthentication(ctx, in.OrganizationID)
		if err != nil {
			return nil, err
		}
		endpoint := strings.TrimRight(s.MCPBase, "/") + "/spaces/" + in.OrganizationID
		auth := *cfg
		autoAuthorizeSpace := ""
		sessionAuth := ""
		if member {
			profile := "/member"
			auth = cfg.MemberAuthentication()
			if auth.Mode == "OAUTH" {
				sessionAuth = "oauth"
				profile = "/oauth-member"
				auth.Mode = "ACCOUNT"
			}
			endpoint += profile
			if auth.Mode == "ACCOUNT" {
				endpoint += fmt.Sprintf("/%d", u.ID)
				autoAuthorizeSpace = in.OrganizationID
			}
		}
		return map[string]string{"mcp_endpoint": endpoint, "mode": auth.Mode, "header": auth.HeaderName, "auto_authorize_space": autoAuthorizeSpace, "session_auth": sessionAuth}, nil
	case "list_space_credentials", "open_space_credentials":
		cfg, err := s.Management.SpaceAuthentication(ctx, in.OrganizationID)
		if err != nil {
			return nil, err
		}
		canIssue := cfg.MemberAuthentication().Mode == "ACCOUNT" && s.Management.Member(ctx, in.OrganizationID, u.ID)
		var token string
		if action == "open_space_credentials" && canIssue {
			token, err = s.Management.DefaultPersonalToken(ctx, in.OrganizationID, u)
			if err != nil {
				return nil, err
			}
		}
		rows, err := s.Management.SpaceCredentials(ctx, in.OrganizationID, u)
		if err != nil {
			return nil, err
		}
		return map[string]any{"items": rows, "can_issue": canIssue, "default_token": token}, nil
	case "revoke_space_credential":
		return nil, s.Management.RevokeSpaceCredential(ctx, in.OrganizationID, u, in.ID)
	case "issue_personal_token":
		if in.ExpiresIn == 0 {
			in.ExpiresIn = 3600
		}
		token, err := s.Management.IssueDirectoryToken(ctx, in.OrganizationID, u, in.Name, in.ExpiresIn)
		return map[string]string{"access_token": token}, err
	case "check_space_access":
		if !u.SystemAdmin && !ownsDB() {
			return nil, management.ErrDenied
		}
		return s.checkSpaceAccess(ctx, in)
	case "list_organizations":
		groups, err := s.Management.Organizations(ctx, u)
		keyword := strings.ToLower(strings.TrimSpace(in.Query))
		if err != nil || keyword == "" {
			return groups, err
		}
		return slices.DeleteFunc(groups, func(o management.Organization) bool {
			return !strings.Contains(strings.ToLower(o.Name), keyword) && !strings.Contains(strings.ToLower(o.Description), keyword)
		}), nil
	case "create_organization":
		description := ""
		if in.Description != nil {
			description = *in.Description
		}
		return s.Management.CreateTeamWithDescription(ctx, in.Name, description, u.ID)
	case "update_organization":
		return s.Management.UpdateOrganization(ctx, in.OrganizationID, u.ID, in.Name, in.Description)
	case "delete_organization":
		return nil, s.Management.DeleteOrganization(ctx, in.OrganizationID, u.ID)
	case "save_space_source_grant", "list_space_source_grants":
		o, e := s.Management.Organization(ctx, in.OrganizationID)
		if e != nil || (!u.SystemAdmin && o.Owner != u.ID) {
			return nil, management.ErrDenied
		}
		if action == "list_space_source_grants" {
			return s.Management.BusinessAccountsInSpace(ctx, o.ID, in.DatabaseID)
		}
		if in.Account == nil {
			return nil, errors.New("需要业务账号")
		}
		a := *in.Account
		if a.DatabaseID != in.DatabaseID || in.DatabaseID == "" {
			return nil, management.ErrDenied
		}
		return nil, s.Management.SaveSourceGrant(ctx, o.ID, a, int64(in.Revision))
	case "rotate_space_api_key", "revoke_space_api_key":
		if !managesSpace() {
			return nil, management.ErrDenied
		}
		key, err := s.Management.SpaceAPIKey(ctx, in.OrganizationID, action == "rotate_space_api_key")
		return map[string]string{"api_key": key}, err
	case "configure_space_authentication":
		if !managesSpace() || in.SpaceAuthentication == nil {
			return nil, management.ErrDenied
		}
		return nil, s.Management.SaveSpaceAuthentication(ctx, in.OrganizationID, in.SpaceAuthentication)
	case "organization_settings":
		return s.organizationSettings(ctx, u, in.OrganizationID)
	case "add_member", "remove_member", "transfer_organization":
		return nil, s.Management.ChangeMember(ctx, in.OrganizationID, u, in.Username, action)
	case "configure_capability":
		return s.ConfigureCapability(ctx, in)
	case "list_data_sources", "get_import_run", "save_source_connection", "inspect_source_connection", "delete_source_connection", "save_import_task", "delete_import_task", "run_import_task", "trial_import_task", "stop_import_run":
		return s.DataSources(ctx, action, in)
	case "list_ddl_objects", "get_ddl_object", "preview_ddl", "apply_ddl", "get_ddl_execution", "list_ddl_executions":
		result, ddlErr := s.DDL(ctx, action, in)
		if ev != nil {
			ev.OriginalSQL = in.SQL
			switch value := result.(type) {
			case *ddl.Plan:
				if value != nil {
					ev.Detail = value
				}
			case *ddl.Execution:
				if value != nil {
					ev.ExecutedSQL = strings.Join(value.SQL, ";\n")
					ev.Detail = value
				}
			}
		}
		return result, ddlErr
	case "configure_views":
		return s.ConfigureViews(ctx, in)
	case "list_view_templates":
		if e := require("view.write"); e != nil {
			return nil, e
		}
		return view.Templates(), nil
	case "export_release", "preview_release", "publish_release":
		if !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		if action == "export_release" {
			return s.Catalog.ExportRelease(ctx, in.DatabaseID, in.ReleaseScope)
		}
		preview, err := s.Catalog.PublishRelease(ctx, in.DatabaseID, in.ReleasePackage, in.Confirmation, action == "publish_release")
		if err == nil && ev != nil && preview.Applied {
			var changed []string
			for _, item := range preview.Changes {
				if item.Status == "added" || item.Status == "modified" {
					changed = append(changed, item.Kind+"/"+item.ID)
				}
			}
			ev.Detail = map[string]any{"source": in.ReleasePackage.Source, "revision": in.ReleasePackage.Revision, "confirmation": preview.Confirmation, "changes": changed}
		}
		return preview, err
	case "preview_clone_configuration", "clone_configuration":
		return s.CloneConfiguration(ctx, in, action == "clone_configuration")
	case "get_platform_oidc", "save_platform_oidc":
		if !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		if action == "save_platform_oidc" {
			if in.PlatformOIDC == nil {
				return nil, errors.New("需要 platform_oidc")
			}
			if err := s.Management.SavePlatformOIDC(ctx, *in.PlatformOIDC); err != nil {
				return nil, err
			}
		}
		return s.Management.PlatformOIDC(ctx)
	case "list_database_auth_providers":
		if !ownsDB() && !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		providers, err := s.Management.GlobalAuthProviders(ctx)
		if err != nil {
			return nil, err
		}
		choices := make([]management.AuthProvider, 0, len(providers))
		for _, p := range providers {
			choices = append(choices, management.AuthProvider{ID: p.ID, Name: p.Name, Type: p.Type, Enabled: p.Enabled})
		}
		return choices, nil
	case "get_auth_config", "save_auth_config":
		if !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		if action == "get_auth_config" {
			return s.Management.AuthConfig(ctx)
		}
		if in.AuthConfig == nil {
			return nil, errors.New("需要 auth_config")
		}
		if e := s.Management.SaveAuthConfig(ctx, *in.AuthConfig); e != nil {
			return nil, e
		}
		return s.Management.AuthConfig(ctx)
	case "list_actions":
		return s.InspectAction(ctx, in.DatabaseID, "")
	case "describe_action":
		if in.Name == "" {
			return nil, errors.New("需要 action 名称，请先调用 list_actions")
		}
		return s.InspectAction(ctx, in.DatabaseID, in.Name)
	case "assist_action":
		return s.assistAction(ctx, in)
	case "try_action":
		if e := require("action.write"); e != nil {
			return nil, e
		}
		if e := require("impersonate"); e != nil {
			return nil, e
		}
		subject := identity.Resolve(in.BusinessUserID, in.BusinessUsername)
		if subject.Number < 0 {
			return nil, errors.New("业务身份编号必须为正整数")
		}
		if subject == (identity.Subject{}) {
			var err error
			subject, err = s.Management.BusinessID(ctx, u.ID, in.DatabaseID)
			if err != nil {
				return nil, err
			}
		}
		return s.invokeAction(ctx, in.DatabaseID, in.Name, in.RequestID, in.Arguments, fmt.Sprintf("platform:%d", u.ID), subject, "", 0, true)
	case "configure_actions":
		if e := require("action.write"); e != nil {
			return nil, e
		}
		if e := require("config.read"); e != nil {
			return nil, e
		}
		if in.Database == nil || in.Database.ID != in.DatabaseID {
			return nil, errors.New("需要标识一致的 database")
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		if d.Revision != in.Database.Revision {
			return nil, errors.New("配置已变更，请刷新后重试")
		}
		d.Actions = in.Database.Actions
		if in.Database.ActionLibraries != nil {
			d.ActionLibraries = in.Database.ActionLibraries
		}
		if d.WriteEnabled != in.Database.WriteEnabled {
			d.SetActionTools(in.Database.WriteEnabled)
		}
		d.WriteEnabled = in.Database.WriteEnabled
		d.WriteConnection = in.Database.WriteConnection
		if e = s.Catalog.SaveWithWritePassword(ctx, *d, in.WritePassword); e != nil {
			return nil, e
		}
		saved, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		return s.DatabaseView(ctx, *saved), nil
	case "list_users", "create_user", "disable_user", "enable_user", "reset_password":
		if e := guard.Require(ctx, s.Management, "", "users.manage"); e != nil {
			return nil, e
		}
		switch action {
		case "list_users":
			return s.Management.Users(ctx)
		case "create_user":
			if in.Source != "" {
				return s.Management.CreateEnterpriseUser(ctx, in.Source, in.ID, in.Username, in.Name)
			}
			return s.Management.CreateUser(ctx, in.Username, in.Name, in.Password)
		case "disable_user":
			return nil, s.Management.DisableUser(ctx, in.UserID)
		case "enable_user":
			return nil, s.Management.EnableUser(ctx, in.UserID)
		default:
			return nil, s.Management.ResetPassword(ctx, in.UserID, in.Password)
		}
	case "rotate_database_api_key", "revoke_database_api_key":
		if !u.SystemAdmin && !ownsDB() {
			return nil, management.ErrDenied
		}
		if e := require("mcp.write"); e != nil {
			return nil, e
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		if d.Authentication == nil || d.Authentication.Source != "DATABASE" || d.Authentication.Provider == nil || d.Authentication.Provider.Type != "STATIC_TOKEN" || d.Authentication.Access == nil || d.Authentication.Access.Mode != "TOKEN" {
			return nil, errors.New("请先保存本库独立的 Token / API Key 认证配置")
		}
		// Remove a legacy env reference before issuing/revoking the database key.
		if d.Authentication.Provider.SecretEnv != "" {
			d.Authentication.Provider.SecretEnv = ""
			if _, e = s.Call(ctx, "save_database", Input{DatabaseID: d.ID, Database: d}); e != nil {
				return nil, e
			}
		}
		if action == "revoke_database_api_key" {
			return map[string]bool{"revoked": true}, s.Management.RevokeDatabaseAPIKey(ctx, d.ID)
		}
		key, e := s.Management.GenerateDatabaseAPIKey(ctx, d.ID)
		if e != nil {
			return nil, e
		}
		return map[string]string{"api_key": key, "header_name": d.Authentication.Provider.HeaderName, "mcp_endpoint": strings.TrimRight(s.MCPBase, "/") + "/" + d.MCPRoute()}, nil
	case "ensure_personal_database":
		if u.SystemAdmin {
			return nil, management.ErrDenied
		}
		org, err := s.Management.EnsurePersonal(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		const registration = management.PersonalStarterRequest
		// A retained receipt also respects an owner's decision to delete the starter.
		prior, err := s.Management.PriorRegistration(ctx, org, u.ID, registration)
		if err != nil || prior != "" {
			return nil, err
		}
		visible, err := s.Call(ctx, "list_databases", Input{})
		if err != nil || len(visible.([]DatabaseView)) != 0 {
			return nil, err
		}
		ctx = management.WithPersonalStarter(ctx, u.ID, registration)
		d, err := s.Catalog.ImportFile(ctx, "我的数据库", "csv", strings.NewReader("id,note\n1,我的第一条记录\n"))
		if err != nil {
			// Another login can finish registration while the private file is prepared.
			if prior, checkErr := s.Management.PriorRegistration(ctx, org, u.ID, registration); checkErr == nil && prior != "" {
				return nil, nil
			}
			return nil, err
		}
		return s.DatabaseView(ctx, *d), nil
	case "list_databases":
		ds, e := s.Catalog.List()
		if e != nil {
			return nil, e
		}
		checks := s.Catalog.CheckSummaries()
		out := []DatabaseView{}
		for _, d := range ds {
			org, e := s.Management.SourceOrganization(ctx, d.ID)
			if e != nil {
				return nil, e
			}
			if in.OrganizationID != "" && org != in.OrganizationID {
				continue
			}
			v := s.DatabaseView(ctx, d)
			v.Discovery = nil // Full snapshots are fetched only for the selected database.
			if len(v.Permissions) > 0 {
				if check, ok := checks[d.ID]; ok {
					v.LastCheck = &DatabaseCheck{At: check.Attempted, Failed: check.Failures > 0}
				}
				out = append(out, v)
			}
		}
		return out, nil
	case "create_database":
		if in.Database == nil {
			return nil, management.ErrDenied
		}
		if in.OrganizationID == "" && (!u.SystemAdmin || len(in.Workbooks) > 0 || catalog.WorkbookImportFormat(in.Kind) && in.Upload != nil) {
			var err error
			in.OrganizationID, err = s.Management.EnsurePersonal(ctx, u.ID)
			if err != nil {
				return nil, err
			}
		}
		if in.OrganizationID != "" {
			if !s.Management.CanRegister(ctx, in.OrganizationID, u.ID) {
				return nil, management.ErrDenied
			}
			if in.RequestID == management.PersonalStarterRequest {
				return nil, errors.New("该登记请求标识保留给个人起始库")
			}
			if len(in.RequestID) > 128 {
				return nil, errors.New("request_id 过长")
			}
			if prior, err := s.Management.PriorRegistration(ctx, in.OrganizationID, u.ID, in.RequestID); err != nil {
				return nil, err
			} else if prior != "" {
				d, err := s.Catalog.Get(prior)
				if err != nil {
					return nil, err
				}
				if !s.Management.Can(ctx, u.ID, prior, "config.read") {
					return nil, management.ErrDenied
				}
				return s.DatabaseView(ctx, *d), nil
			}
			ctx = management.WithRegistration(ctx, in.OrganizationID, u.ID, in.RequestID)
		}
		if !u.SystemAdmin {
			if err := s.selfServiceInput(&in); err != nil {
				return nil, err
			}
		}
		var d *catalog.Database
		var e error
		if len(in.Workbooks) > 0 {
			d, e = s.Catalog.ImportWorkbooks(ctx, in.Database.Name, in.Workbooks)
		} else if in.Upload != nil {
			d, e = s.Catalog.ImportFile(ctx, in.Database.Name, in.Kind, in.Upload)
		} else if in.CreateSQLite {
			if in.Password != "" {
				return nil, errors.New("SQLite 不接受密码")
			}
			d, e = s.Catalog.CreateLocalSQLite(ctx, *in.Database)
		} else {
			d, e = s.Catalog.Create(ctx, *in.Database, in.Password)
		}
		if e != nil {
			return nil, e
		}
		return s.DatabaseView(ctx, *d), nil
	case "edit_database_connection", "test_edited_database_connection":
		if !s.Management.Can(ctx, u.ID, in.DatabaseID, "connection.maintain") {
			return nil, management.ErrDenied
		}
		if in.Database == nil || in.Database.ID != in.DatabaseID {
			return nil, errors.New("需要标识一致的 database 参数")
		}
		if !u.SystemAdmin {
			old, err := s.Catalog.Get(in.DatabaseID)
			if err != nil {
				return nil, err
			}
			next := in.Database.Connection
			if old.Connection == nil || next == nil {
				return nil, management.ErrDenied
			}
			if old.Connection.Host != next.Host || old.Connection.Port != next.Port || old.Connection.TLSMode != next.TLSMode || old.Connection.Username != next.Username {
				if in.Password == "" || old.WriteConnection != nil {
					return nil, errors.New("变更连接目标需重新输入密码；如有独立写连接，请先移除写连接再修改")
				}
			}
		}
		if err := s.Catalog.EditConnection(ctx, in.DatabaseID, in.Database.Revision, in.Database.Connection, in.Password, action == "edit_database_connection"); err != nil {
			return nil, err
		}
		return map[string]bool{"connected": true}, nil
	case "remove_database":
		if err := s.Management.RemoveOrganizationSource(ctx, u, in.DatabaseID); err != nil {
			return nil, err
		}
		return map[string]bool{"removed": true}, nil
	case "edit_sqlite_schema":
		if !u.SystemAdmin && !ownsDB() {
			return nil, management.ErrDenied
		}
		if e := s.Catalog.EditSchema(ctx, in.DatabaseID, in.SQL); e != nil {
			return nil, e
		}
		return map[string]any{"applied": true}, nil
	case "get_database", "get_policy":
		if e := require("config.read"); e != nil {
			return nil, e
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		return s.DatabaseView(ctx, *d), nil
	case "update_database", "save_policy", "validate_policy", "configure_mcp":
		p := "config.write"
		if action == "save_policy" || action == "validate_policy" {
			p = "policy.write"
		}
		if action == "configure_mcp" {
			p = "mcp.write"
		}
		if e := require(p); e != nil {
			return nil, e
		}
		if e := require("config.read"); e != nil {
			return nil, e
		}
		if in.Database == nil || in.Database.ID != in.DatabaseID {
			return nil, errors.New("需要标识一致的 database 参数")
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		if d.Revision != in.Database.Revision {
			return nil, errors.New("配置已变更，请刷新后重试")
		}
		switch action {
		case "update_database":
			if in.Database.Name != "" {
				d.Name = in.Database.Name
			} else if in.Database.DDLEnabled == nil && in.Database.Description == nil && in.Database.Documentation == nil && in.Database.QueryTimeoutSeconds == nil && in.Database.ConnectTimeoutSeconds == nil {
				return nil, errors.New("需要数据库名称、简介、使用说明、超时设置或 ddl_enabled")
			}
			if in.Database.QueryTimeoutSeconds != nil {
				d.QueryTimeoutSeconds = in.Database.QueryTimeoutSeconds
			}
			if in.Database.ConnectTimeoutSeconds != nil {
				d.ConnectTimeoutSeconds = in.Database.ConnectTimeoutSeconds
			}
			if in.Database.Description != nil {
				d.Description = in.Database.Description
			}
			if in.Database.Documentation != nil {
				d.Documentation = in.Database.Documentation
			}
			if in.Database.DDLEnabled != nil {
				if !u.SystemAdmin && !ownsDB() {
					return nil, management.ErrDenied
				}
				if d.Driver != "sqlite" {
					return nil, errors.New("DDL 管理仅支持 SQLite 数据库")
				}
				d.DDLEnabled = in.Database.DDLEnabled
			}
			if in.Database.Connection != nil {
				d.Connection = in.Database.Connection
			}
		case "save_policy", "validate_policy":
			d.Config = in.Database.Config
		case "configure_mcp":
			d.KnowledgeEnabled = in.Database.KnowledgeEnabled
			d.MCPEnabled = in.Database.MCPEnabled
			d.MCPPath = in.Database.MCPPath
			d.Tools = in.Database.Tools
		}
		if action == "validate_policy" {
			svc, e := s.Catalog.Open(ctx, d)
			if e != nil {
				return nil, e
			}
			svc.Store.Close()
			return map[string]bool{"valid": true}, nil
		}
		if e := s.Catalog.Save(ctx, *d); e != nil {
			return nil, e
		}
		saved, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		return s.DatabaseView(ctx, *saved), nil
	case "list_table_candidates", "enroll_tables", "list_schemas":
		if e := require("config.read"); e != nil {
			return nil, e
		}
		if action == "list_table_candidates" {
			return s.Catalog.Candidates(ctx, in.DatabaseID, in.Query, in.Limit, in.Offset)
		}
		if action == "enroll_tables" {
			if e := require("policy.write"); e != nil {
				return nil, e
			}
			return s.Catalog.EnrollTables(ctx, in.DatabaseID, in.Revision, in.TableNames)
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		st, e := s.Catalog.OpenStore(ctx, d)
		if e != nil {
			return nil, e
		}
		defer st.Close()
		return st.AvailableSchemas(ctx)
	case "list_query_relationships":
		if e := require("query"); e != nil {
			return nil, e
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		if d.Discovery == nil {
			return []store.Relationship{}, nil
		}
		return catalog.VisibleRelationships(d.Discovery.Relationships, d.Discovery.Tables, d.Config, in.Table), nil
	case "get_discovery", "discover_database", "apply_discovery", "save_annotation", "save_relationships":
		if e := require("config.read"); e != nil {
			return nil, e
		}
		if action != "get_discovery" {
			if e := require("config.write"); e != nil {
				return nil, e
			}
		}
		var d *catalog.Database
		var e error
		switch action {
		case "get_discovery":
			d, e = s.Catalog.Get(in.DatabaseID)
		case "discover_database":
			d, e = s.Catalog.Discover(ctx, in.DatabaseID)
		case "apply_discovery":
			if e := require("policy.write"); e != nil {
				return nil, e
			}
			d, e = s.Catalog.ApplyDiscovery(ctx, in.DatabaseID, in.ID, in.Revision, in.Resolutions)
		case "save_relationships":
			d, e = s.Catalog.SaveRelationships(ctx, in.DatabaseID, in.Revision, in.ETag, in.Relationships)
		case "save_annotation":
			if in.Annotation == nil {
				return nil, errors.New("需要 annotation 参数")
			}
			d, e = s.Catalog.SaveAnnotation(ctx, in.DatabaseID, in.Table, in.Column, in.Revision, *in.Annotation)
		}
		if e != nil {
			return nil, e
		}
		return s.DatabaseView(ctx, *d), nil
	case "test_database_connection":
		select {
		case probeSlots <- struct{}{}:
			defer func() { <-probeSlots }()
		default:
			return nil, errors.New("连接测试繁忙，请稍后重试")
		}
		if !u.SystemAdmin {
			if in.Database == nil || in.Database.Driver == "sqlite" {
				return nil, management.ErrDenied
			}
			if e := s.selfServiceInput(&in); e != nil {
				return nil, e
			}
		}
		if in.Database == nil {
			return nil, errors.New("需要 database 参数")
		}
		d := *in.Database
		if e := d.ValidateTimeouts(); e != nil {
			return nil, e
		}
		d.Connection = store.ConnectionDefaults(d.Driver, d.Connection)
		if in.Password != "" {
			if d.Driver == "sqlite" || d.Connection == nil {
				return nil, errors.New("仅网络数据库接受连接密码")
			}
			if d.Connection.PasswordEnv != "" || d.Connection.CredentialID != "" {
				return nil, errors.New("请只提供一种数据库密码来源")
			}
			d.Connection.CredentialID = "probe"
		}
		if d.Driver == "sqlite" {
			if e := s.Management.ValidatePath(d.Path); e != nil {
				return nil, e
			}
		}
		var st *store.Store
		var e error
		if in.Password != "" {
			st, e = store.OpenConnectionWithPassword(ctx, d.Driver, d.Path, d.Connection, in.Password, s.Catalog.QueryTimeout(&d), s.Catalog.ConnectTimeout(&d))
		} else {
			st, e = store.OpenConnection(ctx, d.Driver, d.Path, d.Connection, s.Catalog.QueryTimeout(&d), s.Catalog.ConnectTimeout(&d))
		}
		if e != nil {
			return nil, e
		}
		defer st.Close()
		names, e := st.TableNames(ctx)
		if e != nil {
			return nil, e
		}
		schemas, e := st.AvailableSchemas(ctx)
		if e != nil {
			return nil, e
		}
		return map[string]any{"connected": true, "driver": d.Driver, "table_count": len(names), "schemas": schemas, "empty": len(names) == 0}, nil
	case "test_connection":
		if e := require("config.read"); e != nil {
			return nil, e
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		st, e := s.Catalog.OpenStore(ctx, d)
		if e != nil {
			return nil, e
		}
		st.Close()
		return map[string]bool{"connected": true}, nil
	case "save_database":
		if e := require("config.read"); e != nil {
			return nil, e
		}

		if in.Database == nil || in.Database.ID != in.DatabaseID {
			return nil, errors.New("数据库标识不匹配")
		}
		old, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		if !reflect.DeepEqual(old.DDLEnabled, in.Database.DDLEnabled) && !u.SystemAdmin && !ownsDB() {
			return nil, management.ErrDenied
		}
		_, maskingChanged, maskErr := catalog.MergeColumnMasking(old.Discovery, in.Database.Discovery)
		if maskErr != nil {
			return nil, maskErr
		}
		if maskingChanged {
			if e := require("policy.write"); e != nil {
				return nil, e
			}
		}
		if old.Driver != in.Database.Driver || old.Path != in.Database.Path || !store.SameConnectionTarget(old.Driver, old.Connection, in.Database.Connection) {
			return nil, errors.New("连接信息登记后固定；更换数据库目标或凭据引用请新建数据源并重新配置权限")
		}
		if !reflect.DeepEqual(old.Views, in.Database.Views) || old.QueryViewID != in.Database.QueryViewID || !reflect.DeepEqual(old.ViewsEnabled, in.Database.ViewsEnabled) {
			if e := require("view.write"); e != nil {
				return nil, e
			}
		}
		if !reflect.DeepEqual(old.Actions, in.Database.Actions) || !reflect.DeepEqual(old.ActionLibraries, in.Database.ActionLibraries) || old.WriteEnabled != in.Database.WriteEnabled || !reflect.DeepEqual(old.WriteConnection, in.Database.WriteConnection) || in.WritePassword != "" {
			if e := require("action.write"); e != nil {
				return nil, e
			}
		}
		if !reflect.DeepEqual(old.Authentication, in.Database.Authentication) && !u.SystemAdmin && (!ownsDB() || (in.Database.Authentication != nil && in.Database.Authentication.Provider != nil && in.Database.Authentication.Provider.SecretEnv != "")) {
			return nil, management.ErrDenied
		}
		if !reflect.DeepEqual(old.QueryTimeoutSeconds, in.Database.QueryTimeoutSeconds) || !reflect.DeepEqual(old.ConnectTimeoutSeconds, in.Database.ConnectTimeoutSeconds) || old.Name != in.Database.Name || !reflect.DeepEqual(old.Description, in.Database.Description) || !reflect.DeepEqual(old.Documentation, in.Database.Documentation) || !reflect.DeepEqual(old.Connection, in.Database.Connection) || !reflect.DeepEqual(old.SQLExamples, in.Database.SQLExamples) {
			if e := require("config.write"); e != nil {
				return nil, e
			}
		}
		if !reflect.DeepEqual(old.Config, in.Database.Config) {
			if e := require("policy.write"); e != nil {
				return nil, e
			}
		}
		if !reflect.DeepEqual(old.KnowledgeEnabled, in.Database.KnowledgeEnabled) || old.MCPEnabled != in.Database.MCPEnabled || old.MCPPath != in.Database.MCPPath || !reflect.DeepEqual(old.Tools, in.Database.Tools) {
			if e := require("mcp.write"); e != nil {
				return nil, e
			}
		}

		if !maskingChanged && reflect.DeepEqual(old.QueryTimeoutSeconds, in.Database.QueryTimeoutSeconds) && reflect.DeepEqual(old.ConnectTimeoutSeconds, in.Database.ConnectTimeoutSeconds) && reflect.DeepEqual(old.DDLEnabled, in.Database.DDLEnabled) && reflect.DeepEqual(old.Views, in.Database.Views) && old.QueryViewID == in.Database.QueryViewID && reflect.DeepEqual(old.ViewsEnabled, in.Database.ViewsEnabled) && in.WritePassword == "" && reflect.DeepEqual(old.Actions, in.Database.Actions) && reflect.DeepEqual(old.ActionLibraries, in.Database.ActionLibraries) && old.WriteEnabled == in.Database.WriteEnabled && reflect.DeepEqual(old.WriteConnection, in.Database.WriteConnection) && reflect.DeepEqual(old.Authentication, in.Database.Authentication) && reflect.DeepEqual(old.Connection, in.Database.Connection) && old.Name == in.Database.Name && reflect.DeepEqual(old.Description, in.Database.Description) && reflect.DeepEqual(old.Documentation, in.Database.Documentation) && reflect.DeepEqual(old.SQLExamples, in.Database.SQLExamples) && reflect.DeepEqual(old.Config, in.Database.Config) && reflect.DeepEqual(old.KnowledgeEnabled, in.Database.KnowledgeEnabled) && old.MCPEnabled == in.Database.MCPEnabled && old.MCPPath == in.Database.MCPPath && reflect.DeepEqual(old.Tools, in.Database.Tools) {
			return s.DatabaseView(ctx, *old), nil
		}
		if e := s.Catalog.SaveWithWritePassword(ctx, *in.Database, in.WritePassword); e != nil {
			return nil, e
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		return s.DatabaseView(ctx, *d), nil
	case "list_database_grants":
		if e := require("grant"); e != nil && !s.Management.OwnsSource(ctx, u.ID, in.DatabaseID) {
			return nil, e
		}
		return s.Management.Grants(ctx, in.DatabaseID)
	case "grant_database_permissions", "revoke_database_permissions":
		if _, e := s.Catalog.Get(in.DatabaseID); e != nil {
			return nil, e
		}
		if action == "revoke_database_permissions" {
			in.Permissions = []string{}
			g, _ := s.Management.Grant(ctx, in.UserID, in.DatabaseID)
			in.BusinessUserID = g.BusinessUserID
		}
		return nil, s.Management.SaveGrant(ctx, u.ID, management.Grant{UserID: in.UserID, DatabaseID: in.DatabaseID, Permissions: in.Permissions, BusinessUserID: in.BusinessUserID})
	case "preview_rewrite":
		if e := require("query"); e != nil {
			return nil, e
		}
		bid, e := s.Management.BusinessID(ctx, u.ID, in.DatabaseID)
		if in.BusinessUserID != 0 || in.BusinessUsername != "" {
			if e := require("impersonate"); e != nil {
				return nil, e
			}
			bid = identity.Resolve(in.BusinessUserID, in.BusinessUsername)
			e = nil
		}
		if e != nil {
			return nil, e
		}
		d, e := s.Catalog.Get(in.DatabaseID)
		if e != nil {
			return nil, e
		}
		svc, e := s.Catalog.Open(ctx, d)
		if e != nil {
			return nil, e
		}
		defer svc.Store.Close()
		return svc.RewriteForSubject(ctx, in.SQL, bid, in.Parameters)
	case "search_audit_events", "get_audit_page":
		if (in.DatabaseID == "" || in.PlatformOnly) && !u.SystemAdmin {
			return nil, management.ErrDenied
		}
		if in.DatabaseID != "" {
			if e := require("audit.read"); e != nil {
				return nil, e
			}
		}
		page, e := s.Management.Audit.Search(ctx, audit.Filter{DatabaseID: in.DatabaseID, PlatformOnly: in.PlatformOnly, RequestID: in.RequestID, ActorID: in.ActorID, Kind: in.Kind, Source: in.Source, Status: in.Status, Tool: in.Tool, Query: in.Query, StartedFrom: in.StartedFrom, StartedTo: in.StartedTo, MinDurationMS: in.MinDurationMS, Sort: in.Sort, Limit: in.Limit, Offset: in.Offset})
		if e != nil {
			return nil, e
		}
		if action == "search_audit_events" {
			return page.Items, nil
		}
		for _, id := range page.Actors {
			if id > 0 {
				if actor, e := s.Management.User(ctx, id); e == nil {
					page.ActorNames[id] = actor.Name
					if page.ActorNames[id] == "" {
						page.ActorNames[id] = actor.Username
					}
				}
			}
		}
		return page, nil
	case "search_knowledge":
		return s.SearchKnowledge(ctx, in)
	case "read_knowledge":
		return s.ReadKnowledge(ctx, in, true, false)
	case "list_knowledge", "get_knowledge":
		if e := require("knowledge.write"); e != nil {
			return nil, e
		}
		return s.ReadKnowledge(ctx, in, action == "get_knowledge", true)
	case "save_knowledge":
		if e := require("knowledge.write"); e != nil {
			return nil, e
		}
		if in.ID == "" || strings.Contains(in.ID, "/") || in.Name == "" || len(in.Content) > 200000 {
			return nil, errors.New("需要合法知识 ID、名称，正文最多 200000 字节")
		}
		if _, e := s.Catalog.Get(in.DatabaseID); e != nil {
			return nil, e
		}
		var saved Knowledge
		e := s.Management.UpdateRecords(ctx, "knowledge", "knowledge.save", in.DatabaseID, func(records []management.Record) ([]management.Record, error) {
			key := in.DatabaseID + "/" + in.ID
			old := Knowledge{}
			for _, r := range records {
				if r.Key == key {
					if e := json.Unmarshal([]byte(r.Data), &old); e != nil {
						return nil, e
					}
				}
			}
			if old.Revision != in.Revision {
				return nil, errors.New("知识已更新，请刷新后重试")
			}
			description := in.Description
			if description == nil {
				description = in.Summary
			}
			text := ""
			if description != nil {
				text = *description
			}
			saved = Knowledge{ID: in.ID, DatabaseID: in.DatabaseID, Name: in.Name, Description: text, Content: in.Content, Published: in.Published, Revision: old.Revision + 1}
			raw, e := json.Marshal(saved)
			return []management.Record{{Key: key, Data: string(raw)}}, e
		})
		return saved, e
	default:
		return nil, fmt.Errorf("未知管理动作 %s", action)
	}
}
func (s *Service) ReadKnowledge(ctx context.Context, in Input, full, drafts bool) (any, error) {
	return s.readKnowledge(ctx, in, full, drafts, 50)
}
func (s *Service) readKnowledge(ctx context.Context, in Input, full, drafts bool, limit int) (any, error) {
	if full && in.ID == "" {
		return nil, errors.New("需要知识 ID")
	}
	if !drafts {
		if e := guard.Require(ctx, s.Management, in.DatabaseID, "knowledge.read"); e != nil {
			return nil, e
		}
	}
	d, e := s.Catalog.Get(in.DatabaseID)
	if e != nil {
		return nil, e
	}
	if !drafts && !d.KnowledgeAvailable() {
		return nil, errors.New("该数据库未开启知识工具")
	}
	if !drafts {
		if _, business := guard.Business(ctx); business && !d.MCPEnabled {
			return nil, errors.New("该数据库未开启 MCP")
		}
	}
	in.Query = strings.TrimSpace(in.Query)
	records, e := s.Management.RecordsForDatabase(ctx, "knowledge", in.DatabaseID)
	if e != nil {
		return nil, e
	}
	matches, e := management.MatchKnowledgeRecords(records, in.Query)
	if e != nil {
		return nil, e
	}
	out := []Knowledge{}
	for _, r := range records {
		var k Knowledge
		if e = json.Unmarshal([]byte(r.Data), &k); e != nil {
			return nil, e
		}
		if k.DatabaseID != in.DatabaseID || (!drafts && !k.Published) {
			continue
		}
		if in.ID != "" && k.ID != in.ID {
			continue
		}
		if in.Query != "" && !matches[r.Key] {
			continue
		}
		if !full {
			k.Content = ""
		}
		out = append(out, k)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	if full {
		if len(out) == 0 {
			return nil, errors.New("知识不存在或不可访问")
		}
		return out[0], nil
	}
	return out, nil
}

type DatabaseCheck struct {
	At     time.Time `json:"at"`
	Failed bool      `json:"failed"`
}

type DatabaseView struct {
	LastCheck                      *DatabaseCheck           `json:"last_check,omitempty"`
	Workbook                       bool                     `json:"workbook,omitempty"`
	OrganizationID                 string                   `json:"organization_id"`
	CanRemove                      bool                     `json:"can_remove"`
	EffectiveQueryTimeoutSeconds   float64                  `json:"effective_query_timeout_seconds"`
	EffectiveConnectTimeoutSeconds float64                  `json:"effective_connect_timeout_seconds"`
	Capabilities                   map[string]bool          `json:"capabilities"`
	SchemaEditable                 bool                     `json:"schema_editable"`
	ManagementPath                 string                   `json:"management_path,omitempty"`
	AuditPath                      string                   `json:"audit_path,omitempty"`
	Access                         *management.ResolvedAuth `json:"access,omitempty"`
	MCPEndpoint                    string                   `json:"mcp_endpoint"`
	catalog.Database
	Permissions      []string `json:"permissions"`
	BusinessUserID   int64    `json:"business_user_id"`
	BusinessUsername string   `json:"business_username,omitempty"`
}

func (s *Service) DatabaseView(ctx context.Context, d catalog.Database) DatabaseView {
	u, _ := guard.User(ctx)
	g, _ := s.Management.Grant(ctx, u.ID, d.ID)
	p := g.Permissions
	if u.SystemAdmin || s.Management.OwnsSource(ctx, u.ID, d.ID) {
		p = management.Permissions
	}
	if p == nil {
		p = []string{}
	}
	capabilities := map[string]bool{"actions": d.WriteEnabled, "knowledge": d.KnowledgeAvailable(), "views": d.ViewsAvailable()}
	capabilities["bi"] = true
	if !s.Management.Can(ctx, u.ID, d.ID, "config.read") {
		d.Views = nil
		d.QueryViewID = ""
		d.Discovery = nil
		d.Authentication = nil
		d.Path = ""
		d.Connection = nil
		d.Config = nil
		d.Actions = nil
		d.ActionLibraries = nil
		d.WriteConnection = nil
		d.WriteEnabled = false
		d.Tools = nil
	}
	view := DatabaseView{EffectiveQueryTimeoutSeconds: s.Catalog.QueryTimeout(&d).Seconds(), EffectiveConnectTimeoutSeconds: s.Catalog.ConnectTimeout(&d).Seconds(), Capabilities: capabilities, SchemaEditable: s.Management.Can(ctx, u.ID, d.ID, "ddl.write") && s.Catalog.CanEditSchema(&d), MCPEndpoint: strings.TrimRight(s.MCPBase, "/") + "/" + d.MCPRoute(), Database: d, Permissions: p, BusinessUserID: g.BusinessUserID, BusinessUsername: identity.Resolve(g.BusinessUserID, u.Username).Username}
	if s.Management.Can(ctx, u.ID, d.ID, "config.read") {
		if source, e := s.Management.Source(ctx, d.ID); e == nil {
			view.ManagementPath = source.Path
			if source.Audit != nil {
				view.AuditPath = source.Audit.Path
			}
		}
		if access, e := s.Management.ResolveAuth(ctx, "DATABASE", d.ID); e == nil {
			view.Access = &access
		}
	}
	_ = s.Management.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM SOURCE_WORKBOOK WHERE SOURCE_=?)", d.ID).Scan(&view.Workbook)
	view.OrganizationID, _ = s.Management.SourceOrganization(ctx, d.ID)
	if view.Access == nil || view.Access.Local() {
		view.MCPEndpoint = strings.TrimRight(s.MCPBase, "/") + "/spaces/" + view.OrganizationID
	}
	view.CanRemove = u.SystemAdmin || s.Management.OwnsSource(ctx, u.ID, d.ID)
	return view
}
