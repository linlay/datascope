package management

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var ErrCommitPending = errors.New("配置提交待恢复")

type registryChange struct{ ID, Name, Route string }
type configurationChange struct {
	RemovedMember  *memberRemoval
	Registration   *Registration
	Sources        map[string]*sourceState
	Registry       []registryChange
	Authentication *AuthConfig
}

func (s *Store) pendingPath() string { return s.Path + ".configuration-pending" }

// A durable intent coordinates YAML generations with the small global SQLite
// catalog/auth transaction. Readers in either process finish recovery first.
// This is an ephemeral commit journal, never an alternate configuration store.
func (s *Store) recoverPending(ctx context.Context) error {
	if _, err := os.Stat(s.pendingPath()); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return fileLock(ctx, s.Path+".config.lock", func() error { return s.recoverPendingLocked(ctx) })
}
func (s *Store) recoverPendingLocked(ctx context.Context) error {
	data, err := os.ReadFile(s.pendingPath())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var change configurationChange
	if err = json.Unmarshal(data, &change); err != nil {
		return errors.New("配置提交日志损坏，请恢复一致性备份")
	}
	return s.applyChange(ctx, change)
}
func (s *Store) commitChange(ctx context.Context, change configurationChange) error {
	invalidateRequestSnapshot(ctx)
	// Validate every generation before the durable decision; validation failures
	// leave all existing configuration untouched.
	for id, state := range change.Sources {
		if !sourceID.MatchString(id) {
			return errors.New("非法数据源 ID")
		}
		parent := filepath.Join(filepath.Dir(s.Path), "databases", id)
		if err := os.MkdirAll(parent, 0700); err != nil {
			return err
		}
		stage, err := stageState(filepath.Join(parent, "management"), state)
		if err != nil {
			return err
		}
		if err = os.RemoveAll(stage); err != nil {
			return err
		}
	}
	data, err := json.Marshal(change)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.Path), ".configuration-intent-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), s.pendingPath()); err != nil {
		return err
	}
	if err = syncDir(filepath.Dir(s.Path)); err != nil {
		return errors.Join(ErrCommitPending, err)
	}
	if err = s.applyChange(ctx, change); err != nil {
		return fmt.Errorf("%w，下次读写将继续完成: %w", ErrCommitPending, err)
	}
	return nil
}
func (s *Store) applyChange(ctx context.Context, change configurationChange) error {
	for id, state := range change.Sources {
		if !sourceID.MatchString(id) {
			return errors.New("配置提交日志包含非法数据源")
		}
		parent := filepath.Join(filepath.Dir(s.Path), "databases", id)
		if err := os.MkdirAll(parent, 0700); err != nil {
			return err
		}
		if err := fileLock(ctx, filepath.Join(parent, ".management.lock"), func() error {
			path := filepath.Join(parent, "management")
			if err := recoverPublication(path); err != nil {
				return err
			}
			return publishState(path, state)
		}); err != nil {
			return err
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Release routes before a swap without deleting source-owned objects such as BI pages.
	for _, r := range change.Registry {
		if _, err = tx.ExecContext(ctx, "UPDATE SOURCE_REGISTRY SET MCP_PATH_='pending/' || DATABASE_ID_ WHERE DATABASE_ID_=?", r.ID); err != nil {
			return err
		}
	}
	for _, r := range change.Registry {
		if _, err = tx.ExecContext(ctx, "INSERT INTO SOURCE_REGISTRY(DATABASE_ID_,NAME_,MCP_PATH_,STATE_) VALUES(?,?,?,'ACTIVE') ON CONFLICT(DATABASE_ID_) DO UPDATE SET NAME_=excluded.NAME_,MCP_PATH_=excluded.MCP_PATH_,STATE_=excluded.STATE_", r.ID, r.Name, r.Route); err != nil {
			return err
		}
	}
	if member := change.RemovedMember; member != nil {
		if _, err = tx.ExecContext(ctx, "DELETE FROM DIRECTORY_TOKEN WHERE ORG_=? AND USER_=?", member.Organization, member.User); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM ORG_MEMBER WHERE ORG_=? AND USER_=?", member.Organization, member.User); err != nil {
			return err
		}
	}
	if change.Registration != nil {
		for _, r := range change.Registry {
			reg := change.Registration
			if r.ID != reg.Source {
				continue
			}
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO ORG_REGISTRATION VALUES(?,?,?,NULLIF(?,''),?)", r.ID, reg.Organization, reg.Creator, reg.Request, reg.Bytes); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO ORG_SOURCE VALUES(?,?,?)", r.ID, change.Registration.Organization, change.Registration.Creator); err != nil {
				return err
			}
			for i, b := range reg.Workbooks {
				id := fmt.Sprintf("source-%s-%d", r.ID, i+1)
				if err := InsertSourceWorkbook(ctx, tx, r.ID, reg.Organization, id, reg.WorkbookPath, b); err != nil {
					return err
				}
			}
			if len(reg.Workbook) > 0 {
				book := "source-" + r.ID
				if reg.DelimitedWorkbook {
					book = "source-delimited-" + r.ID
				}
				sheets, err := json.Marshal(reg.WorkbookSheets)
				if err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO PERSONAL_WORKBOOK(ID_,ORG_,TITLE_,UPDATED_,CONTENT_) VALUES(?,?,?,CURRENT_TIMESTAMP,?)", book, reg.Organization, r.Name, reg.Workbook); err != nil {
					return err
				}
				if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO SOURCE_WORKBOOK(SOURCE_,BOOK_,PATH_,SHEETS_,DELIMITED_) VALUES(?,?,?,?,?)", r.ID, book, reg.WorkbookPath, string(sheets), reg.DelimitedWorkbook); err != nil {
					return err
				}
			}
		}
	}
	if change.Authentication != nil {
		if err = writeAuthTx(ctx, tx, *change.Authentication); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if err = os.Remove(s.pendingPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncDir(filepath.Dir(s.Path))
}
func writeAuthTx(ctx context.Context, tx *sql.Tx, cfg AuthConfig) error {
	for _, table := range []string{"AUTH_BINDING", "AUTH_POLICY", "AUTH_PROVIDER"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	for _, p := range cfg.Providers {
		raw, _ := json.Marshal(p)
		if _, err := tx.ExecContext(ctx, "INSERT INTO AUTH_PROVIDER VALUES(?,?,?,?)", p.ID, p.Name, p.Type, string(raw)); err != nil {
			return err
		}
	}
	for _, p := range cfg.Policies {
		raw, _ := json.Marshal(p)
		if _, err := tx.ExecContext(ctx, "INSERT INTO AUTH_POLICY VALUES(?,?,?,?,?)", p.ID, p.Name, p.Mode, p.ProviderID, string(raw)); err != nil {
			return err
		}
	}
	for _, b := range cfg.Bindings {
		if b.TargetType == "DATABASE" {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO AUTH_BINDING VALUES(?,?,?)", b.TargetType, b.TargetID, b.PolicyID); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO AUTH_SETTING VALUES(1,?,?) ON CONFLICT(ID_) DO UPDATE SET REVISION_=excluded.REVISION_,DEFAULT_POLICY_ID_=excluded.DEFAULT_POLICY_ID_", cfg.Revision+1, cfg.DefaultPolicyID)
	return err
}

func InsertSourceWorkbook(ctx context.Context, tx *sql.Tx, source, org, id, path string, b ImportedWorkbook) error {
	mapping, err := json.Marshal(b.Schema)
	if err != nil {
		return err
	}
	sheets, err := json.Marshal(b.Sheets)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO PERSONAL_WORKBOOK(ID_,ORG_,TITLE_,UPDATED_,CONTENT_) VALUES(?,?,?,CURRENT_TIMESTAMP,?) ON CONFLICT(ID_) DO NOTHING", id, org, b.Title, b.Content); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO SOURCE_WORKBOOK(SOURCE_,BOOK_,PATH_,SHEETS_,PREFIX_,DELIMITED_,IMPORT_SCHEMA_) VALUES(?,?,?,?,?,?,?) ON CONFLICT(BOOK_) DO NOTHING", source, id, path, string(sheets), b.Prefix, b.Delimited, string(mapping))
	return err
}
