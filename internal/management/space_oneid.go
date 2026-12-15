package management

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// SpaceAuthentication configures the single MCP endpoint of one space.
type SpaceAuthentication struct {
	AuthProvider
	Mode             string `json:"mode"`
	ServiceAccountID int64  `json:"service_account_id,omitempty"`
}

// MemberAuthentication selects the identity used by the interactive chat connector.
func (p SpaceAuthentication) MemberAuthentication() SpaceAuthentication {
	if p.Mode == "TOKEN" || p.Mode == "NONE" {
		return SpaceAuthentication{Mode: "ACCOUNT"}
	}
	return p
}

func (s *Store) SpaceAuthentication(ctx context.Context, org string) (*SpaceAuthentication, error) {
	var raw string
	err := s.DB.QueryRowContext(ctx, "SELECT PROVIDER_ FROM SPACE_ONEID WHERE ORG_=?", org).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		if _, e := s.Organization(ctx, org); e != nil {
			return nil, e
		}
		return &SpaceAuthentication{Mode: "ACCOUNT", AuthProvider: AuthProvider{ID: "space-provider", Name: "空间个人 Token", Type: "BUSINESS_ACCOUNT", Enabled: true}}, nil
	}
	if err != nil {
		return nil, err
	}
	var p SpaceAuthentication
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

func (p SpaceAuthentication) validate() error {
	if p.SecretEnv != "" {
		return errors.New("空间鉴权不支持引用服务器环境变量")
	}
	if p.Mode == "NONE" {
		return nil
	}
	if !p.Enabled || !authProviderMatches(p.Mode, p.Type) || !(p.Type == "ONEID" || p.Type == "ENTERPRISE_OAUTH" || p.Type == "STATIC_TOKEN" || p.Type == "BUSINESS_ACCOUNT") {
		return fmt.Errorf("不支持的空间鉴权配置")
	}
	return validateAuthProvider(p.AuthProvider)
}

func (s *Store) SaveSpaceOneID(ctx context.Context, org string, p *AuthProvider) error {
	if p == nil {
		return s.SaveSpaceAuthentication(ctx, org, nil)
	}
	return s.SaveSpaceAuthentication(ctx, org, &SpaceAuthentication{AuthProvider: *p, Mode: "ONEID"})
}
func (s *Store) SaveSpaceAuthentication(ctx context.Context, org string, p *SpaceAuthentication) error {
	if p != nil {
		if err := p.validate(); err != nil {
			return err
		}
	}
	return s.Change(ctx, "space.authentication.save", "", map[string]any{"organization_id": org, "enabled": p != nil}, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM SPACE_API_KEY WHERE ORG_=?", org); err != nil {
			return err
		}
		if p == nil {
			_, err := tx.ExecContext(ctx, "DELETE FROM SPACE_ONEID WHERE ORG_=?", org)
			return err
		}
		if p.Mode == "TOKEN" || p.Mode == "NONE" {
			// Each mode owns a non-login principal. Never adopt a caller-supplied account.
			copy := *p
			p = &copy

			err := tx.QueryRowContext(ctx, "SELECT ACCOUNT_ FROM SPACE_SERVICE_IDENTITY WHERE ORG_=? AND MODE_=?", org, p.Mode).Scan(&p.ServiceAccountID)
			if errors.Is(err, sql.ErrNoRows) {
				label := "匿名 MCP 服务身份"
				if p.Mode == "TOKEN" {
					label = "API Key MCP 服务身份"
				}
				err = tx.QueryRowContext(ctx, "INSERT INTO SPACE_ACCOUNT(ORG_,USERNAME_,NAME_,HASH_,ACTIVE_) VALUES(?,?,?,?,1) RETURNING ID_", org, "mcp-"+rand.Text(), label, "!").Scan(&p.ServiceAccountID)
				if err == nil {
					_, err = tx.ExecContext(ctx, "INSERT INTO SPACE_SERVICE_IDENTITY(ORG_,MODE_,ACCOUNT_) VALUES(?,?,?)", org, p.Mode, p.ServiceAccountID)
				}
			}
			if err != nil {
				return err
			}
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO SPACE_ONEID(ORG_,PROVIDER_) VALUES(?,?) ON CONFLICT(ORG_) DO UPDATE SET PROVIDER_=excluded.PROVIDER_", org, string(raw))
		return err
	})
}

// A key belongs to a single saved policy. Saving a replacement policy revokes it.
func (s *Store) SpaceAPIKey(ctx context.Context, org string, rotate bool) (string, error) {
	var key string
	err := s.Change(ctx, "space.api_key.change", "", map[string]any{"organization_id": org, "rotate": rotate}, func(tx *sql.Tx) error {
		if !rotate {
			_, err := tx.ExecContext(ctx, "DELETE FROM SPACE_API_KEY WHERE ORG_=?", org)
			return err
		}
		var raw string
		if err := tx.QueryRowContext(ctx, "SELECT PROVIDER_ FROM SPACE_ONEID WHERE ORG_=?", org).Scan(&raw); err != nil {
			return err
		}
		var cfg SpaceAuthentication
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			return err
		}
		if cfg.Mode != "TOKEN" || cfg.SecretEnv != "" {
			return ErrDenied
		}
		key = rand.Text()
		_, err := tx.ExecContext(ctx, "INSERT INTO SPACE_API_KEY(ORG_,HASH_) VALUES(?,?) ON CONFLICT(ORG_) DO UPDATE SET HASH_=excluded.HASH_", org, tokenHash(key))
		return err
	})
	if err != nil {
		return "", err
	}
	return key, nil
}

