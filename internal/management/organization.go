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

type Organization struct {
	IsMember      *bool  `json:"is_member,omitempty"`
	Description   string `json:"description"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Owner         int64  `json:"owner_id"`
	Personal      bool   `json:"personal"`
	OwnerUsername string `json:"owner_username,omitempty"`
	OwnerName     string `json:"owner_name,omitempty"`
}
type ImportedWorkbook struct {
	Raw       bool
	Format    string
	Schema    []ImportTable
	Delimited bool
	Title     string
	Prefix    string
	Content   []byte
	Sheets    []string
}

func WithImportedWorkbooks(ctx context.Context, path string, books []ImportedWorkbook) context.Context {
	reg := ctx.Value(registrationKey{}).(Registration)
	reg.WorkbookPath, reg.Workbooks = path, books
	return context.WithValue(ctx, registrationKey{}, reg)
}

type Registration struct {
	Workbooks         []ImportedWorkbook `json:",omitempty"`
	Workbook          []byte             `json:",omitempty"`
	WorkbookSheets    []string           `json:",omitempty"`
	DelimitedWorkbook bool               `json:",omitempty"`
	WorkbookPath      string             `json:",omitempty"`
	PersonalStarter   bool
	Organization      string
	Source            string
	Request           string
	Bytes             int64
	Creator           int64
}
type registrationKey struct{}

func IsPersonalStarter(ctx context.Context) bool {
	reg, _ := ctx.Value(registrationKey{}).(Registration)
	return reg.PersonalStarter
}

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

const sourceWorkbookSchema = `CREATE TABLE IF NOT EXISTS SOURCE_WORKBOOK (SOURCE_ TEXT NOT NULL REFERENCES ORG_SOURCE(SOURCE_) ON DELETE CASCADE, BOOK_ TEXT PRIMARY KEY REFERENCES PERSONAL_WORKBOOK(ID_), PATH_ TEXT NOT NULL, SHEETS_ TEXT NOT NULL, SYNC_ERROR_ TEXT NOT NULL DEFAULT '', PREFIX_ TEXT NOT NULL DEFAULT '')`

func (s *Store) initOrganizations() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS ORGANIZATION(ID_ TEXT PRIMARY KEY,NAME_ TEXT NOT NULL,OWNER_ INTEGER NOT NULL REFERENCES PLATFORM_USER(ID_),PERSONAL_ INTEGER NOT NULL);
 CREATE UNIQUE INDEX IF NOT EXISTS PERSONAL_OWNER ON ORGANIZATION(OWNER_) WHERE PERSONAL_=1;
 CREATE TABLE IF NOT EXISTS ORG_MEMBER(ORG_ TEXT REFERENCES ORGANIZATION(ID_),USER_ INTEGER REFERENCES PLATFORM_USER(ID_),PRIMARY KEY(ORG_,USER_));
 CREATE TABLE IF NOT EXISTS ORG_SOURCE(SOURCE_ TEXT PRIMARY KEY,ORG_ TEXT NOT NULL REFERENCES ORGANIZATION(ID_),CREATOR_ INTEGER REFERENCES PLATFORM_USER(ID_));
 CREATE TABLE IF NOT EXISTS SPACE_API_KEY(ORG_ TEXT PRIMARY KEY REFERENCES ORGANIZATION(ID_) ON DELETE CASCADE,HASH_ TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS SPACE_ONEID(ORG_ TEXT PRIMARY KEY REFERENCES ORGANIZATION(ID_) ON DELETE CASCADE, PROVIDER_ TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS SPACE_ACCOUNT(ID_ INTEGER PRIMARY KEY,ORG_ TEXT NOT NULL REFERENCES ORGANIZATION(ID_),USERNAME_ TEXT NOT NULL,NAME_ TEXT NOT NULL,HASH_ TEXT NOT NULL,ACTIVE_ INTEGER NOT NULL,VERSION_ INTEGER NOT NULL DEFAULT 1,UNIQUE(ORG_,USERNAME_));
 CREATE TABLE IF NOT EXISTS SPACE_SERVICE_IDENTITY(ORG_ TEXT NOT NULL REFERENCES ORGANIZATION(ID_) ON DELETE CASCADE, MODE_ TEXT NOT NULL,ACCOUNT_ INTEGER NOT NULL UNIQUE REFERENCES SPACE_ACCOUNT(ID_) ON DELETE CASCADE,PRIMARY KEY(ORG_,MODE_));
 CREATE TABLE IF NOT EXISTS SPACE_SOURCE_GRANT(ACCOUNT_ INTEGER NOT NULL REFERENCES SPACE_ACCOUNT(ID_) ON DELETE CASCADE,SOURCE_ TEXT NOT NULL REFERENCES ORG_SOURCE(SOURCE_) ON DELETE CASCADE,SUBJECT_ INTEGER NOT NULL,PERMISSIONS_ TEXT NOT NULL,VERSION_ INTEGER NOT NULL DEFAULT 1,PRIMARY KEY(ACCOUNT_,SOURCE_));
 CREATE TABLE IF NOT EXISTS DIRECTORY_TOKEN(ID_ TEXT PRIMARY KEY,HASH_ TEXT NOT NULL UNIQUE,ORG_ TEXT NOT NULL REFERENCES ORGANIZATION(ID_) ON DELETE CASCADE,USER_ INTEGER NOT NULL REFERENCES PLATFORM_USER(ID_) ON DELETE CASCADE,VERSION_ INTEGER NOT NULL,NAME_ TEXT NOT NULL,CREATED_ INTEGER NOT NULL,EXPIRES_ INTEGER NOT NULL);
 CREATE UNIQUE INDEX IF NOT EXISTS DIRECTORY_DEFAULT_TOKEN ON DIRECTORY_TOKEN(ORG_,USER_,VERSION_) WHERE EXPIRES_=0;
 CREATE TABLE IF NOT EXISTS ORG_REGISTRATION(SOURCE_ TEXT PRIMARY KEY,ORG_ TEXT NOT NULL,CREATOR_ INTEGER NOT NULL,REQUEST_ TEXT,BYTES_ INTEGER NOT NULL,UNIQUE(ORG_,CREATOR_,REQUEST_));
 CREATE TABLE IF NOT EXISTS PERSONAL_WORKBOOK (
  ID_ TEXT PRIMARY KEY, ORG_ TEXT NOT NULL REFERENCES ORGANIZATION(ID_), TITLE_ TEXT NOT NULL,
  REVISION_ INTEGER NOT NULL DEFAULT 1, GENERATION_ INTEGER NOT NULL DEFAULT 1,
  UPDATED_ TEXT NOT NULL, CONTENT_ BLOB NOT NULL);
 ` + sourceWorkbookSchema + `;
 CREATE INDEX IF NOT EXISTS SOURCE_WORKBOOK_SOURCE ON SOURCE_WORKBOOK(SOURCE_);
 CREATE INDEX IF NOT EXISTS WORKBOOK_ORG_UPDATED ON PERSONAL_WORKBOOK(ORG_, UPDATED_);
 CREATE TABLE IF NOT EXISTS WORKBOOK_EDITOR_LEASE(BOOK_ TEXT PRIMARY KEY REFERENCES PERSONAL_WORKBOOK(ID_) ON DELETE CASCADE, GENERATION_ INTEGER NOT NULL, EXPIRES_ INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS WORKBOOK_SAVE_EVENT (
  BOOK_ TEXT NOT NULL REFERENCES PERSONAL_WORKBOOK(ID_) ON DELETE CASCADE, EVENT_ TEXT NOT NULL,
  PRIMARY KEY(BOOK_, EVENT_));
 CREATE INDEX IF NOT EXISTS ORG_SOURCE_GROUP ON ORG_SOURCE(ORG_);`)
	if err != nil {
		return err
	}
	var hasDescription bool
	if err = s.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('ORGANIZATION') WHERE name='DESCRIPTION_')").Scan(&hasDescription); err != nil {
		return err
	}
	if !hasDescription {
		if _, err = s.DB.Exec("ALTER TABLE ORGANIZATION ADD COLUMN DESCRIPTION_ TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if err := s.migrateSourceWorkbookCollection(); err != nil {
		return err
	}
	if _, err = s.DB.Exec(`CREATE TABLE IF NOT EXISTS workbook_sync_time(book TEXT PRIMARY KEY REFERENCES SOURCE_WORKBOOK(BOOK_) ON DELETE CASCADE, synced_at TEXT NOT NULL);
 CREATE TRIGGER IF NOT EXISTS workbook_initial_sync AFTER INSERT ON SOURCE_WORKBOOK WHEN NEW.SYNC_ERROR_='' BEGIN INSERT OR REPLACE INTO workbook_sync_time VALUES(NEW.BOOK_,strftime('%Y-%m-%dT%H:%M:%fZ','now')); END;
 CREATE TRIGGER IF NOT EXISTS workbook_successful_sync AFTER UPDATE OF SHEETS_ ON SOURCE_WORKBOOK WHEN NEW.SYNC_ERROR_='' BEGIN INSERT OR REPLACE INTO workbook_sync_time VALUES(NEW.BOOK_,strftime('%Y-%m-%dT%H:%M:%fZ','now')); END;`); err != nil {
		return err
	}
	var hasSchema bool
	if err := s.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('SOURCE_WORKBOOK') WHERE name='IMPORT_SCHEMA_')").Scan(&hasSchema); err != nil {
		return err
	}
	if !hasSchema {
		if _, err := s.DB.Exec("ALTER TABLE SOURCE_WORKBOOK ADD COLUMN IMPORT_SCHEMA_ TEXT NOT NULL DEFAULT '[]'"); err != nil {
			return err
		}
	}
	var hasDelimited bool
	if err := s.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('SOURCE_WORKBOOK') WHERE name='DELIMITED_')").Scan(&hasDelimited); err != nil {
		return err
	}
	if !hasDelimited {
		tx, err := s.DB.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.Exec(`ALTER TABLE SOURCE_WORKBOOK ADD COLUMN DELIMITED_ INTEGER NOT NULL DEFAULT 0;
UPDATE SOURCE_WORKBOOK SET DELIMITED_=1 WHERE BOOK_ LIKE 'source-delimited-%'`); err != nil {
			return err
		}
		return tx.Commit()
	}
	return err
}

