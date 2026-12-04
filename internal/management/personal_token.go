package management

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

const directoryPrefix = "dsp_"

func IsDirectoryToken(token string) bool { return strings.HasPrefix(token, directoryPrefix) }

type CredentialInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Username   string `json:"username"`
	Created    int64  `json:"created"`
	Expires    int64  `json:"expires"`
	OwnDefault bool   `json:"own_default,omitempty"`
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
	if cfg.MemberAuthentication().Mode != "ACCOUNT" {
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

// DefaultPersonalToken returns only the current member's reusable credential.
func (s *Store) DefaultPersonalToken(ctx context.Context, org string, u User) (string, error) {
	var token string
	err := s.Change(ctx, "space.personal_token.default", "", map[string]any{"organization_id": org, "user_id": u.ID}, func(tx *sql.Tx) error {
		var allowed bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(
    SELECT 1 FROM ORGANIZATION O JOIN PLATFORM_USER U ON U.ID_=? AND U.ACTIVE_=1 AND U.AUTH_VERSION_=?
    LEFT JOIN SPACE_ONEID S ON S.ORG_=O.ID_
    WHERE O.ID_=? AND COALESCE(json_extract(S.PROVIDER_, '$.mode'),'ACCOUNT') IN ('ACCOUNT','TOKEN','NONE')
      AND (O.OWNER_=U.ID_ OR EXISTS(SELECT 1 FROM ORG_MEMBER M WHERE M.ORG_=O.ID_ AND M.USER_=U.ID_)))`, u.ID, u.AuthVersion, org).Scan(&allowed)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrDenied
		}
		var id, hash string
		err = tx.QueryRowContext(ctx, "SELECT ID_,HASH_ FROM DIRECTORY_TOKEN WHERE ORG_=? AND USER_=? AND VERSION_=? AND EXPIRES_=0", org, u.ID, u.AuthVersion).Scan(&id, &hash)
		fresh := errors.Is(err, sql.ErrNoRows)
		if !fresh && err != nil {
			return err
		}
		if fresh {
			id = rand.Text()
		}
		path := s.Path + ".personal-token.key"
		key, err := os.ReadFile(path)
		if os.IsNotExist(err) && fresh {
			var existing bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM DIRECTORY_TOKEN WHERE EXPIRES_=0)").Scan(&existing); err != nil {
				return err
			}
			if !existing {
				if err := publishCredentialKey(path); err != nil {
					return err
				}
				key, err = os.ReadFile(path)
			}
		}
		if err != nil || len(key) != 32 {
			return errors.New("无法读取个人 Token 密钥，请检查服务端密钥备份")
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(id))
		token = directoryPrefix + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		if !fresh {
			if hash != tokenHash(token) {
				return errors.New("个人 Token 密钥不匹配，请检查服务端密钥备份")
			}
			return nil
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO DIRECTORY_TOKEN(ID_,HASH_,ORG_,USER_,VERSION_,NAME_,CREATED_,EXPIRES_)
   VALUES(?,?,?,?,?,'默认个人 Token',unixepoch(),0)`, id, tokenHash(token), org, u.ID, u.AuthVersion)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) DirectoryTokenGrants(ctx context.Context, org, token string) ([]BusinessAccount, error) {
	return s.MemberTokenGrants(ctx, org, token, 0)
}

// MemberTokenGrants optionally binds a connector to one platform user.
func (s *Store) MemberTokenGrants(ctx context.Context, org, token string, memberID int64) ([]BusinessAccount, error) {
	u, err := scanUser(s.DB.QueryRowContext(ctx, selectUser+` WHERE u.ACTIVE_=1 AND EXISTS(SELECT 1 FROM DIRECTORY_TOKEN T WHERE T.USER_=u.ID_ AND T.VERSION_=u.AUTH_VERSION_ AND T.ORG_=? AND T.HASH_=? AND (T.EXPIRES_=0 OR T.EXPIRES_>unixepoch()))`, org, tokenHash(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrDenied
	}
	if err != nil {
		return nil, err
	}
	if (memberID != 0 && memberID != u.ID) || !s.Member(ctx, org, u.ID) {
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
	rows, err := s.DB.QueryContext(ctx, `SELECT T.ID_,T.NAME_,U.USERNAME_,T.CREATED_,T.EXPIRES_,(T.EXPIRES_=0 AND T.USER_=? AND T.VERSION_=?) FROM DIRECTORY_TOKEN T JOIN PLATFORM_USER U ON U.ID_=T.USER_ WHERE T.ORG_=? AND (? OR T.USER_=?) ORDER BY T.CREATED_ DESC`, u.ID, u.AuthVersion, org, admin, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CredentialInfo{}
	for rows.Next() {
		var c CredentialInfo
		if err := rows.Scan(&c.ID, &c.Name, &c.Username, &c.Created, &c.Expires, &c.OwnDefault); err != nil {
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
		r, err := tx.ExecContext(ctx, "DELETE FROM DIRECTORY_TOKEN WHERE ID_=? AND ORG_=? AND (USER_=? OR ?)", id, org, u.ID, admin)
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
