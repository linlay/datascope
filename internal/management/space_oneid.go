package management

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

func (s *Store) SpaceOneID(ctx context.Context, org string) (*AuthProvider, error) {
	var raw string
	err := s.DB.QueryRowContext(ctx, "SELECT PROVIDER_ FROM SPACE_ONEID WHERE ORG_=?", org).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p AuthProvider
	if err = json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	if p.Type != "ONEID" || !p.Enabled {
		return nil, ErrDenied
	}
	return &p, nil
}

// Copy the trusted public verification settings into the space. Subsequent
// changes to the template source cannot silently change this trust boundary.
func (s *Store) SaveSpaceOneID(ctx context.Context, org string, p *AuthProvider) error {
	if p != nil {
		if p.Type != "ONEID" || !p.Enabled {
			return ErrDenied
		}
		if err := validateAuthProvider(*p); err != nil {
			return err
		}
	}
	return s.Change(ctx, "space.oneid.save", "", map[string]any{"organization_id": org, "enabled": p != nil}, func(tx *sql.Tx) error {
		if p == nil {
			_, err := tx.ExecContext(ctx, "DELETE FROM SPACE_ONEID WHERE ORG_=?", org)
			return err
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO SPACE_ONEID(ORG_,PROVIDER_) VALUES(?,?) ON CONFLICT(ORG_) DO UPDATE SET PROVIDER_=excluded.PROVIDER_", org, string(raw))
		return err
	})
}

func (s *Store) SpaceOneIDGrants(ctx context.Context, org string, p AuthProvider, token string) ([]BusinessAccount, error) {
	claims, err := verifyIDToken(ctx, p, token, nil)
	if err != nil {
		return nil, ErrDenied
	}
	subject, ok := claims["sub"].(string)
	if !ok || subject == "" {
		return nil, ErrDenied
	}
	// Platform OIDC bindings are keyed by the standard issuer and subject;
	// never link, provision or match a platform user by a mutable username.
	user, err := scanUser(s.DB.QueryRowContext(ctx, selectUser+" WHERE i.ISSUER_=? AND i.SUBJECT_=?", p.Issuer, subject))
	if errors.Is(err, sql.ErrNoRows) || err == nil && !user.Active {
		return nil, ErrDenied
	}
	if err != nil {
		return nil, err
	}
	identity, err := (ResolvedAuth{Provider: p}).Identity(org, claims)
	if err != nil {
		return nil, ErrDenied
	}
	if !s.Member(ctx, org, user.ID) {
		return nil, nil
	}
	sources, err := s.OrganizationSources(ctx, org)
	if err != nil {
		return nil, err
	}
	profile := ResolvedAuth{Policy: AuthPolicy{Mode: "ONEID"}, Provider: p}
	identity.SpaceOneID = org
	identity.ID = externalID("space-oneid:"+org+":"+profile.SpaceProfile(""), subject)
	identity.AuthVersion = user.AuthVersion
	identity.Username = user.Username
	var accounts []BusinessAccount
	for _, src := range sources {
		for _, grant := range src.Grants {
			if grant.UserID != user.ID || grant.BusinessUserID != 0 && grant.BusinessUserID != identity.BusinessUserID {
				continue
			}
			var permissions []string
			for _, perm := range []string{"query", "raw_query", "knowledge.read"} {
				if slices.Contains(grant.Permissions, perm) {
					permissions = append(permissions, perm)
				}
			}
			if slices.Contains(grant.Permissions, "action.execute") {
				permissions = append(permissions, "action")
			}
			if len(permissions) == 0 {
				continue
			}
			a := identity
			a.DatabaseID = src.ID
			a.Permissions = permissions
			accounts = append(accounts, a)
		}
	}
	return accounts, nil
}
