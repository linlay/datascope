package management

import (
	"database/sql"
	"testing"
)

func TestBIBoardMigrationKeepsPublishedHistory(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA foreign_keys=ON;
 CREATE TABLE SOURCE_REGISTRY(DATABASE_ID_ TEXT PRIMARY KEY);
 INSERT INTO SOURCE_REGISTRY VALUES ('db');
 CREATE TABLE bi_page(source TEXT PRIMARY KEY,revision INTEGER,version INTEGER,draft TEXT,published TEXT,previous TEXT);
 INSERT INTO bi_page VALUES('db',8,4,'draft','published','previous');`)
	if err != nil {
		t.Fatal(err)
	}
	store := Store{DB: db}
	for i := 0; i < 2; i++ {
		if err = store.initBIBoards(); err != nil {
			t.Fatal(err)
		}
	}
	var draft string
	if err = db.QueryRow("SELECT draft FROM bi_page WHERE source='db' AND board='default' AND revision=8 AND version=4").Scan(&draft); err != nil || draft != "draft" {
		t.Fatal(draft, err)
	}
	for version, want := range map[int]string{3: "previous", 4: "published"} {
		var value string
		if err = db.QueryRow("SELECT page FROM bi_history WHERE source='db' AND board='default' AND version=?", version).Scan(&value); err != nil || value != want {
			t.Fatal(version, value, err)
		}
	}
}
