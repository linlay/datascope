package application

import (
	"context"
	"slices"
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

type executionGrant struct {
	Database string `json:"database"`
	Username string `json:"username"`
	Kind     string `json:"kind"`
	Active   bool   `json:"active"`
}

func (s *Service) spaceExecutionGrants(ctx context.Context, u management.User, org string) ([]executionGrant, error) {
	o, err := s.Management.Organization(ctx, org)
	if err != nil {
		return nil, err
	}
	if !u.SystemAdmin && o.Owner != u.ID {
		return nil, management.ErrDenied
	}
	sources, err := s.Management.OrganizationSources(ctx, org)
	if err != nil {
		return nil, err
	}
	result := []executionGrant{}
	for _, src := range sources {
		for _, g := range src.Grants {
			if slices.Contains(g.Permissions, "action.execute") {
				user, err := s.Management.User(ctx, g.UserID)
				if err != nil {
					return nil, err
				}
				result = append(result, executionGrant{src.Name, user.Username, user.Source, user.Active})
			}
		}
		business, err := s.Management.BusinessAccountsInSpace(ctx, org, src.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range business {
			if slices.Contains(a.Permissions, "action") {
				result = append(result, executionGrant{src.Name, a.Username, "space", a.Active})
			}
		}
	}
	return result, nil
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
	accounts, err := s.Management.SpaceAccounts(ctx, id)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Management.SpaceAuthentication(ctx, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"space_authentication": cfg, "business_accounts": accounts, "mcp_endpoint": strings.TrimRight(s.MCPBase, "/") + "/spaces/" + id, "members": members, "sources": sources, "permissions": management.Permissions}, nil
}

var probeSlots = make(chan struct{}, 8)
