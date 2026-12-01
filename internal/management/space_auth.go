package management

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
)

// SpaceProfile groups sources that trust the same credential provider. Database
// account tokens, local OAuth realms and generated API keys are database-bound.
func (p ResolvedAuth) SpaceProfile(source string) string {
	realm := ""
	if p.Policy.Mode == "ACCOUNT" || p.Provider.Type == "DEMO_OAUTH" || p.Policy.Mode == "TOKEN" && p.Provider.SecretEnv == "" {
		realm = source
	}
	raw, _ := json.Marshal([]any{p.Policy.Mode, p.Provider, realm})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (s *Store) SpaceAuthSources(ctx context.Context, org string) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT A.SOURCE_, A.PROFILE_ FROM SPACE_AUTH_SOURCE A JOIN ORG_SOURCE O ON O.SOURCE_=A.SOURCE_ AND O.ORG_=A.ORG_ JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=O.SOURCE_ AND R.STATE_='ACTIVE' WHERE A.ORG_=? ORDER BY A.SOURCE_`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, err
		}
		out[id] = key
	}
	return out, rows.Err()
}

func (s *Store) PublishSpaceAuth(ctx context.Context, org, database, profile string, enable bool) error {
	return s.Change(ctx, "space_auth.publish", database, map[string]any{"organization_id": org, "enabled": enable}, func(tx *sql.Tx) error {
		if !enable {
			_, err := tx.ExecContext(ctx, "DELETE FROM SPACE_AUTH_SOURCE WHERE SOURCE_=? AND ORG_=?", database, org)
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO SPACE_AUTH_SOURCE(SOURCE_,ORG_,PROFILE_) SELECT SOURCE_,ORG_,? FROM ORG_SOURCE WHERE SOURCE_=? AND ORG_=? ON CONFLICT(SOURCE_) DO UPDATE SET PROFILE_=excluded.PROFILE_, ORG_=excluded.ORG_`, profile, database, org)
		if err != nil {
			return err
		}
		return checkGrantChange(res, nil)
	})
}
