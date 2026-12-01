package management

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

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

// Test fixture for the retired SQLite format. Never run against a live store.
const legacySourceDDL = `
CREATE TABLE IF NOT EXISTS SOURCE_CONFIG(ID_ TEXT PRIMARY KEY,DATA_ TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS CONNECTION_CONFIG(PURPOSE_ TEXT PRIMARY KEY CHECK(PURPOSE_ IN('READ','WRITE')),CONFIG_JSON_ TEXT NOT NULL DEFAULT '{}',PASSWORD_CIPHERTEXT_ BLOB);
CREATE TABLE IF NOT EXISTS PLATFORM_GRANT(USER_ID_ INTEGER NOT NULL,DATABASE_ID_ TEXT NOT NULL,PERMISSIONS_ TEXT NOT NULL,BUSINESS_USER_ID_ INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(USER_ID_,DATABASE_ID_));
CREATE TABLE IF NOT EXISTS BUSINESS_ACCOUNT(ID_ INTEGER PRIMARY KEY,DATABASE_ID_ TEXT NOT NULL,USERNAME_ TEXT NOT NULL,NAME_ TEXT NOT NULL,BUSINESS_USER_ID_ INTEGER NOT NULL CHECK(BUSINESS_USER_ID_>0),PASSWORD_HASH_ TEXT NOT NULL,PERMISSIONS_ TEXT NOT NULL,ACTIVE_ INTEGER NOT NULL DEFAULT 1,AUTH_VERSION_ INTEGER NOT NULL DEFAULT 1,UNIQUE(DATABASE_ID_,USERNAME_));
CREATE TABLE IF NOT EXISTS QUERY_POLICY(TABLE_NAME_ TEXT PRIMARY KEY,SQL_ TEXT NOT NULL,DATA_ TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS QUERY_FRAGMENT(NAME_ TEXT PRIMARY KEY,SQL_ TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS QUERY_TOOL(NAME_ TEXT PRIMARY KEY,DESCRIPTION_ TEXT NOT NULL,SQL_ TEXT NOT NULL,PARAMETER_JSON_ TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS ACTION_DEFINITION(NAME_ TEXT PRIMARY KEY,TITLE_ TEXT NOT NULL,DESCRIPTION_ TEXT NOT NULL,CONFIRM_ INTEGER NOT NULL,PARAMETER_JSON_ TEXT NOT NULL,SCRIPT_ TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS KNOWLEDGE(KEY_ TEXT PRIMARY KEY,DATA_ TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS CONFIG_RECORD(BUCKET_ TEXT NOT NULL,KEY_ TEXT NOT NULL,DATA_ TEXT NOT NULL,PRIMARY KEY(BUCKET_,KEY_));
CREATE TABLE IF NOT EXISTS CONFIG_VERSION(BUCKET_ TEXT NOT NULL,KEY_ TEXT NOT NULL,REVISION_ INTEGER NOT NULL,DATA_ TEXT NOT NULL,CREATED_AT_ TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,PRIMARY KEY(BUCKET_,KEY_,REVISION_));
CREATE TABLE IF NOT EXISTS SCHEMA_VERSION(VERSION_ INTEGER PRIMARY KEY,APPLIED_AT_ TEXT NOT NULL);
INSERT OR IGNORE INTO SCHEMA_VERSION VALUES(1,CURRENT_TIMESTAMP);

`
