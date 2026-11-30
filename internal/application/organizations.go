package application

import (
	"context"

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
	case in.Upload != nil:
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
	return map[string]any{"members": members, "sources": sources, "permissions": permissions}, nil
}

var probeSlots = make(chan struct{}, 8)
