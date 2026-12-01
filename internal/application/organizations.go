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

type spaceProviderChoice struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Profile  string `json:"profile"`
	provider management.AuthProvider
}

func (s *Service) spaceOneIDChoices(ctx context.Context, sources []management.OrganizationSource) ([]spaceProviderChoice, error) {
	providers, err := s.Management.GlobalAuthProviders(ctx)
	if err != nil {
		return nil, err
	}
	choices := []spaceProviderChoice{}
	add := func(key, name string, p management.ResolvedAuth) {
		if p.Policy.Mode == "ONEID" && p.Provider.Type == "ONEID" && p.Provider.Enabled {
			choices = append(choices, spaceProviderChoice{key, name, p.SpaceProfile(""), p.Provider})
		}
	}
	for _, p := range providers {
		add("global/"+p.ID, p.Name, management.ResolvedAuth{Policy: management.AuthPolicy{Mode: "ONEID"}, Provider: p})
	}
	for _, src := range sources {
		p, e := s.Management.ResolveAuth(ctx, "DATABASE", src.ID)
		if e == nil {
			add("database/"+src.ID, src.Name, p)
		}
	}
	return choices, nil
}

func (s *Service) configureSpaceOneID(ctx context.Context, u management.User, in Input) error {
	org, err := s.Management.Organization(ctx, in.OrganizationID)
	if err != nil || (!u.SystemAdmin && org.Owner != u.ID) || in.Enabled == nil {
		return management.ErrDenied
	}
	if !*in.Enabled {
		return s.Management.SaveSpaceOneID(ctx, org.ID, nil)
	}
	sources, err := s.Management.OrganizationSources(ctx, org.ID)
	if err != nil {
		return err
	}
	choices, err := s.spaceOneIDChoices(ctx, sources)
	if err != nil {
		return err
	}
	for _, choice := range choices {
		if choice.Key == in.Source && choice.Profile == in.ID {
			return s.Management.SaveSpaceOneID(ctx, org.ID, &choice.provider)
		}
	}
	return management.ErrDenied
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
	choices, err := s.spaceOneIDChoices(ctx, sources)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Management.SpaceAuthentication(ctx, id)
	if err != nil {
		return nil, err
	}
	var spaceProvider *management.AuthProvider
	if cfg != nil && cfg.Mode == "ONEID" {
		spaceProvider = &cfg.AuthProvider
	}
	return map[string]any{"space_authentication": cfg, "space_oneid": spaceProvider, "oneid_choices": choices, "connector_options": options, "business_accounts": accounts, "mcp_endpoint": strings.TrimRight(s.MCPBase, "/") + "/spaces/" + id, "members": members, "sources": sources, "permissions": permissions}, nil
}

var probeSlots = make(chan struct{}, 8)
