package management

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"datascope-server/internal/audit"
)

const LegacyOrganization = "legacy"
const PersonalStarterRequest = "datascope-personal-starter-v1"

// Scoped to the generated SQLite database; DDL still requires administrator opt-in.
var personalStarterPermissions = []string{
	"config.read", "config.write", "connection.maintain", "query", "raw_query",
	"policy.write", "mcp.write", "action.write", "source.write", "knowledge.read",
	"knowledge.write", "view.write", "audit.read", "ddl.write",
}

type Organization struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Owner         int64  `json:"owner_id"`
	Personal      bool   `json:"personal"`
	OwnerUsername string `json:"owner_username,omitempty"`
}
type Registration struct {
	Workbook          []byte   `json:",omitempty"`
	WorkbookSheets    []string `json:",omitempty"`
	DelimitedWorkbook bool     `json:",omitempty"`
	WorkbookPath      string   `json:",omitempty"`
	PersonalStarter   bool
	Organization      string
	Source            string
	Request           string
	Bytes             int64
	Creator           int64
}
type registrationKey struct{}

func WantsUploadWorkbook(ctx context.Context) bool {
	reg, ok := ctx.Value(registrationKey{}).(Registration)
	return ok && !reg.PersonalStarter
}

func WithWorkbook(ctx context.Context, path string, content []byte, sheets []string, delimited bool) context.Context {
	reg, ok := ctx.Value(registrationKey{}).(Registration)
	if !ok {
		return ctx
	}
	reg.DelimitedWorkbook = delimited
	reg.Workbook, reg.WorkbookSheets, reg.WorkbookPath = content, sheets, path
	return context.WithValue(ctx, registrationKey{}, reg)
}

// WithPersonalStarter registers a server-created SQLite file for its owner.
func WithPersonalStarter(ctx context.Context, user int64, request string) context.Context {
	return context.WithValue(ctx, registrationKey{}, Registration{Organization: personalID(user), Creator: user, Request: request, PersonalStarter: true})
}