func (s *Store) migrateSourceWorkbookCollection() error {
	var legacy bool
	if err := s.DB.QueryRow("SELECT pk=1 FROM pragma_table_info('SOURCE_WORKBOOK') WHERE name='SOURCE_'").Scan(&legacy); err != nil || !legacy {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`ALTER TABLE SOURCE_WORKBOOK RENAME TO SOURCE_WORKBOOK_OLD;
 ` + sourceWorkbookSchema + `;
 INSERT INTO SOURCE_WORKBOOK(SOURCE_,BOOK_,PATH_,SHEETS_,SYNC_ERROR_) SELECT SOURCE_,BOOK_,PATH_,SHEETS_,SYNC_ERROR_ FROM SOURCE_WORKBOOK_OLD;
 DROP TABLE SOURCE_WORKBOOK_OLD;
 CREATE INDEX SOURCE_WORKBOOK_SOURCE ON SOURCE_WORKBOOK(SOURCE_);`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// The store migration lock serializes startup. A restart can safely replay an
// interrupted upgrade because each grant update only adds missing permissions.
func (s *Store) upgradeCreatorGrants(ctx context.Context) error {
	var done bool
	if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM SCHEMA_VERSION WHERE VERSION_=4)").Scan(&done); err != nil || done {
		return err
	}
	if err := s.recoverPending(ctx); err != nil {
		return err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT S.SOURCE_, S.CREATOR_ FROM ORG_SOURCE S
 JOIN SOURCE_REGISTRY D ON D.DATABASE_ID_=S.SOURCE_ AND D.STATE_='ACTIVE'
 JOIN ORGANIZATION O ON O.ID_=S.ORG_
 WHERE O.OWNER_=S.CREATOR_ OR EXISTS(
 SELECT 1 FROM ORG_MEMBER M WHERE M.ORG_=S.ORG_ AND M.USER_=S.CREATOR_)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var creator int64
		if err := rows.Scan(&id, &creator); err != nil {
			return err
		}
		err := s.sourceChange(ctx, id, "database.creator_permissions", map[string]any{"creator": creator}, func(st *sourceState) error {
			for i := range st.Grants {
				g := &st.Grants[i]
				if g.UserID == creator && len(g.Permissions) > 0 {
					g.Permissions = slices.Clone(Permissions)
					break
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
	_, err = s.DB.ExecContext(ctx, "INSERT INTO SCHEMA_VERSION VALUES(4,CURRENT_TIMESTAMP)")
	return err
}

func personalID(user int64) string { return fmt.Sprintf("personal-%d", user) }
func (s *Store) EnsurePersonal(ctx context.Context, user int64) (string, error) {
	id := personalID(user)
	_, err := s.DB.ExecContext(ctx, "INSERT OR IGNORE INTO ORGANIZATION(ID_,NAME_,OWNER_,PERSONAL_) VALUES(?,?,?,1)", id, "个人空间", user)
	return id, err
}
func (s *Store) Organization(ctx context.Context, id string) (o Organization, err error) {
	err = s.DB.QueryRowContext(ctx, "SELECT ID_,NAME_,OWNER_,PERSONAL_,DESCRIPTION_ FROM ORGANIZATION WHERE ID_=?", id).Scan(&o.ID, &o.Name, &o.Owner, &o.Personal, &o.Description)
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
				_, e := tx.ExecContext(ctx, `INSERT OR IGNORE INTO ORGANIZATION(ID_,NAME_,OWNER_,PERSONAL_) SELECT ?, '原有工作区',ID_,0 FROM PLATFORM_USER WHERE SYSTEM_ADMIN_=1 AND ACTIVE_=1 AND (?='' OR USERNAME_=?) ORDER BY ID_ LIMIT 1`, LegacyOrganization, owner, owner)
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
	rows, err := s.DB.QueryContext(ctx, `SELECT O.ID_,O.NAME_,O.OWNER_,O.PERSONAL_,U.USERNAME_,U.NAME_,O.DESCRIPTION_,
 (O.OWNER_=? OR EXISTS(SELECT 1 FROM ORG_MEMBER M WHERE M.ORG_=O.ID_ AND M.USER_=?)) AS IS_MEMBER_
 FROM ORGANIZATION O JOIN PLATFORM_USER U ON U.ID_=O.OWNER_
 WHERE IS_MEMBER_ OR ?
 ORDER BY O.ID_!='legacy',O.PERSONAL_ DESC,O.NAME_,O.ID_`, user.ID, user.ID, user.SystemAdmin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Organization{}
	for rows.Next() {
		var o Organization
		if err = rows.Scan(&o.ID, &o.Name, &o.Owner, &o.Personal, &o.OwnerUsername, &o.OwnerName, &o.Description, &o.IsMember); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
func (s *Store) CreateTeam(ctx context.Context, name string, user int64) (Organization, error) {
	return s.CreateTeamWithDescription(ctx, name, "", user)
}

func (s *Store) CreateTeamWithDescription(ctx context.Context, name, description string, user int64) (Organization, error) {
	o := Organization{ID: audit.ID(), Name: strings.TrimSpace(name), Description: strings.TrimSpace(description), Owner: user}
	err := s.Change(ctx, "organization.create", "", map[string]string{"organization": o.ID}, func(tx *sql.Tx) error {
		if err := validateSpaceName(ctx, tx, o, ""); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO ORGANIZATION(ID_,NAME_,DESCRIPTION_,OWNER_,PERSONAL_) VALUES(?,?,?,?,0)", o.ID, o.Name, o.Description, user)
		return err
	})
	return o, err
}

// The management DB uses immediate transactions. The check and write serialize
// concurrent creates and renames while allowing older duplicate names to be resolved.
func validateSpaceName(ctx context.Context, tx *sql.Tx, o Organization, previous string) error {
	if o.Name == "" || len([]rune(o.Name)) > 80 {
		return errors.New("空间名称需要 1 至 80 个字符")
	}
	if o.Name == previous || o.Personal && o.Name == "个人空间" {
		return nil
	}
	duplicate := errors.New("空间名称已被使用，请换一个名称")
	if o.Name == "个人空间" || o.Name == "原有工作区" && o.ID != LegacyOrganization {
		return duplicate
	}
	rows, err := tx.QueryContext(ctx, "SELECT NAME_ FROM ORGANIZATION WHERE ID_<>?", o.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var existing string
		if err := rows.Scan(&existing); err != nil {
			return err
		}
		if strings.EqualFold(strings.TrimSpace(existing), o.Name) {
			return duplicate
		}
	}
	return rows.Err()
}

func ownedOrganization(ctx context.Context, tx *sql.Tx, id string, user int64) (Organization, error) {
	o := Organization{ID: id, Owner: user}
	err := tx.QueryRowContext(ctx, "SELECT NAME_,DESCRIPTION_,PERSONAL_ FROM ORGANIZATION WHERE ID_=? AND OWNER_=?", id, user).Scan(&o.Name, &o.Description, &o.Personal)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrDenied
	}
	return o, err
}

func (s *Store) UpdateOrganization(ctx context.Context, id string, user int64, name string, description *string) (Organization, error) {
	var o Organization
	err := s.Change(ctx, "organization.update", "", map[string]string{"organization": id}, func(tx *sql.Tx) error {
		var err error
		o, err = ownedOrganization(ctx, tx, id, user)
		if err != nil {
			return err
		}
		previous := o.Name
		o.Name = strings.TrimSpace(name)
		if err = validateSpaceName(ctx, tx, o, previous); err != nil {
			return err
		}
		if description != nil {
			o.Description = strings.TrimSpace(*description)
		}
		_, err = tx.ExecContext(ctx, "UPDATE ORGANIZATION SET NAME_=?,DESCRIPTION_=? WHERE ID_=?", o.Name, o.Description, id)
		return err
	})
	return o, err
}

func (s *Store) DeleteOrganization(ctx context.Context, id string, user int64) error {
	// Registration validates membership under this lock before journaling a new source.
	return fileLock(ctx, s.Path+".config.lock", func() error {
		if err := s.recoverPendingLocked(ctx); err != nil {
			return err
		}
		return s.Change(ctx, "organization.delete", "", map[string]string{"organization": id}, func(tx *sql.Tx) error {
			o, err := ownedOrganization(ctx, tx, id, user)
			if err != nil {
				return err
			}
			if o.Personal {
				return errors.New("个人空间不能删除")
			}
			var occupied bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ORG_SOURCE S JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ WHERE S.ORG_=? AND R.STATE_='ACTIVE') OR EXISTS(SELECT 1 FROM PERSONAL_WORKBOOK WHERE ORG_=?)`, id, id).Scan(&occupied); err != nil {
				return err
			}
			if occupied {
				return errors.New("空间中仍有数据源或工作簿，只能删除空团队空间")
			}
			for _, query := range []string{"DELETE FROM ORG_MEMBER WHERE ORG_=?", "DELETE FROM SPACE_ACCOUNT WHERE ORG_=?", "DELETE FROM ORG_REGISTRATION WHERE ORG_=?", "DELETE FROM ORG_SOURCE WHERE ORG_=?", "DELETE FROM ORGANIZATION WHERE ID_=?"} {
				if _, err = tx.ExecContext(ctx, query, id); err != nil {
					return err
				}
			}
			return nil
		})
	})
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
	var owns bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ORG_SOURCE S JOIN ORGANIZATION O ON O.ID_=S.ORG_ WHERE S.SOURCE_=? AND O.OWNER_=?)`, db, user).Scan(&owns)
	return err == nil && owns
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
				changed := false
				for i := range st.Sharing.Requests {
					r := &st.Sharing.Requests[i]
					if r.UserID == user && (r.State == "pending" || r.State == "approved") {
						r.State = "removed"
						changed = true
					}
				}
				if changed || len(st.Grants) != before {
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
