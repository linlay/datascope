package adminapi

import (
	"archive/zip"
	"bytes"
	"testing"

	"datascope-server/internal/catalog"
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
	defaultWidth := 15.0
	check(book.SetSheetProps("Sheet1", &excelize.SheetPropsOptions{DefaultColWidth: &defaultWidth}))
	check(book.SetColWidth("Sheet1", "B", "B", 22))
	buf, err := book.WriteToBuffer()
	check(err)
	data := buf.Bytes()
	for range 2 {
		data, err = editorWorkbook(data, "test-password")
		check(err)
		got, err := excelize.OpenReader(bytes.NewReader(data))
		check(err)
		rules, err := got.GetDataValidations("Sheet1")
		check(err)
		if len(rules) != 1 || rules[0].Sqref != "C3:XFD1048576" || rules[0].Formula1 != "ISBLANK(C3)" || !rules[0].ShowInputMessage || !rules[0].ShowErrorMessage || rules[0].ErrorStyle == nil || *rules[0].ErrorStyle != "stop" {
			t.Fatalf("unexpected validation rules: %+v", rules)
		}
		protection, err := got.GetSheetProtection("Sheet1")
		check(err)
		if protection.InsertRows || !protection.DeleteRows || protection.InsertColumns || protection.DeleteColumns || !protection.SelectUnlockedCells {
			t.Fatal(protection)
		}
		if got.UnprotectSheet("Sheet1", "wrong") == nil || got.UnprotectWorkbook("wrong") != excelize.ErrUnprotectWorkbook {
			t.Fatal("expected protected data sheet and unlocked workbook tabs")
		}
		styleID, err := got.GetCellStyle("Sheet1", "A2")
		check(err)
		header, err := got.GetStyle(styleID)
		check(err)
		if header.Protection == nil || !header.Protection.Locked {
			t.Fatal("unlocked header")
		}
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		check(err)
		found := false
		for _, part := range z.File {
			if part.Name != "xl/worksheets/sheet1.xml" {
				continue
			}
			doc, err := catalog.WorkbookXML(part)
			check(err)
			cols := doc.Root().FindElements("./cols/col")
			if len(cols) != 3 {
				t.Fatalf("expected three column ranges, got %d", len(cols))
			}
			for i, width := range []string{"15", "22", "15"} {
				if actual := cols[i].SelectAttrValue("width", ""); actual != width {
					t.Fatalf("column range %d width = %q, want %q", i, actual, width)
				}
			}
			allowed := doc.Root().FindElement("./protectedRanges/protectedRange")
			if allowed != nil {
				t.Fatal("legacy edit range remains", allowed)
			}
			for _, cell := range []string{"A3", "B5", "A4", "B1000", "XFD1000000"} {
				styleID, err := got.GetCellStyle("Sheet1", cell)
				check(err)
				style, err := got.GetStyle(styleID)
				check(err)
				if style.Protection == nil || style.Protection.Locked {
					t.Fatalf("data cell %s locked", cell)
				}
			}
			for _, cell := range []string{"A1", "XFD1", "A2", "XFD2"} {
				styleID, err := got.GetCellStyle("Sheet1", cell)
				check(err)
				style, err := got.GetStyle(styleID)
				check(err)
				if style.Protection == nil || !style.Protection.Locked {
					t.Fatalf("header cell %s unlocked", cell)
				}
			}
			found = true
		}
		check(got.Close())
		if !found {
			t.Fatal("missing worksheet")
		}
	}
}

func TestEditorWorkbookPreservesReadOnlySheets(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	for _, name := range []string{"Protected", "Hidden", "Empty", "HeaderOnly"} {
		if _, err := book.NewSheet(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Sheet1", "Protected", "Hidden", "HeaderOnly"} {
		if err := book.SetCellStr(name, "A1", "id"); err != nil {
			t.Fatal(err)
		}
	}
	if err := book.ProtectSheet("Protected", &excelize.SheetProtectionOptions{Password: "source-password"}); err != nil {
		t.Fatal(err)
	}
	if err := book.SetSheetVisible("Hidden", false); err != nil {
		t.Fatal(err)
	}
	unlocked, err := book.NewStyle(&excelize.Style{Protection: &excelize.Protection{Locked: false}})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Protected", "Hidden", "Empty"} {
		if err := book.SetColStyle(name, "C:D", unlocked); err != nil {
			t.Fatal(err)
		}
		if err := book.SetCellStyle(name, "B3", "B3", unlocked); err != nil {
			t.Fatal(err)
		}
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	for range 3 {
		data, err = editorWorkbook(data, "editor-password")
		if err != nil {
			t.Fatal(err)
		}
		got, err := excelize.OpenReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Protected", "Hidden", "Empty", "HeaderOnly"} {
			protection, err := got.GetSheetProtection(name)
			if err != nil {
				t.Fatal(err)
			}
			editable := name == "HeaderOnly"
			if protection.InsertRows || protection.DeleteRows != editable {
				t.Fatalf("unexpected row permissions for %s", name)
			}
			for _, cell := range []string{"B3", "C100", "XFD1000"} {
				id, err := got.GetCellStyle(name, cell)
				if err != nil {
					t.Fatal(err)
				}
				style, err := got.GetStyle(id)
				if err != nil {
					t.Fatal(err)
				}
				if style.Protection == nil || style.Protection.Locked == editable {
					t.Fatalf("unexpected lock for %s!%s", name, cell)
				}
			}
		}
		got.Close()
	}
}

func TestEditorWorkbookPreservesFormatsAndBoundsStyleCount(t *testing.T) {
	book := excelize.NewFile()
	defer book.Close()
	book.SetCellStr("Sheet1", "A3", "amount")
	book.SetCellFloat("Sheet1", "A4", 12.5, 2, 64)
	formatted, err := book.NewStyle(&excelize.Style{NumFmt: 2, Font: &excelize.Font{Bold: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := book.SetColStyle("Sheet1", "C:D", formatted); err != nil {
		t.Fatal(err)
	}
	if err := book.SetCellStyle("Sheet1", "A4", "A4", formatted); err != nil {
		t.Fatal(err)
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	count := 0
	for pass := range 3 {
		data, err = editorWorkbook(data, "editor-password")
		if err != nil {
			t.Fatal(err)
		}
		got, err := excelize.OpenReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for _, cell := range []string{"A4", "C1000"} {
			id, err := got.GetCellStyle("Sheet1", cell)
			if err != nil {
				t.Fatal(err)
			}
			style, err := got.GetStyle(id)
			if err != nil {
				t.Fatal(err)
			}
			if style.NumFmt != 2 || style.Font == nil || !style.Font.Bold || style.Protection == nil || style.Protection.Locked {
				t.Fatalf("format or protection changed for %s: %+v", cell, style)
			}
		}
		got.Close()
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range archive.File {
			if part.Name != "xl/styles.xml" {
				continue
			}
			doc, err := catalog.WorkbookXML(part)
			if err != nil {
				t.Fatal(err)
			}
			current := len(doc.Root().SelectElement("cellXfs").ChildElements())
			if pass > 0 && current != count {
				t.Fatalf("styles grow on reopen: %d -> %d", count, current)
			}
			count = current
		}
	}
}
