package management

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// BusinessAccount is a space identity projected onto a single source grant.
type BusinessAccount struct {
	ExternalSubject string   `json:"-"`
	SharedService   bool     `json:"-"`
	AuthSpace       string   `json:"-"`
	ID              int64    `json:"id"`
	DatabaseID      string   `json:"database_id"`
	Username        string   `json:"username"`
	Name            string   `json:"name"`
	BusinessUserID  int64    `json:"business_user_id"`
	Permissions     []string `json:"permissions"`

	Active      bool  `json:"active"`
	AuthVersion int64 `json:"revision"`
}

var BusinessPermissions = []string{"query", "knowledge.read", "raw_query", "action"}

type SpaceAccount struct {
	Service  bool   `json:"service,omitempty"`
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Active   bool   `json:"active"`
	Revision int64  `json:"revision"`
}

func (s *Store) SpaceAccounts(ctx context.Context, org string) ([]SpaceAccount, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT ID_,USERNAME_,NAME_,ACTIVE_,VERSION_, EXISTS(SELECT 1 FROM SPACE_SERVICE_IDENTITY WHERE ACCOUNT_=SPACE_ACCOUNT.ID_) FROM SPACE_ACCOUNT WHERE ORG_=? ORDER BY USERNAME_", org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpaceAccount{}
	for rows.Next() {
		var a SpaceAccount
		if err = rows.Scan(&a.ID, &a.Username, &a.Name, &a.Active, &a.Revision, &a.Service); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func saveSpaceAccount(ctx context.Context, tx *sql.Tx, org string, a SpaceAccount, password string) (int64, error) {
	if strings.TrimSpace(a.Username) == "" || len(a.Username) > 128 || strings.TrimSpace(a.Name) == "" {
		return 0, errors.New("需要空间账号和姓名")
	}
	hash := ""
	if password != "" || a.Revision == 0 {
		if len(password) < 6 {
			return 0, errors.New("密码至少 6 字符")
		}
		var err error
		hash, err = passwordHash(password)
		if err != nil {
			return 0, err
		}
	}
	var id int64
	if a.Revision == 0 {
		err := tx.QueryRowContext(ctx, "INSERT INTO SPACE_ACCOUNT(ORG_,USERNAME_,NAME_,HASH_,ACTIVE_) VALUES(?,?,?,?,?) RETURNING ID_", org, a.Username, a.Name, hash, a.Active).Scan(&id)
		return id, err
	}
	err := tx.QueryRowContext(ctx, "UPDATE SPACE_ACCOUNT SET NAME_=?,ACTIVE_=?,HASH_=COALESCE(NULLIF(?,''),HASH_),VERSION_=VERSION_+1 WHERE ORG_=? AND USERNAME_=? AND VERSION_=? AND ID_ NOT IN (SELECT ACCOUNT_ FROM SPACE_SERVICE_IDENTITY) RETURNING ID_", a.Name, a.Active, hash, org, a.Username, a.Revision).Scan(&id)
	return id, err
}

func (s *Store) SaveSpaceAccount(ctx context.Context, org string, a SpaceAccount, password string) error {
	return s.Change(ctx, "space_account.save", "", map[string]any{"organization_id": org, "username": a.Username, "active": a.Active}, func(tx *sql.Tx) error {
		id, err := saveSpaceAccount(ctx, tx, org, a, password)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM SPACE_TOKEN WHERE ACCOUNT_=?", id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE SPACE_SOURCE_GRANT SET VERSION_=VERSION_+1 WHERE ACCOUNT_=?", id)
		return err
	})
}

const grantSelect = `SELECT A.ID_, G.SOURCE_, A.USERNAME_, A.NAME_, G.SUBJECT_, G.PERMISSIONS_, A.ACTIVE_, G.VERSION_
 FROM SPACE_SOURCE_GRANT G JOIN SPACE_ACCOUNT A ON A.ID_=G.ACCOUNT_
 JOIN ORG_SOURCE O ON O.SOURCE_=G.SOURCE_ AND O.ORG_=A.ORG_
 JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=O.SOURCE_ AND R.STATE_='ACTIVE' `

func scanGrant(row interface{ Scan(...any) error }) (BusinessAccount, error) {
	var a BusinessAccount
	var permissions string
	err := row.Scan(&a.ID, &a.DatabaseID, &a.Username, &a.Name, &a.BusinessUserID, &permissions, &a.Active, &a.AuthVersion)
	if err == nil {
		err = json.Unmarshal([]byte(permissions), &a.Permissions)
	}
	return a, err
}
func (s *Store) BusinessAccount(ctx context.Context, database, username string) (BusinessAccount, error) {
	return scanGrant(s.DB.QueryRowContext(ctx, grantSelect+" WHERE G.SOURCE_=? AND A.USERNAME_=? AND A.ID_ NOT IN (SELECT ACCOUNT_ FROM SPACE_SERVICE_IDENTITY)", database, username))
}
func (s *Store) BusinessAccountID(ctx context.Context, database string, id int64) (BusinessAccount, error) {
	return scanGrant(s.DB.QueryRowContext(ctx, grantSelect+" WHERE G.SOURCE_=? AND A.ID_=?", database, id))
}
func (s *Store) BusinessAccounts(ctx context.Context, database string) ([]BusinessAccount, error) {
	return s.businessGrants(ctx, " WHERE G.SOURCE_=? ORDER BY A.USERNAME_", database)
}
func (s *Store) BusinessAccountsInSpace(ctx context.Context, org, database string) ([]BusinessAccount, error) {
	return s.businessGrants(ctx, " WHERE A.ORG_=? AND G.SOURCE_=? ORDER BY A.USERNAME_", org, database)
}
func (s *Store) SpaceSourceGrants(ctx context.Context, org string, accountID int64) ([]BusinessAccount, error) {
	return s.businessGrants(ctx, " WHERE A.ORG_=? AND A.ID_=? AND A.ACTIVE_=1 ORDER BY G.SOURCE_", org, accountID)
}
func (s *Store) businessGrants(ctx context.Context, where string, args ...any) ([]BusinessAccount, error) {
	rows, err := s.DB.QueryContext(ctx, grantSelect+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BusinessAccount{}
	for rows.Next() {
		a, e := scanGrant(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *Store) AuthenticateBusiness(ctx context.Context, database, username, password string) (BusinessAccount, error) {
	var hash string
	err := s.DB.QueryRowContext(ctx, "SELECT A.HASH_ FROM SPACE_ACCOUNT A JOIN ORG_SOURCE O ON O.ORG_=A.ORG_ WHERE O.SOURCE_=? AND A.USERNAME_=? AND A.ACTIVE_=1", database, username).Scan(&hash)
	if err != nil || !verify(password, hash) {
		return BusinessAccount{}, ErrDenied
	}
	return s.BusinessAccount(ctx, database, username)
}
func saveSourceGrant(ctx context.Context, tx *sql.Tx, org string, a BusinessAccount, version int64) error {
	for _, p := range a.Permissions {
		if !slices.Contains(BusinessPermissions, p) {
			return errors.New("无效的业务能力")
		}
	}
	if a.BusinessUserID < 0 {
		return errors.New("无效的业务身份")
	}
	perms, err := json.Marshal(a.Permissions)
	if err != nil {
		return err
	}
	var id int64
	err = tx.QueryRowContext(ctx, "SELECT A.ID_ FROM SPACE_ACCOUNT A JOIN ORG_SOURCE O ON O.ORG_=A.ORG_ WHERE A.ORG_=? AND A.USERNAME_=? AND O.SOURCE_=?", org, a.Username, a.DatabaseID).Scan(&id)
	if err != nil {
		return err
	}

	if version == 0 {
		_, err = tx.ExecContext(ctx, "INSERT INTO SPACE_SOURCE_GRANT(ACCOUNT_,SOURCE_,SUBJECT_,PERMISSIONS_) VALUES(?,?,?,?)", id, a.DatabaseID, a.BusinessUserID, string(perms))
		return err
	}
	res, err := tx.ExecContext(ctx, "UPDATE SPACE_SOURCE_GRANT SET SUBJECT_=?,PERMISSIONS_=?,VERSION_=VERSION_+1 WHERE ACCOUNT_=? AND SOURCE_=? AND VERSION_=?", a.BusinessUserID, string(perms), id, a.DatabaseID, version)
	return checkGrantChange(res, err)
}
func checkGrantChange(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("授权已变更，请刷新后重试")
	}
	return err
}
func (s *Store) SaveSourceGrant(ctx context.Context, org string, a BusinessAccount, version int64) error {
	return s.Change(ctx, "space_source_grant.save", a.DatabaseID, map[string]any{"organization_id": org, "username": a.Username, "permissions": a.Permissions, "business_user_id": a.BusinessUserID}, func(tx *sql.Tx) error {
		return saveSourceGrant(ctx, tx, org, a, version)
	})
}

// SaveBusinessAccount provisions an identity and its initial grant atomically for
// configuration imports. Existing identities receive grants through SaveSourceGrant.
func (s *Store) SaveBusinessAccount(ctx context.Context, a BusinessAccount, password string, version int64) (BusinessAccount, error) {
	org, err := s.SourceOrganization(ctx, a.DatabaseID)
	if err != nil {
		return a, err
	}
	if org == LegacyOrganization {
		if err = s.MigrateOrganizations(ctx); err != nil {
			return a, err
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return a, err
	}
	defer tx.Rollback()
	var revision int64
	var priorHash, priorName string
	var priorActive bool
	err = tx.QueryRowContext(ctx, "SELECT VERSION_,HASH_,NAME_,ACTIVE_ FROM SPACE_ACCOUNT WHERE ORG_=? AND USERNAME_=?", org, a.Username).Scan(&revision, &priorHash, &priorName, &priorActive)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return a, err
	}
	if revision != 0 && version == 0 && !verify(password, priorHash) {
		return a, errors.New("空间内已有同名账号，请通过空间账号授权")
	}
	identityChanged := password != "" || priorActive != a.Active || priorName != a.Name
	if revision == 0 || version != 0 && identityChanged {
		if _, err = saveSpaceAccount(ctx, tx, org, SpaceAccount{Username: a.Username, Name: a.Name, Active: a.Active, Revision: revision}, password); err != nil {
			return a, err
		}
	}
	if version > 0 && identityChanged {
		if _, err = tx.ExecContext(ctx, "UPDATE SPACE_SOURCE_GRANT SET VERSION_=VERSION_+1 WHERE ACCOUNT_=(SELECT ID_ FROM SPACE_ACCOUNT WHERE ORG_=? AND USERNAME_=?) AND SOURCE_<>?", org, a.Username, a.DatabaseID); err != nil {
			return a, err
		}
	}
	if err = saveSourceGrant(ctx, tx, org, a, version); err != nil {
		return a, err
	}
	if err = tx.Commit(); err != nil {
		return a, err
	}

	return s.BusinessAccount(ctx, a.DatabaseID, a.Username)
}

func (s *Store) SpaceLogin(ctx context.Context, org, username, password string, seconds int64) (string, error) {
	var id, revision int64
	var hash string
	err := s.DB.QueryRowContext(ctx, "SELECT ID_,VERSION_,HASH_ FROM SPACE_ACCOUNT WHERE ORG_=? AND USERNAME_=? AND ACTIVE_=1", org, username).Scan(&id, &revision, &hash)
	if err != nil || !verify(password, hash) {
		return "", ErrDenied
	}
	if seconds != 0 && (seconds < 60 || seconds > 31536000) {
		return "", errors.New("无效的令牌期限")
	}
	var expires int64
	if seconds != 0 {
		expires = time.Now().Unix() + seconds
	}
	token := rand.Text()
	if _, err = s.DB.ExecContext(ctx, "DELETE FROM SPACE_TOKEN WHERE EXPIRES_>0 AND EXPIRES_<=unixepoch()"); err != nil {
		return "", err
	}
	_, err = s.DB.ExecContext(ctx, "INSERT INTO SPACE_TOKEN VALUES(?,?,?,?)", tokenHash(token), id, revision, expires)
	return token, err
}
func (s *Store) SpacePrincipal(ctx context.Context, org, token string) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, "SELECT A.ID_ FROM SPACE_ACCOUNT A JOIN SPACE_TOKEN T ON T.ACCOUNT_=A.ID_ AND T.VERSION_=A.VERSION_ WHERE T.HASH_=? AND A.ORG_=? AND A.ACTIVE_=1 AND (T.EXPIRES_=0 OR T.EXPIRES_>unixepoch())", tokenHash(token), org).Scan(&id)
	return id, err
}
