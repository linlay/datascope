package mcpserver

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"

	"datascope-server/internal/catalog"
	"github.com/xuri/excelize/v2"
)

func coordinate(cell string) (int, int, error) {
	x, y, err := excelize.CellNameToCoordinates(cell)
	if err != nil {
		return 0, 0, err
	}
	canonical, err := excelize.CoordinatesToCellName(x, y)
	if err != nil || !strings.EqualFold(cell, canonical) {
		return 0, 0, errors.New("无效单元格地址")
	}
	return x, y, nil
}

func parseCellRange(ref string) (cellBounds, error) {
	start, end, pair := strings.Cut(ref, ":")
	if !pair {
		end = start
	}
	left, top, err := coordinate(start)
	if err != nil {
		return cellBounds{}, err
	}
	right, bottom, err := coordinate(end)
	if err != nil || right < left || bottom < top {
		return cellBounds{}, errors.New("无效单元格区域")
	}
	return cellBounds{left, top, right, bottom}, nil
}

func editCells(snapshot workbookSnapshot, sheet string, cells []workbookCell) ([]string, error) {
	book := snapshot.book
	visible, err := book.GetSheetVisible(sheet)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, errors.New("隐藏的工作表不可修改")
	}
	limits, err := sheetWriteRestrictions(snapshot.data, sheet)
	if err != nil {
		return nil, err
	}

	header, width, err := catalog.WorkbookHeader(book, sheet)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	locations := []string{}
	for _, c := range cells {
		addr := strings.ToUpper(c.Cell)
		x, y, err := coordinate(addr)
		if err != nil || header == 0 || y <= header || x > width || seen[addr] {
			return nil, fmt.Errorf("重复或超出数据区域的单元格 %q", addr)
		}
		// Excelize materializes intervening rows and reserves the previous row's width.
		if added := y - limits.lastRow; added > 500 || added > 0 && int64(added)*int64(width) > 65536 {
			return nil, errors.New("新增区域过大，请从已有数据末尾分批写入")
		}
		for _, r := range limits.ranges {
			if x >= r.left && x <= r.right && y >= r.top && y <= r.bottom {
				return nil, fmt.Errorf("%s 位于合并或公式区域", addr)
			}
		}
		if limits.protected {
			id, err := book.GetCellStyle(sheet, addr)
			if err != nil {
				return nil, err
			}
			style, err := book.GetStyle(id)
			if err != nil {
				return nil, err
			}
			if style == nil || style.Protection == nil || style.Protection.Locked {
				return nil, fmt.Errorf("%s 是受保护的单元格", addr)
			}
		}
		formula, err := book.GetCellFormula(sheet, addr)
		if err != nil {
			return nil, err
		}
		t, err := book.GetCellType(sheet, addr)
		if err != nil {
			return nil, err
		}
		if formula != "" || t == excelize.CellTypeFormula {
			return nil, fmt.Errorf("%s 是公式单元格", addr)
		}
		switch v := c.Value.(type) {
		case string:
			if len(utf16.Encode([]rune(v))) > 32767 {
				return nil, errors.New("单元格文本过长")
			}
			err = book.SetCellStr(sheet, addr, v)
		case float64, bool:
			err = book.SetCellValue(sheet, addr, v)
		default:
			return nil, errors.New("value 需要文本、数字或布尔值")
		}
		if err != nil {
			return nil, err
		}
		seen[addr] = true
		locations = append(locations, addr)
	}
	return locations, nil
}

// Array formula output cells can lack a formula element of their own. Inspect
// the worksheet's declared ranges before changing any of their cached values.
type cellBounds struct{ left, top, right, bottom int }
type sheetRestrictions struct {
	protected bool
	lastRow   int
	ranges    []cellBounds
}

func sheetWriteRestrictions(data []byte, sheet string) (sheetRestrictions, error) {
	var limits sheetRestrictions
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return limits, err
	}
	parts, _, err := catalog.WorkbookParts(archive)
	if err != nil {
		return limits, err
	}
	part := parts[sheet]
	if part == nil {
		return limits, errors.New("找不到工作表")
	}
	reader, err := part.Open()
	if err != nil {
		return limits, err
	}
	defer reader.Close()
	decoder := xml.NewDecoder(reader)

	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return limits, err
		}
		elem, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch elem.Name.Local {
		case "sheetProtection":
			limits.protected = true
		case "row":
			limits.lastRow++
			for _, attr := range elem.Attr {
				if attr.Name.Local == "r" {
					n, err := strconv.Atoi(attr.Value)
					if err != nil {
						return limits, err
					}
					limits.lastRow = n
					break
				}
			}
		case "mergeCell", "f":
			for _, attr := range elem.Attr {
				if attr.Name.Local != "ref" {
					continue
				}
				r, err := parseCellRange(strings.ReplaceAll(attr.Value, "$", ""))
				if err != nil {
					return limits, err
				}
				limits.ranges = append(limits.ranges, r)
			}
		}
	}
	return limits, nil
}
