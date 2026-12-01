package adminapi

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/beevik/etree"
	"github.com/xuri/excelize/v2"
)

// editorWorkbook adds native worksheet protection to the editor's copy.
// Password-free edit ranges leave the table body writable without materializing
// every blank cell in sparse tables or changing its number format.
func editorWorkbook(data []byte, password string) ([]byte, error) {
	book, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 8 << 20})
	if err != nil {
		return nil, err
	}
	defer book.Close()
	ranges := make(map[string]string)
	for _, name := range book.GetSheetList() {
		visible, err := book.GetSheetVisible(name)
		if err != nil {
			return nil, err
		}
		key := password
		switch err := book.UnprotectSheet(name, password); {
		case err == nil, errors.Is(err, excelize.ErrUnprotectSheet):
			if visible {
				ranges[name], err = workbookEditRange(book, name)
				if err != nil {
					return nil, err
				}
			}
		case errors.Is(err, excelize.ErrUnprotectSheetPassword):
			// Keep an independently protected source sheet read-only on reopen.
			key += "-readonly"
		default:
			return nil, err
		}
		if err := book.ProtectSheet(name, &excelize.SheetProtectionOptions{Password: key, AlgorithmName: "SHA-512", SelectLockedCells: true, SelectUnlockedCells: true}); err != nil {
			return nil, err
		}
	}
	if err := book.ProtectWorkbook(&excelize.WorkbookProtectionOptions{Password: password, LockStructure: true}); err != nil {
		return nil, err
	}
	buffer, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return applyWorkbookRanges(buffer.Bytes(), ranges)
}

func workbookEditRange(book *excelize.File, name string) (string, error) {
	rows, err := book.Rows(name)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var spans []string
	var width, start, last int
	flush := func() {
		if start > 0 {
			first, _ := excelize.CoordinatesToCellName(1, start)
			end, _ := excelize.CoordinatesToCellName(width, last)
			spans = append(spans, first+":"+end)
			start = 0
		}
	}
	for line := 1; rows.Next(); line++ {
		cells, err := rows.Columns()
		if err != nil {
			return "", err
		}
		nonempty := false
		for _, cell := range cells {
			if strings.TrimSpace(cell) != "" {
				nonempty = true
				break
			}
		}
		if !nonempty {
			flush()
			continue
		}
		if width == 0 {
			width = len(cells)
			continue
		}
		if start == 0 {
			start = line
		}
		last = line
	}
	flush()
	return strings.Join(spans, " "), rows.Error()
}

func workbookXML(file *zip.File) (*etree.Document, error) {
	if file == nil {
		return nil, errors.New("missing workbook part")
	}
	r, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	doc := etree.NewDocument()
	if _, err = doc.ReadFrom(r); err != nil {
		return nil, err
	}
	if doc.Root() == nil {
		return nil, errors.New("empty workbook part")
	}
	return doc, nil
}

func applyWorkbookRanges(data []byte, ranges map[string]string) ([]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	files := make(map[string]*zip.File)
	for _, f := range archive.File {
		files[f.Name] = f
	}
	manifest, err := workbookXML(files["xl/workbook.xml"])
	if err != nil {
		return nil, err
	}
	rels, err := workbookXML(files["xl/_rels/workbook.xml.rels"])
	if err != nil {
		return nil, err
	}
	targets := make(map[string]string)
	styles := ""
	for _, rel := range rels.Root().ChildElements() {
		target := rel.SelectAttrValue("Target", "")
		if path.IsAbs(target) {
			target = strings.TrimPrefix(target, "/")
		} else {
			target = path.Join("xl", target)
		}
		targets[rel.SelectAttrValue("Id", "")] = target
		if strings.HasSuffix(rel.SelectAttrValue("Type", ""), "/styles") {
			styles = target
		}
	}
	sheets := make(map[string]string)
	for _, sheet := range manifest.Root().FindElements("./sheets/sheet") {
		target := targets[sheet.SelectAttrValue("r:id", "")]
		if files[target] == nil {
			return nil, errors.New("missing worksheet")
		}
		sheets[target] = ranges[sheet.SelectAttrValue("name", "")]
	}
	var result bytes.Buffer
	out := zip.NewWriter(&result)
	for _, f := range archive.File {
		ref, sheet := sheets[f.Name]
		if !sheet && f.Name != styles {
			if err := out.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		doc, err := workbookXML(f)
		if err != nil {
			return nil, err
		}
		root := doc.Root()
		if sheet {
			guard := root.SelectElement("sheetProtection")
			if guard == nil {
				return nil, errors.New("missing sheet protection")
			}
			if old := root.SelectElement("protectedRanges"); old != nil {
				root.RemoveChild(old)
			}
			if ref != "" {
				allowed := etree.NewElement("protectedRanges")
				area := allowed.CreateElement("protectedRange")
				area.CreateAttr("name", "DataScopeRows")
				area.CreateAttr("sqref", ref)
				root.InsertChildAt(guard.Index()+1, allowed)
			}
		} else {
			// Pre-existing unlocked cell, row or column styles must not open
			// holes in the header or beyond the table.
			for _, xf := range root.FindElements(".//xf/protection") {
				xf.CreateAttr("locked", "1")
			}
		}
		var dest io.Writer
		if dest, err = out.CreateHeader(&f.FileHeader); err != nil {
			return nil, err
		}
		if _, err = doc.WriteTo(dest); err != nil {
			return nil, err
		}
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	return result.Bytes(), nil
}
