package mcpserver

import (
	"github.com/xuri/excelize/v2"
	"testing"
)

func TestWorkbookCellRestrictions(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	sheet := "Sheet1"
	formulaType, ref := "array", "A3:A4"
	unlocked, err := book.NewStyle(&excelize.Style{Protection: &excelize.Protection{Locked: false}})
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		book.SetCellStr(sheet, "A1", "id"), book.SetCellStr(sheet, "B1", "value"),
		book.SetCellFormula(sheet, "B2", "1+1"), book.SetCellFormula(sheet, "A3", "ROW(A3:A4)", excelize.FormulaOpts{Type: &formulaType, Ref: &ref}),
		book.MergeCell(sheet, "A5", "B5"), book.SetCellStyle(sheet, "A2", "A2", unlocked),
		book.ProtectSheet(sheet, &excelize.SheetProtectionOptions{Password: "test"}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	s := workbookSnapshot{book: book, data: raw.Bytes()}
	for _, addr := range []string{"B2", "A4", "B5", "A1", "B6", "C2", "A1048576", "a0", "$A$2"} {
		if _, err := editCells(s, sheet, []workbookCell{{Cell: addr, Value: "bad"}}); err == nil {
			t.Fatal("unexpected write to", addr)
		}
	}
	if _, err := editCells(s, sheet, []workbookCell{{Cell: "a2", Value: "=1+2"}}); err != nil {
		t.Fatal(err)
	}
	value, err := book.GetCellValue(sheet, "A2")
	if err != nil || value != "=1+2" {
		t.Fatal(value, err)
	}
	formula, err := book.GetCellFormula(sheet, "A2")
	if err != nil || formula != "" {
		t.Fatal(formula, err)
	}
}
