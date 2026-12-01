package management

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const directoryPrefix = "dsp_"

func IsDirectoryToken(token string) bool { return strings.HasPrefix(token, directoryPrefix) }

type CredentialInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username"`
	Created  int64  `json:"created"`
	Expires  int64  `json:"expires"`
	Legacy   bool   `json:"legacy"`
}

func (s *Store) IssueDirectoryToken(ctx context.Context, org string, u User, name string, seconds int) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 || seconds < 60 || seconds > 31536000 {
		return "", fmt.Errorf("请填写凭据名称，有效期为 1 分钟至 365 天")
	}
	cfg, err := s.SpaceAuthentication(ctx, org)
	if err != nil {
		return "", err
	}
	if cfg != nil && cfg.Mode != "ACCOUNT" {
		return "", fmt.Errorf("此空间当前不接受个人 Token")
	}
	token := directoryPrefix + rand.Text()
	err = s.Change(ctx, "space.personal_token.issue", "", map[string]any{"organization_id": org, "user_id": u.ID}, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, `INSERT INTO DIRECTORY_TOKEN(ID_,HASH_,ORG_,USER_,VERSION_,NAME_,CREATED_,EXPIRES_)
 SELECT ?,?,O.ID_,U.ID_,U.AUTH_VERSION_,?,unixepoch(),unixepoch()+? FROM ORGANIZATION O JOIN PLATFORM_USER U ON U.ID_=? AND U.ACTIVE_=1 AND U.AUTH_VERSION_=? WHERE O.ID_=? AND (O.OWNER_=U.ID_ OR EXISTS(SELECT 1 FROM ORG_MEMBER M WHERE M.ORG_=O.ID_ AND M.USER_=U.ID_))`, rand.Text(), tokenHash(token), name, seconds, u.ID, u.AuthVersion, org)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err == nil && n != 1 {
			return ErrDenied
		}
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) DirectoryTokenGrants(ctx context.Context, org, token string) ([]BusinessAccount, error) {
	u, err := scanUser(s.DB.QueryRowContext(ctx, selectUser+` WHERE u.ACTIVE_=1 AND EXISTS(SELECT 1 FROM DIRECTORY_TOKEN T WHERE T.USER_=u.ID_ AND T.VERSION_=u.AUTH_VERSION_ AND T.ORG_=? AND T.HASH_=? AND T.EXPIRES_>unixepoch())`, org, tokenHash(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrDenied
	}
	if err != nil {
		return nil, err
	}
	if !s.Member(ctx, org, u.ID) {
		return nil, ErrDenied
	}
	a := BusinessAccount{ID: externalID("space-directory:"+org, fmt.Sprint(u.ID)), Username: u.Username, Name: u.Name, Active: true, AuthVersion: u.AuthVersion, AuthSpace: org}
	return s.directoryGrants(ctx, org, u, a, false)
}

func (s *Store) SpaceCredentials(ctx context.Context, org string, u User) ([]CredentialInfo, error) {
	owner, err := s.Organization(ctx, org)
	if err != nil {
		return nil, err
	}
	admin := owner.Owner == u.ID || u.SystemAdmin
	if !admin && !s.Member(ctx, org, u.ID) {
		return nil, ErrDenied
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT T.ID_,T.NAME_,U.USERNAME_,T.CREATED_,T.EXPIRES_,0 FROM DIRECTORY_TOKEN T JOIN PLATFORM_USER U ON U.ID_=T.USER_ WHERE T.ORG_=? AND (? OR T.USER_=?)
 UNION ALL SELECT 'legacy:'||T.HASH_,'',A.USERNAME_,0,T.EXPIRES_,1 FROM SPACE_TOKEN T JOIN SPACE_ACCOUNT A ON A.ID_=T.ACCOUNT_ WHERE A.ORG_=? AND ? ORDER BY 4 DESC`, org, admin, u.ID, org, admin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CredentialInfo{}
	for rows.Next() {
		var c CredentialInfo
		if err := rows.Scan(&c.ID, &c.Name, &c.Username, &c.Created, &c.Expires, &c.Legacy); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) RevokeSpaceCredential(ctx context.Context, org string, u User, id string) error {
	return s.Change(ctx, "space.personal_token.revoke", "", map[string]any{"organization_id": org, "actor": u.ID}, func(tx *sql.Tx) error {
		var owner int64
		if err := tx.QueryRowContext(ctx, "SELECT OWNER_ FROM ORGANIZATION WHERE ID_=?", org).Scan(&owner); err != nil {
			return err
		}
		admin := owner == u.ID || u.SystemAdmin
		var r sql.Result
		var err error
		if hash, legacy := strings.CutPrefix(id, "legacy:"); legacy {
			if !admin {
				return ErrDenied
			}
			r, err = tx.ExecContext(ctx, "DELETE FROM SPACE_TOKEN WHERE HASH_=? AND ACCOUNT_ IN(SELECT ID_ FROM SPACE_ACCOUNT WHERE ORG_=?)", hash, org)
		} else {
			r, err = tx.ExecContext(ctx, "DELETE FROM DIRECTORY_TOKEN WHERE ID_=? AND ORG_=? AND (USER_=? OR ?)", id, org, u.ID, admin)
		}
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err == nil && n != 1 {
			return ErrDenied
		}
		return err
	})
}