func WithRegistration(ctx context.Context, id string, user int64, request string) context.Context {
	return context.WithValue(ctx, registrationKey{}, Registration{Organization: id, Creator: user, Request: request})
}
func (s *Store) initOrganizations() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS ORGANIZATION(ID_ TEXT PRIMARY KEY,NAME_ TEXT NOT NULL,OWNER_ INTEGER NOT NULL REFERENCES PLATFORM_USER(ID_),PERSONAL_ INTEGER NOT NULL);
 CREATE UNIQUE INDEX IF NOT EXISTS PERSONAL_OWNER ON ORGANIZATION(OWNER_) WHERE PERSONAL_=1;
 CREATE TABLE IF NOT EXISTS ORG_MEMBER(ORG_ TEXT REFERENCES ORGANIZATION(ID_),USER_ INTEGER REFERENCES PLATFORM_USER(ID_),PRIMARY KEY(ORG_,USER_));
 CREATE TABLE IF NOT EXISTS ORG_SOURCE(SOURCE_ TEXT PRIMARY KEY,ORG_ TEXT NOT NULL REFERENCES ORGANIZATION(ID_),CREATOR_ INTEGER REFERENCES PLATFORM_USER(ID_));
 CREATE TABLE IF NOT EXISTS ORG_REGISTRATION(SOURCE_ TEXT PRIMARY KEY,ORG_ TEXT NOT NULL,CREATOR_ INTEGER NOT NULL,REQUEST_ TEXT,BYTES_ INTEGER NOT NULL,UNIQUE(ORG_,CREATOR_,REQUEST_));
 CREATE TABLE IF NOT EXISTS PERSONAL_WORKBOOK (
  ID_ TEXT PRIMARY KEY, ORG_ TEXT NOT NULL REFERENCES ORGANIZATION(ID_), TITLE_ TEXT NOT NULL,
  REVISION_ INTEGER NOT NULL DEFAULT 1, GENERATION_ INTEGER NOT NULL DEFAULT 1,
  UPDATED_ TEXT NOT NULL, CONTENT_ BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS SOURCE_WORKBOOK (SOURCE_ TEXT PRIMARY KEY REFERENCES ORG_SOURCE(SOURCE_) ON DELETE CASCADE, BOOK_ TEXT NOT NULL UNIQUE REFERENCES PERSONAL_WORKBOOK(ID_), PATH_ TEXT NOT NULL, SHEETS_ TEXT NOT NULL, SYNC_ERROR_ TEXT NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS WORKBOOK_ORG_UPDATED ON PERSONAL_WORKBOOK(ORG_, UPDATED_);
 CREATE TABLE IF NOT EXISTS WORKBOOK_SAVE_EVENT (
  BOOK_ TEXT NOT NULL REFERENCES PERSONAL_WORKBOOK(ID_) ON DELETE CASCADE, EVENT_ TEXT NOT NULL,
  PRIMARY KEY(BOOK_, EVENT_));
 CREATE INDEX IF NOT EXISTS ORG_SOURCE_GROUP ON ORG_SOURCE(ORG_);`)
	return err
}

// The store migration lock serializes startup. A restart can safely replay an
// interrupted upgrade because each grant update only adds missing permissions.
func (s *Store) upgradePersonalStarterGrants(ctx context.Context) error {
	var done bool
	if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM SCHEMA_VERSION WHERE VERSION_=3)").Scan(&done); err != nil || done {
		return err
	}
	if err := s.recoverPending(ctx); err != nil {
		return err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT R.SOURCE_, O.OWNER_ FROM ORG_REGISTRATION R
 JOIN ORG_SOURCE S ON S.SOURCE_=R.SOURCE_ AND S.ORG_=R.ORG_
 JOIN ORGANIZATION O ON O.ID_=S.ORG_ AND O.PERSONAL_=1 AND O.OWNER_=R.CREATOR_
 JOIN SOURCE_REGISTRY D ON D.DATABASE_ID_=R.SOURCE_ AND D.STATE_='ACTIVE'
 WHERE R.REQUEST_=?`, PersonalStarterRequest)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var owner int64
		if err := rows.Scan(&id, &owner); err != nil {
			return err
		}
		err := s.sourceChange(ctx, id, "database.personal_starter_permissions", map[string]any{"owner": owner}, func(st *sourceState) error {
			// Older versions also accepted client-supplied registration keys.
			if st.Database["driver"] != "sqlite" {
				return nil
			}
			for i := range st.Grants {
				g := &st.Grants[i]
				if g.UserID != owner || !slices.Contains(g.Permissions, "raw_query") {
					continue
				}
				for _, p := range personalStarterPermissions {
					if !slices.Contains(g.Permissions, p) {
						g.Permissions = append(g.Permissions, p)
					}
				}
			}
			return nil
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, "INSERT INTO SCHEMA_VERSION VALUES(3,CURRENT_TIMESTAMP)")
	return err
}

func personalID(user int64) string { return fmt.Sprintf("personal-%d", user) }
func (s *Store) EnsurePersonal(ctx context.Context, user int64) (string, error) {
	id := personalID(user)
	_, err := s.DB.ExecContext(ctx, "INSERT OR IGNORE INTO ORGANIZATION VALUES(?,?,?,1)", id, "个人空间", user)
	return id, err
}
func (s *Store) Organization(ctx context.Context, id string) (o Organization, err error) {
	err = s.DB.QueryRowContext(ctx, "SELECT ID_,NAME_,OWNER_,PERSONAL_ FROM ORGANIZATION WHERE ID_=?", id).Scan(&o.ID, &o.Name, &o.Owner, &o.Personal)
	return
}
func (s *Store) Member(ctx context.Context, id string, user int64) bool {
	var n int
	return s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ORGANIZATION WHERE ID_=? AND (OWNER_=? OR EXISTS(SELECT 1 FROM ORG_MEMBER WHERE ORG_=ID_ AND USER_=?))`, id, user, user).Scan(&n) == nil && n > 0
}
func (s *Store) SourceOrganization(ctx context.Context, id string) (string, error) {
	var org string
	err := s.DB.QueryRowContext(ctx, "SELECT ORG_ FROM ORG_SOURCE WHERE SOURCE_=?", id).Scan(&org)
	if errors.Is(err, sql.ErrNoRows) {
		return LegacyOrganization, nil
	}
	return org, err
}

// Existing installations keep the original YAML grants and business bindings.
func (s *Store) MigrateOrganizations(ctx context.Context) error {
	return fileLock(ctx, s.Path+".organization.lock", func() error {
		if err := s.recoverPending(ctx); err != nil {
			return err
		}
		rows, err := s.DB.QueryContext(ctx, "SELECT DATABASE_ID_ FROM SOURCE_REGISTRY WHERE STATE_='ACTIVE' AND NOT EXISTS (SELECT 1 FROM ORG_SOURCE WHERE SOURCE_=DATABASE_ID_)")
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if e := rows.Scan(&id); e != nil {
				rows.Close()
				return e
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, id := range ids {
			grants, err := s.Grants(ctx, id)
			if err != nil {
				return err
			}
			tx, err := s.DB.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			err = func() error {
				defer tx.Rollback()
				owner := os.Getenv("DATASCOPE_LEGACY_OWNER")
				_, e := tx.ExecContext(ctx, `INSERT OR IGNORE INTO ORGANIZATION SELECT ?, '原有工作区',ID_,0 FROM PLATFORM_USER WHERE SYSTEM_ADMIN_=1 AND ACTIVE_=1 AND (?='' OR USERNAME_=?) ORDER BY ID_ LIMIT 1`, LegacyOrganization, owner, owner)
				if e != nil {
					return e
				}
				if _, e = tx.ExecContext(ctx, "INSERT INTO ORG_SOURCE VALUES(?,?,NULL)", id, LegacyOrganization); e != nil {
					return fmt.Errorf("请指定有效的原有工作区管理员: %w", e)
				}
				for _, g := range grants {
					if _, e = tx.ExecContext(ctx, "INSERT OR IGNORE INTO ORG_MEMBER SELECT ?,ID_ FROM PLATFORM_USER WHERE ID_=?", LegacyOrganization, g.UserID); e != nil {
						return e
					}
				}
				return tx.Commit()
			}()
			if err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Store) Organizations(ctx context.Context, user User) ([]Organization, error) {
	if _, err := s.EnsurePersonal(ctx, user.ID); err != nil {
		return nil, err
	}
	if err := s.MigrateOrganizations(ctx); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT O.ID_,O.NAME_,O.OWNER_,O.PERSONAL_,U.USERNAME_
 FROM ORGANIZATION O JOIN PLATFORM_USER U ON U.ID_=O.OWNER_
 WHERE O.OWNER_=? OR EXISTS(SELECT 1 FROM ORG_MEMBER WHERE ORG_=O.ID_ AND USER_=?) OR ?
 ORDER BY O.ID_!='legacy',O.PERSONAL_ DESC,O.NAME_,O.ID_`, user.ID, user.ID, user.SystemAdmin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Organization{}
	for rows.Next() {
		var o Organization
		if err = rows.Scan(&o.ID, &o.Name, &o.Owner, &o.Personal, &o.OwnerUsername); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
func (s *Store) CreateTeam(ctx context.Context, name string, user int64) (Organization, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 {
		return Organization{}, errors.New("组织名称需要 1 至 80 个字符")
	}
	o := Organization{ID: audit.ID(), Name: name, Owner: user}
	_, err := s.DB.ExecContext(ctx, "INSERT INTO ORGANIZATION VALUES(?,?,?,0)", o.ID, o.Name, user)
	return o, err
}
func (s *Store) Members(ctx context.Context, id string) ([]User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT ID_,USERNAME_,NAME_,ACTIVE_ FROM PLATFORM_USER WHERE ID_ IN(SELECT OWNER_ FROM ORGANIZATION WHERE ID_=? UNION SELECT USER_ FROM ORG_MEMBER WHERE ORG_=?) ORDER BY USERNAME_`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err = rows.Scan(&u.ID, &u.Username, &u.Name, &u.Active); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
func (s *Store) ChangeMember(ctx context.Context, id string, actor User, username, action string) error {
	return fileLock(ctx, s.Path+".organization.lock", func() error {
		o, err := s.Organization(ctx, id)
		if err != nil {
			return err
		}
		if o.Personal || (!(actor.SystemAdmin || actor.ID == o.Owner) && !(action == "remove_member" && actor.Username == username)) {
			return ErrDenied
		}
		target, err := s.ByUsername(ctx, username)
		if err != nil {
			return err
		}
		if target.ID == o.Owner {
			return ErrDenied
		}
		if action == "remove_member" {
			if !s.Member(ctx, id, target.ID) {
				return ErrDenied
			}
			return s.removeMember(ctx, id, target.ID)
		}
		return s.Change(ctx, "organization."+action, "", map[string]any{"organization": id, "user": target.ID}, func(tx *sql.Tx) error {
			switch action {
			case "add_member":
				if !target.Active {
					return ErrDenied
				}
				_, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO ORG_MEMBER VALUES(?,?)", id, target.ID)

			case "transfer_organization":
				if !target.Active || !s.Member(ctx, id, target.ID) {
					return ErrDenied
				}
				if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO ORG_MEMBER VALUES(?,?)", id, o.Owner); err == nil {
					_, err = tx.ExecContext(ctx, "UPDATE ORGANIZATION SET OWNER_=? WHERE ID_=?", target.ID, id)
				}
			default:
				return ErrDenied
			}
			return err
		})
	})
}
func (s *Store) OwnsSource(ctx context.Context, user int64, db string) bool {
	org, e := s.SourceOrganization(ctx, db)
	if e != nil {
		return false
	}
	o, e := s.Organization(ctx, org)
	return e == nil && o.Owner == user
}

// CanRegister checks the actor independently of membership used for grant recipients.
func (s *Store) CanRegister(ctx context.Context, org string, actor int64) bool {
	var allowed bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM ORGANIZATION O JOIN PLATFORM_USER U ON U.ID_=? AND U.ACTIVE_=1
 WHERE O.ID_=? AND (U.SYSTEM_ADMIN_=1 OR O.OWNER_=U.ID_
 OR EXISTS(SELECT 1 FROM ORG_MEMBER M WHERE M.ORG_=O.ID_ AND M.USER_=U.ID_)))`, actor, org).Scan(&allowed)
	return err == nil && allowed
}

func (s *Store) CheckRegistration(ctx context.Context, r Registration) error {
	if !s.CanRegister(ctx, r.Organization, r.Creator) {
		return ErrDenied
	}
	for _, limit := range []struct {
		env, column string
		value       any
		fallback    int
	}{{"DATASCOPE_ORG_SOURCE_LIMIT", "ORG_", r.Organization, 100}, {"DATASCOPE_USER_SOURCE_LIMIT", "CREATOR_", r.Creator, 50}} {
		max, bytesLimit, e := RegistrationLimits(limit.env, limit.fallback)
		if e != nil {
			return e
		}
		var count int
		if e := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM ORG_SOURCE JOIN SOURCE_REGISTRY ON SOURCE_=DATABASE_ID_ WHERE STATE_='ACTIVE' AND "+limit.column+"=?", limit.value).Scan(&count); e != nil {
			return e
		}
		var stored int64
		if e := s.DB.QueryRowContext(ctx, "SELECT COALESCE(SUM(BYTES_),0) FROM ORG_REGISTRATION WHERE "+limit.column+"=?", limit.value).Scan(&stored); e != nil {
			return e
		}
		if r.Bytes > bytesLimit-stored {
			return errors.New("登记文件累计容量已达上限")
		}
		if count >= max {
			return errors.New("已达到数据源登记数量上限")
		}
	}
	return nil
}

var OrganizationPermissions = []string{"config.read", "config.write", "connection.maintain", "query", "knowledge.read", "knowledge.write", "view.write", "audit.read", "policy.write"}

type memberRemoval struct {
	Organization string
	User         int64
}

func (s *Store) removeMember(ctx context.Context, org string, user int64) error {
	invalidateRequestSnapshot(ctx)
	return fileLock(ctx, s.Path+".config.lock", func() error {
		if e := s.recoverPendingLocked(ctx); e != nil {
			return e
		}
		ids, e := s.sourceIDs()
		if e != nil {
			return e
		}
		change := configurationChange{RemovedMember: &memberRemoval{org, user}, Sources: map[string]*sourceState{}}
		for _, db := range ids {
			group, e := s.SourceOrganization(ctx, db)
			if e != nil {
				return e
			}
			if group != org {
				continue
			}
			x, e := s.Source(ctx, db)
			if e != nil {
				return e
			}
			if e = x.withStateUncached(ctx, false, func(st *sourceState) error {
				before := len(st.Grants)
				st.Grants = slices.DeleteFunc(st.Grants, func(g Grant) bool { return g.UserID == user })
				if len(st.Grants) != before {
					change.Sources[db] = st
				}
				return nil
			}); e != nil {
				return e
			}
		}
		if e = s.commitChange(ctx, change); e != nil {
			return e
		}
		s.auditChange(ctx, s.Audit, "", "organization.remove_member", change.RemovedMember)
		return nil
	})
}

func (s *Store) PriorRegistration(ctx context.Context, org string, user int64, request string) (string, error) {
	if request == "" {
		return "", nil
	}
	var id string
	e := s.DB.QueryRowContext(ctx, "SELECT SOURCE_ FROM ORG_REGISTRATION WHERE ORG_=? AND CREATOR_=? AND REQUEST_=?", org, user, request).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return "", nil
	}
	return id, e
}

