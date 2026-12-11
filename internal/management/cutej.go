package management

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

type CuteJConfig struct {
	Enabled         bool   `json:"enabled"`
	ClientID        string `json:"client_id"`
	Issuer          string `json:"issuer"`
	JWKSURL         string `json:"jwks_url"`
	PublicKeyPEM    string `json:"public_key_pem"`
	BusinessIDClaim string `json:"business_id_claim"`
}

func (c CuteJConfig) authentication() SpaceAuthentication {
	return SpaceAuthentication{Mode: "ONEID", AuthProvider: AuthProvider{
		ID: "cutej", Name: "cuteJ", Type: "ONEID", Enabled: c.Enabled,
		Audience: c.ClientID, Issuer: c.Issuer, JWKSURL: c.JWKSURL,
		PublicKeyPEM: c.PublicKeyPEM, BusinessIDClaim: c.BusinessIDClaim,
	}}
}

func (s *Store) CuteJConfig(ctx context.Context) (CuteJConfig, error) {
	var cfg CuteJConfig
	var raw string
	err := s.DB.QueryRowContext(ctx, "SELECT CONFIG_JSON_ FROM CUTEJ_SETTING WHERE ID_=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal([]byte(raw), &cfg)
	return cfg, err
}

func (s *Store) SaveCuteJConfig(ctx context.Context, cfg CuteJConfig) error {
	if cfg.Enabled {
		if err := cfg.authentication().validate(); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.Change(ctx, "cutej.settings.save", "", map[string]any{"enabled": cfg.Enabled}, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO CUTEJ_SETTING VALUES(1,?) ON CONFLICT(ID_) DO UPDATE SET CONFIG_JSON_=excluded.CONFIG_JSON_", string(raw))
		return err
	})
}

func (s *Store) CuteJGrants(ctx context.Context, org string, memberID int64, token string) ([]BusinessAccount, error) {
	cfg, err := s.CuteJConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled || memberID <= 0 {
		return nil, ErrDenied
	}
	accounts, err := s.spaceIdentityGrants(ctx, org, cfg.authentication(), token, memberID)
	for i := range accounts {
		accounts[i].CuteJMemberID = memberID
	}
	return accounts, err
}
