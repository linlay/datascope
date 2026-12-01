package application

import (
	"context"
	"strings"

	"datascope-server/internal/audit"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
)

func (s *Service) selfServiceInput(in *Input) error {
	d := in.Database
	if d == nil {
		return management.ErrDenied
	}
	clean := catalog.Database{Name: d.Name, Driver: d.Driver}
	switch {
	case in.Upload != nil || len(in.Workbooks) > 0:
	case in.CreateSQLite && d.Driver == "sqlite":
		clean.Path = "db_" + audit.ID() + ".sqlite3"
	case d.Driver == "sqlite":
		return management.ErrDenied
	default:
		if d.Connection == nil || d.Connection.PasswordEnv != "" || d.Connection.CredentialID != "" {
			return management.ErrDenied
		}
		clean.Connection = d.Connection
	}
	in.Database = &clean
	return nil
}
func (s *Service) organizationSettings(ctx context.Context, u management.User, id string) (any, error) {
	o, err := s.Management.Organization(ctx, id)
	if err != nil {
		return nil, err
	}
	if !u.SystemAdmin && o.Owner != u.ID {
		return nil, management.ErrDenied
	}
	members, err := s.Management.Members(ctx, id)
	if err != nil {
		return nil, err
	}
	sources, err := s.Management.OrganizationSources(ctx, id)
	if err != nil {
		return nil, err
	}
	permissions := management.OrganizationPermissions
	if u.SystemAdmin {
		permissions = management.Permissions
	}
	accounts, err := s.Management.SpaceAccounts(ctx, id)
	if err != nil {
		return nil, err
	}
	published, err := s.Management.SpaceAuthSources(ctx, id)
	if err != nil {
		return nil, err
	}
	type option struct {
		Source    string `json:"source"`
		Profile   string `json:"profile"`
		Mode      string `json:"mode"`
		Provider  string `json:"provider"`
		Header    string `json:"header,omitempty"`
		Published bool   `json:"published"`
	}
	options := []option{}
	for _, src := range sources {
		d, err := s.Catalog.GetContext(ctx, src.ID)
		if err != nil || !d.MCPEnabled {
			continue
		}
		p, err := s.Management.ResolveAuth(ctx, "DATABASE", src.ID)
		if err != nil {
			continue
		}
		key := p.SpaceProfile(src.ID)
		options = append(options, option{src.ID, key, p.Policy.Mode, p.Provider.Name, p.Provider.HeaderName, p.MatchesSpacePublication(src.ID, published[src.ID], key)})
	}
	return map[string]any{"connector_options": options, "business_accounts": accounts, "mcp_endpoint": strings.TrimRight(s.MCPBase, "/") + "/spaces/" + id, "members": members, "sources": sources, "permissions": permissions}, nil
}

var probeSlots = make(chan struct{}, 8)
