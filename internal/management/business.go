package management

import (
	"context"
	"database/sql"
	"datascope-server/internal/identity"
	"encoding/json"
	"errors"
	"slices"
)

// BusinessAccount is a space identity projected onto a single source grant.
type BusinessAccount struct {
	BusinessUsername string   `json:"business_username,omitempty"`
	ExternalSubject  string   `json:"-"`
	SharedService    bool     `json:"-"`
	CuteJMemberID    int64    `json:"-"`
	AuthSpace        string   `json:"-"`
	ID               int64    `json:"id"`
	DatabaseID       string   `json:"database_id"`
	Username         string   `json:"username"`
	Name             string   `json:"name"`
	BusinessUserID   int64    `json:"business_user_id"`
	Permissions      []string `json:"permissions"`

	Active      bool  `json:"active"`
	AuthVersion int64 `json:"revision"`
}

func (a BusinessAccount) Subject() identity.Subject {
	return identity.Resolve(a.BusinessUserID, a.BusinessUsername)
}

var BusinessPermissions = []string{"query", "knowledge.read", "raw_query", "action", "workbook.write"}

type SpaceAccount struct {
	Service  bool   `json:"service,omitempty"`
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Active   bool   `json:"active"`
	Revision int64  `json:"revision"`
}

func (s *Store) SpaceAccounts(ctx context.Context, org string) ([]SpaceAccount, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT ID_,USERNAME_,NAME_,ACTIVE_,VERSION_, EXISTS(SELECT 1 FROM SPACE_SERVICE_IDENTITY WHERE ACCOUNT_=SPACE_ACCOUNT.ID_) FROM SPACE_ACCOUNT WHERE ORG_=? AND ID_ IN (SELECT ACCOUNT_ FROM SPACE_SERVICE_IDENTITY) ORDER BY USERNAME_", org)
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

const grantSelect = `SELECT A.ID_, G.SOURCE_, A.USERNAME_, A.NAME_, G.SUBJECT_, G.PERMISSIONS_, A.ACTIVE_, G.VERSION_
 FROM SPACE_SOURCE_GRANT G JOIN SPACE_ACCOUNT A ON A.ID_=G.ACCOUNT_
 JOIN ORG_SOURCE O ON O.SOURCE_=G.SOURCE_ AND O.ORG_=A.ORG_
 JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=O.SOURCE_ AND R.STATE_='ACTIVE' `

func scanGrant(row interface{ Scan(...any) error }) (BusinessAccount, error) {
	var a BusinessAccount
	var permissions string
	err := row.Scan(&a.ID, &a.DatabaseID, &a.Username, &a.Name, &a.BusinessUserID, &permissions, &a.Active, &a.AuthVersion)
	if err == nil {
		if a.BusinessUserID == 0 {
			a.BusinessUsername = a.Username
		}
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
	return s.businessGrants(ctx, " WHERE A.ORG_=? AND G.SOURCE_=? AND A.ID_ IN (SELECT ACCOUNT_ FROM SPACE_SERVICE_IDENTITY) ORDER BY A.USERNAME_", org, database)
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
		var service bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM SPACE_SERVICE_IDENTITY S JOIN SPACE_ACCOUNT A ON S.ACCOUNT_=A.ID_ WHERE S.ORG_=? AND A.USERNAME_=?)", org, a.Username).Scan(&service); err != nil {
			return err
		}
		if !service {
			return ErrDenied
		}
		return saveSourceGrant(ctx, tx, org, a, version)
	})
}
