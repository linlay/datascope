package management

import (
	"database/sql"
	"testing"
)

func TestMigrateSingleSourceWorkbook(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE SOURCE_WORKBOOK (SOURCE_ TEXT PRIMARY KEY, BOOK_ TEXT UNIQUE, PATH_ TEXT, SHEETS_ TEXT, SYNC_ERROR_ TEXT);
 INSERT INTO SOURCE_WORKBOOK VALUES('existing','source-existing','existing.sqlite','["Report"]','previous error')`)
	if err != nil {
		t.Fatal(err)
	}
	store := Store{DB: db}
	for i := 0; i < 2; i++ {
		if err := store.initOrganizations(); err != nil {
			t.Fatal(err)
		}
	}
	var unchanged bool
	if err := db.QueryRow(`SELECT COUNT(*)=1 FROM SOURCE_WORKBOOK WHERE SOURCE_='existing' AND BOOK_='source-existing' AND PATH_='existing.sqlite' AND SHEETS_='["Report"]' AND SYNC_ERROR_='previous error' AND PREFIX_=''`).Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("legacy row after migration: %v, %v", unchanged, err)
	}
	if _, err := db.Exec(`INSERT INTO SOURCE_WORKBOOK(SOURCE_,BOOK_,PATH_,SHEETS_,PREFIX_) VALUES('existing','new','existing.sqlite','["new__Report"]','new__')`); err != nil {
		t.Fatal(err)
	}
}
