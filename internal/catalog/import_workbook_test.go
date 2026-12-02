package catalog_test

import (
	"bytes"
	"context"
	"database/sql"
	"strings"
	"testing"

	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"github.com/xuri/excelize/v2"
)

func TestDelimitedWorkbookReplacementPreservesTableAndText(t *testing.T) {
	for _, format := range []string{"csv", "tsv"} {
		t.Run(format, func(t *testing.T) {
			ctx := context.Background()
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			_, err = db.Exec(`CREATE TABLE SOURCE_WORKBOOK(BOOK_ TEXT PRIMARY KEY, SHEETS_ TEXT, PREFIX_ TEXT, DELIMITED_ INTEGER, SYNC_ERROR_ TEXT, IMPORT_SCHEMA_ TEXT DEFAULT '[]');
INSERT INTO SOURCE_WORKBOOK VALUES('book','["orders__Sheet1"]','orders__',0,'','[]');
ATTACH ':memory:' AS projection;
CREATE TABLE projection.orders__Sheet1(id TEXT, note TEXT);
INSERT INTO projection.orders__Sheet1 VALUES('old','old')`)
			if err != nil {
				t.Fatal(err)
			}
			input := "id,note\n001,=2+2\n,\n"
			if format == "tsv" {
				input = strings.ReplaceAll(input, ",", "\t")
			}
			content, err := catalog.NormalizeDelimitedWorkbook(ctx, []byte(input), format)
			if err != nil {
				t.Fatal(err)
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			content, err = catalog.SyncUploadedWorkbook(ctx, tx, "book", management.ImportedWorkbook{Content: content, Delimited: true})
			if err != nil {
				t.Fatal(err)
			}
			var problem string
			var delimited bool
			if err := tx.QueryRow(`SELECT SYNC_ERROR_,DELIMITED_ FROM SOURCE_WORKBOOK WHERE BOOK_='book'`).Scan(&problem, &delimited); err != nil || problem != "" || !delimited {
				t.Fatalf("sync error=%q delimited=%v err=%v", problem, delimited, err)
			}
			var count int
			if err := tx.QueryRow(`SELECT count(*) FROM projection.orders__Sheet1 WHERE (id='001' AND note='=2+2') OR (id='' AND note='')`).Scan(&count); err != nil || count != 2 {
				t.Fatalf("text or blank row lost: count=%d err=%v", count, err)
			}
			book, err := excelize.OpenReader(bytes.NewReader(content))
			if err != nil {
				t.Fatal(err)
			}
			defer book.Close()
			if sheets := book.GetSheetList(); len(sheets) != 1 || sheets[0] != "Sheet1" {
				t.Fatalf("worksheet mapping: %v", sheets)
			}
			if formula, err := book.GetCellFormula("Sheet1", "B2"); err != nil || formula != "" {
				t.Fatalf("literal became formula: %q %v", formula, err)
			}
			// Subsequent editor callbacks must keep the text import semantics.
			if _, err := tx.Exec(`DROP TABLE temp.orders__Sheet1`); err != nil {
				t.Fatal(err)
			}
			if err := catalog.SyncWorkbook(ctx, tx, "book", content); err != nil {
				t.Fatal(err)
			}
			if err := tx.QueryRow(`SELECT count(*) FROM projection.orders__Sheet1 WHERE id='' AND note=''`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("callback lost blank text row: %d %v", count, err)
			}
			if _, err := tx.Exec(`UPDATE SOURCE_WORKBOOK SET SHEETS_='["orders__Sheet1","orders__Other"]'`); err != nil {
				t.Fatal(err)
			}
			if _, err := catalog.SyncUploadedWorkbook(ctx, tx, "book", management.ImportedWorkbook{Content: content, Delimited: true}); err == nil || !strings.Contains(err.Error(), "单工作表") {
				t.Fatalf("multi-sheet replacement accepted: %v", err)
			}
		})
	}
}
