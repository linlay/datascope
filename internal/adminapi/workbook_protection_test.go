package adminapi

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestEditorWorkbookProtection(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for cell, value := range map[string]string{"A2": "id", "B2": "note", "A3": "001", "B5": "entry"} {
		check(book.SetCellStr("Sheet1", cell, value))
	}
	style, err := book.NewStyle(&excelize.Style{Protection: &excelize.Protection{Locked: false}})
	check(err)
	check(book.SetCellStyle("Sheet1", "A2", "B2", style))
	buf, err := book.WriteToBuffer()
	check(err)
	data := buf.Bytes()
	for range 2 {
		data, err = editorWorkbook(data, "test-password")
		check(err)
		got, err := excelize.OpenReader(bytes.NewReader(data))
		check(err)
		protection, err := got.GetSheetProtection("Sheet1")
		check(err)
		if protection.InsertRows || protection.DeleteRows || protection.InsertColumns || protection.DeleteColumns || !protection.SelectUnlockedCells {
			t.Fatal(protection)
		}
		if got.UnprotectSheet("Sheet1", "wrong") == nil || got.UnprotectWorkbook("wrong") == nil {
			t.Fatal("unprotected structure")
		}
		styleID, err := got.GetCellStyle("Sheet1", "A2")
		check(err)
		header, err := got.GetStyle(styleID)
		check(err)
		if header.Protection == nil || !header.Protection.Locked {
			t.Fatal("unlocked header")
		}
		check(got.Close())
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		check(err)
		found := false
		for _, part := range z.File {
			if part.Name != "xl/worksheets/sheet1.xml" {
				continue
			}
			doc, err := workbookXML(part)
			check(err)
			allowed := doc.Root().FindElement("./protectedRanges/protectedRange")
			if allowed == nil || allowed.SelectAttrValue("sqref", "") != "A3:B3 A5:B5" {
				t.Fatal("unexpected editable area", allowed)
			}
			found = true
		}
		if !found {
			t.Fatal("missing worksheet")
		}
	}
}