// OrganizationSources uses the registry so managing access does not require opening
// business connections or returning connection configurations to the owner.
type OrganizationSource struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Creator string  `json:"creator,omitempty"`
	Bytes   int64   `json:"bytes"`
	Grants  []Grant `json:"grants"`
}

func (s *Store) OrganizationSources(ctx context.Context, id string) ([]OrganizationSource, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT R.DATABASE_ID_,R.NAME_,COALESCE(U.USERNAME_,''),COALESCE(B.BYTES_,0)
 FROM ORG_SOURCE S JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_
 LEFT JOIN PLATFORM_USER U ON U.ID_=S.CREATOR_ LEFT JOIN ORG_REGISTRATION B ON B.SOURCE_=S.SOURCE_
 WHERE S.ORG_=? AND R.STATE_='ACTIVE' ORDER BY R.NAME_,R.DATABASE_ID_`, id)
	if err != nil {
		return nil, err
	}
	result := []OrganizationSource{}
	for rows.Next() {
		var src OrganizationSource
		if err = rows.Scan(&src.ID, &src.Name, &src.Creator, &src.Bytes); err != nil {
			rows.Close()
			return nil, err
		}
		result = append(result, src)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i := range result {
		result[i].Grants, err = s.Grants(ctx, result[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (s *Store) RemoveOrganizationSource(ctx context.Context, actor User, id string) error {
	return fileLock(ctx, s.Path+".organization.lock", func() error {
		current, err := s.User(ctx, actor.ID)
		if err != nil {
			return err
		}
		if !current.Active || !(current.SystemAdmin || s.OwnsSource(ctx, current.ID, id)) {
			return ErrDenied
		}
		return s.RemoveSource(ctx, id)
	})
}

func RegistrationLimits(key string, fallback int) (int, int64, error) {
	count := fallback
	if raw := os.Getenv(key); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 {
			return 0, 0, fmt.Errorf("无效配置 %s", key)
		}
		count = n
	}
	capacity := int64(1 << 30)
	if key == "DATASCOPE_ORG_SOURCE_LIMIT" {
		capacity = 4 << 30
	}
	key = strings.Replace(key, "SOURCE_LIMIT", "STORAGE_BYTES", 1)
	if raw := os.Getenv(key); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || n < 1 {
			return 0, 0, fmt.Errorf("无效配置 %s", key)
		}
		capacity = n
	}
	return count, capacity, nil
}