func (s *Store) SpaceOneIDGrants(ctx context.Context, org string, p AuthProvider, token string) ([]BusinessAccount, error) {
	return s.SpaceMemberGrants(ctx, org, SpaceAuthentication{AuthProvider: p, Mode: "ONEID"}, token)
}

func (s *Store) SpaceConnectorGrants(ctx context.Context, org string, cfg SpaceAuthentication, credential string) ([]BusinessAccount, error) {
	if cfg.Mode == "ACCOUNT" {
		if IsDirectoryToken(credential) {
			return s.DirectoryTokenGrants(ctx, org, credential)
		}
		return nil, ErrDenied
	}
	if cfg.Mode != "TOKEN" && cfg.Mode != "NONE" {
		return s.SpaceMemberGrants(ctx, org, cfg, credential)
	}
	if cfg.Mode == "TOKEN" {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM SPACE_API_KEY WHERE ORG_=? AND HASH_=?)", org, tokenHash(credential)).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrDenied
		}
	}
	accounts, err := s.SpaceSourceGrants(ctx, org, cfg.ServiceAccountID)
	for i := range accounts {
		accounts[i].SharedService = true
		accounts[i].AuthSpace = org
	}
	return accounts, err
}

func (s *Store) SpaceMemberGrants(ctx context.Context, org string, cfg SpaceAuthentication, token string) ([]BusinessAccount, error) {
	return s.spaceIdentityGrants(ctx, org, cfg, token, 0)
}

func (s *Store) spaceIdentityGrants(ctx context.Context, org string, cfg SpaceAuthentication, token string, expectedUser int64) ([]BusinessAccount, error) {
	p := cfg.AuthProvider
	var claims map[string]any
	var err error
	switch cfg.Mode {
	case "ONEID":
		claims, err = verifyIDToken(ctx, p, token, nil)
	case "OAUTH":
		if token == "" {
			return nil, ErrDenied
		}
		claims, err = providerRequest(ctx, p, p.UserInfoURL, "GET", token, nil)
	default:
		return nil, ErrDenied
	}
	if err != nil {
		return nil, ErrDenied
	}
	subject, ok := claims["sub"].(string)
	if !ok || subject == "" {
		return nil, ErrDenied
	}
	// Identify the OIDC account by its issuer and subject;
	// never link, provision or match a platform user by a mutable username.
	user, err := scanUser(s.DB.QueryRowContext(ctx, selectUser+" WHERE i.ISSUER_=? AND i.SUBJECT_=?", p.Issuer, subject))
	if errors.Is(err, sql.ErrNoRows) || err == nil && (!user.Active || expectedUser != 0 && (user.ID != expectedUser || !s.Member(ctx, org, user.ID))) {
		return nil, ErrDenied
	}
	if err != nil {
		return nil, err
	}
	identity, err := (ResolvedAuth{Provider: p}).Identity(org, claims)
	if err != nil {
		return nil, ErrDenied
	}
	identity.AuthSpace = org
	policy, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	identity.ID = externalID("space:"+org+":"+string(policy), subject)
	identity.AuthVersion = user.AuthVersion
	identity.Username = user.Username
	return s.directoryGrants(ctx, org, user, identity, true)
}

func GrantCapabilities(grant Grant) []string {
	var permissions []string
	for _, perm := range []string{"query", "raw_query", "knowledge.read"} {
		if slices.Contains(grant.Permissions, perm) {
			permissions = append(permissions, perm)
		}
	}
	if slices.Contains(grant.Permissions, "config.write") && slices.Contains(grant.Permissions, "raw_query") {
		permissions = append(permissions, "workbook.write")
	}
	if slices.Contains(grant.Permissions, "action.execute") {
		permissions = append(permissions, "action")
	}
	return permissions
}

func (s *Store) directoryGrants(ctx context.Context, org string, user User, identity BusinessAccount, signedRow bool) ([]BusinessAccount, error) {
	if !s.Member(ctx, org, user.ID) {
		return nil, nil
	}
	sources, err := s.OrganizationSources(ctx, org)
	if err != nil {
		return nil, err
	}
	o, err := s.Organization(ctx, org)
	if err != nil {
		return nil, err
	}
	var accounts []BusinessAccount
	for _, src := range sources {
		if user.ID == o.Owner {
			var row int64
			for _, g := range src.Grants {
				if g.UserID == user.ID {
					row = g.BusinessUserID
					break
				}
			}
			src.Grants = []Grant{{UserID: user.ID, DatabaseID: src.ID, BusinessUserID: row, Permissions: Permissions}}
		}
		for _, grant := range src.Grants {
			if grant.UserID != user.ID || signedRow && grant.BusinessUserID != 0 && grant.BusinessUserID != identity.BusinessUserID {
				continue
			}
			permissions := GrantCapabilities(grant)
			if len(permissions) == 0 {
				continue
			}
			a := identity
			if !signedRow {
				a.BusinessUserID = grant.BusinessUserID
				if grant.BusinessUserID == 0 {
					a.BusinessUsername = user.Username
				}
			}
			a.DatabaseID = src.ID
			a.Permissions = permissions
			accounts = append(accounts, a)
		}
	}
	return accounts, nil
}
