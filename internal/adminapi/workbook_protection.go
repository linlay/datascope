package adminapi

import (
	"archive/zip"
	"bytes"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/beevik/etree"
	"github.com/xuri/excelize/v2"
)

// editorWorkbook adds native worksheet protection to the editor's copy.
// Data rows use unlocked styles so editors can delete whole rows. Column and
// header-row defaults also allow unlimited appends without materializing cells.
func editorWorkbook(data []byte, password string, linked ...string) ([]byte, error) {
	book, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 8 << 20})
	if err != nil {
		return nil, err
	}
	defer book.Close()
	if len(linked) > 0 {
		names := book.GetSheetList()
		if len(names) == 0 {
			return nil, errors.New("工作簿没有工作表")
		}
		if err := book.MoveSheet(linked[0], names[0]); err != nil {
			return nil, err
		}
		if err := book.SetSheetVisible(linked[0], true); err != nil {
			return nil, err
		}
	}
	headers := make(map[string]int)
	for _, name := range book.GetSheetList() {
		if len(linked) > 0 && !slices.Contains(linked, name) {
			continue
		}
		headers[name] = 0
		visible, err := book.GetSheetVisible(name)
		if err != nil {
			return nil, err
		}
		key := password
		switch err := book.UnprotectSheet(name, password); {
		case err == nil, errors.Is(err, excelize.ErrUnprotectSheet):
			if visible {
				var width int
				headers[name], width, err = workbookHeader(book, name)
				if err == nil && width > 0 && width < excelize.MaxColumns && headers[name] < excelize.TotalRows {
					err = guardOutsideHeader(book, name, headers[name], width)
				}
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
		// Appending uses the blank rows below the header. Native insertion copies
		// protection from the row above (including the header), so keep it blocked.
		editable := headers[name] > 0
		if err := book.ProtectSheet(name, &excelize.SheetProtectionOptions{Password: key, AlgorithmName: "SHA-512", SelectLockedCells: true, SelectUnlockedCells: true, DeleteRows: editable}); err != nil {
			return nil, err
		}
	}
	// Retire DataScope's legacy structure lock, while preserving a source owner's password.
	err = book.UnprotectWorkbook(password)
	if err != nil && !errors.Is(err, excelize.ErrUnprotectWorkbook) && !errors.Is(err, excelize.ErrUnprotectWorkbookPassword) {
		return nil, err
	}
	buffer, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return applyWorkbookRowStyles(buffer.Bytes(), headers)
}

func workbookHeader(book *excelize.File, name string) (int, int, error) {
	rows, err := book.Rows(name)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for line := 1; rows.Next(); line++ {
		cells, err := rows.Columns()
		if err != nil {
			return 0, 0, err
		}
		for _, cell := range cells {
			if strings.TrimSpace(cell) != "" {
				return line, len(cells), nil
			}
		}
	}
	return 0, 0, rows.Error()
}

// Validation keeps the cells unlocked for whole-row deletion.
func guardOutsideHeader(book *excelize.File, name string, row, width int) error {
	first, err := excelize.CoordinatesToCellName(width+1, row+1)
	if err != nil {
		return err
	}
	target := first + ":XFD1048576"
	rules, err := book.GetDataValidations(name)
	if err != nil {
		return err
	}
	const title = "超出表头范围"
	for _, rule := range rules {
		if rule.Sqref == target && rule.ErrorTitle != nil && *rule.ErrorTitle == title {
			return nil
		}
	}
	rule := excelize.NewDataValidation(true)
	rule.SetSqref(target)
	rule.Type = "custom"
	rule.Formula1 = "ISBLANK(" + first + ")"
	const message = "请在已有表头对应的列内填写数据。"
	rule.SetInput(title, message)
	rule.SetError(excelize.DataValidationErrorStyleStop, title, message)
	return book.AddDataValidation(name, rule)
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

func applyWorkbookRowStyles(data []byte, headers map[string]int) ([]byte, error) {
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
	sheets := make(map[string]int)
	for _, sheet := range manifest.Root().FindElements("./sheets/sheet") {
		target := targets[sheet.SelectAttrValue("r:id", "")]
		if files[target] == nil {
			return nil, errors.New("missing worksheet")
		}
		if header, protected := headers[sheet.SelectAttrValue("name", "")]; protected {
			sheets[target] = header
		}
	}
	// Reuse equivalent styles on reopen; preserve number formats and appearance.
	styleDoc, err := workbookXML(files[styles])
	if err != nil {
		return nil, err
	}
	xfs := styleDoc.Root().SelectElement("cellXfs")
	if xfs == nil {
		return nil, errors.New("missing cell styles")
	}
	originals := xfs.ChildElements()
	styleKey := func(xf *etree.Element) string {
		doc := etree.NewDocument()
		doc.SetRoot(xf.Copy())
		key, _ := doc.WriteToString()
		return key
	}
	known := make(map[string]int)
	for i, xf := range originals {
		known[styleKey(xf)] = i
	}
	type styleVariant struct {
		original string
		locked   bool
	}
	variants := make(map[styleVariant]string)
	styleFor := func(raw string, locked bool) (string, error) {
		variant := styleVariant{raw, locked}
		if mapped, ok := variants[variant]; ok {
			return mapped, nil
		}
		id := 0
		var err error
		if raw != "" {
			id, err = strconv.Atoi(raw)
		}
		if err != nil || id < 0 || id >= len(originals) {
			return "", errors.New("invalid cell style")
		}
		xf := originals[id].Copy()
		protection := xf.SelectElement("protection")
		if protection == nil {
			protection = xf.CreateElement("protection")
		}
		value := "false"
		if locked {
			value = "true"
		}
		protection.CreateAttr("locked", value)
		xf.CreateAttr("applyProtection", "true")
		key := styleKey(xf)
		index, ok := known[key]
		if !ok {
			index = len(xfs.ChildElements())
			xfs.AddChild(xf)
			known[key] = index
		}
		mapped := strconv.Itoa(index)
		variants[variant] = mapped
		return mapped, nil
	}
	var result bytes.Buffer
	out := zip.NewWriter(&result)
	for _, f := range archive.File {
		header, sheet := sheets[f.Name]
		if !sheet && f.Name != styles {
			if err := out.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		// Styles are written after all worksheets have contributed their variants.
		if f.Name == styles {
			continue
		}
		doc, err := workbookXML(f)
		if err != nil {
			return nil, err
		}
		root := doc.Root()
		if root.SelectElement("sheetProtection") == nil {
			return nil, errors.New("missing sheet protection")
		}
		if old := root.SelectElement("protectedRanges"); old != nil {
			root.RemoveChild(old)
		}
		cols := root.SelectElement("cols")
		if cols == nil {
			cols = etree.NewElement("cols")
			data := root.SelectElement("sheetData")
			if data == nil {
				return nil, errors.New("missing sheet data")
			}
			root.InsertChildAt(data.Index(), cols)
		}
		// Cover gaps between existing column definitions without enumerating cells.
		next := 1
		for _, col := range cols.ChildElements() {
			min, e1 := strconv.Atoi(col.SelectAttrValue("min", ""))
			max, e2 := strconv.Atoi(col.SelectAttrValue("max", ""))
			if e1 != nil || e2 != nil || min < next || max < min || max > excelize.MaxColumns {
				return nil, errors.New("invalid column range")
			}
			if next < min {
				gap := etree.NewElement("col")
				gap.CreateAttr("min", strconv.Itoa(next))
				gap.CreateAttr("max", strconv.Itoa(min-1))
				cols.InsertChildAt(col.Index(), gap)
			}
			next = max + 1
		}
		if next <= excelize.MaxColumns {
			col := cols.CreateElement("col")
			col.CreateAttr("min", strconv.Itoa(next))
			col.CreateAttr("max", strconv.Itoa(excelize.MaxColumns))
		}
		columnStyles := make([]string, excelize.MaxColumns+1)
		// Give style-only ranges an explicit display width in the editor copy.
		defaultWidth := "9.140625" // excelize's standard column width
		if format := root.SelectElement("sheetFormatPr"); format != nil {
			defaultWidth = format.SelectAttrValue("defaultColWidth", defaultWidth)
		}
		for _, col := range cols.ChildElements() {
			if col.SelectAttr("width") == nil {
				col.CreateAttr("width", defaultWidth)
			}
			original := col.SelectAttrValue("style", "0")
			min, _ := strconv.Atoi(col.SelectAttrValue("min", ""))
			max, _ := strconv.Atoi(col.SelectAttrValue("max", ""))
			for i := min; i <= max; i++ {
				columnStyles[i] = original
			}
			mapped, err := styleFor(original, header == 0)
			if err != nil {
				return nil, err
			}
			col.CreateAttr("style", mapped)
		}
		data := root.SelectElement("sheetData")
		if data == nil {
			return nil, errors.New("missing sheet data")
		}
		// Lock the header and any leading blank rows across the entire sheet width.
		rowElements := make(map[int]*etree.Element)
		for _, row := range data.ChildElements() {
			number, err := strconv.Atoi(row.SelectAttrValue("r", ""))
			if err != nil || number < 1 {
				return nil, errors.New("invalid row number")
			}
			rowElements[number] = row
			locked := header == 0 || number <= header
			originalRow := row.SelectAttrValue("s", "")
			mapped, err := styleFor(originalRow, locked)
			if err != nil {
				return nil, err
			}
			row.CreateAttr("s", mapped)
			row.CreateAttr("customFormat", "1")
			for _, cell := range row.ChildElements() {
				column, _, err := excelize.CellNameToCoordinates(cell.SelectAttrValue("r", ""))
				if err != nil {
					return nil, err
				}
				original := cell.SelectAttrValue("s", "")
				if original == "" {
					original = originalRow
					if original == "" {
						original = columnStyles[column]
					}
				}
				mapped, err := styleFor(original, locked)
				if err != nil {
					return nil, err
				}
				cell.CreateAttr("s", mapped)
			}
		}
		for number := header; number >= 1; number-- {
			if rowElements[number] != nil {
				continue
			}
			row := etree.NewElement("row")
			row.CreateAttr("r", strconv.Itoa(number))
			mapped, err := styleFor("", true)
			if err != nil {
				return nil, err
			}
			row.CreateAttr("s", mapped)
			row.CreateAttr("customFormat", "1")
			index := len(data.Child)
			for _, existing := range data.ChildElements() {
				n, _ := strconv.Atoi(existing.SelectAttrValue("r", ""))
				if n > number {
					index = existing.Index()
					break
				}
			}
			data.InsertChildAt(index, row)
		}
		dest, err := out.CreateHeader(&f.FileHeader)
		if err != nil {
			return nil, err
		}
		if _, err := doc.WriteTo(dest); err != nil {
			return nil, err
		}
	}
	xfs.CreateAttr("count", strconv.Itoa(len(xfs.ChildElements())))
	dest, err := out.CreateHeader(&files[styles].FileHeader)
	if err != nil {
		return nil, err
	}
	if _, err := styleDoc.WriteTo(dest); err != nil {
		return nil, err
	}
	if err := out.Close(); err != nil {
		return nil, err
	}
	return result.Bytes(), nil
}
