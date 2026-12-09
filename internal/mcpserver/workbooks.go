package mcpserver

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"datascope-server/internal/catalog"
	"datascope-server/internal/guard"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xuri/excelize/v2"
)

func workbookTool(name string) bool {
	return name == "read_workbook_range" || name == "update_workbook_cells"
}

func registerWorkbookTools(s *mcp.Server, h handlers) {
	registerBusinessTool(s, h, &mcp.Tool{Name: "read_workbook_range", Description: "省略参数列出关联工作簿 ID 和工作表名。读取时提供 workbook_id、sheet、range（A1 或 A1:B4，最多 1000 格），返回显示值及 revision。", Annotations: readOnly("读取 Excel 区域")}, handlers.readWorkbook)
	registerBusinessTool(s, h, &mcp.Tool{Name: "update_workbook_cells", Description: "提交同一关联工作表的 1–500 个普通单元格。传入读取时的 revision。value 接受文本、数字、布尔值。版本冲突或在线编辑中时，请重新读取后核对目标。"}, handlers.updateWorkbook)
}

type readWorkbookInput struct {
	SourceSelection
	WorkbookID string `json:"workbook_id,omitempty"`
	Sheet      string `json:"sheet,omitempty"`
	Range      string `json:"range,omitempty"`
}

type workbookEntry struct {
	ID       string   `json:"workbook_id"`
	Title    string   `json:"title"`
	Sheets   []string `json:"sheets"`
	Revision int64    `json:"revision"`
}

const workbookJoin = ` FROM main.SOURCE_WORKBOOK S JOIN main.PERSONAL_WORKBOOK B ON B.ID_=S.BOOK_
 JOIN main.SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ WHERE R.STATE_='ACTIVE' AND S.SOURCE_=?`

func (h handlers) readWorkbook(ctx context.Context, _ *mcp.CallToolRequest, in readWorkbookInput) (*mcp.CallToolResult, any, error) {
	m, src := h.opts.Management, h.opts.DatabaseID
	if err := guard.Require(ctx, m, src, "raw_query"); err != nil {
		return nil, nil, err
	}
	if in.WorkbookID == "" && in.Sheet == "" && in.Range == "" {
		rows, err := m.DB.QueryContext(ctx, "SELECT B.ID_,B.TITLE_,B.REVISION_,S.SHEETS_,S.PREFIX_,S.IMPORT_SCHEMA_"+workbookJoin+" ORDER BY S.rowid", src)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		out := []workbookEntry{}
		for rows.Next() {
			var b workbookEntry
			var tables, prefix, mapping string
			if err := rows.Scan(&b.ID, &b.Title, &b.Revision, &tables, &prefix, &mapping); err != nil {
				return nil, nil, err
			}
			b.Sheets, err = catalog.WorkbookSheetNames(tables, prefix, mapping)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, b)
		}
		return nil, map[string]any{"workbooks": out}, rows.Err()
	}
	r, err := parseCellRange(in.Range)
	if err != nil || int64(r.right-r.left+1)*int64(r.bottom-r.top+1) > 1000 {
		return nil, nil, errors.New("请提供最多 1000 格的有效 A1 区域")
	}

	snap, err := h.workbookSnapshot(ctx, in.WorkbookID, in.Sheet)
	if err != nil {
		return nil, nil, err
	}
	defer snap.book.Close()
	values := [][]string{}
	for y := r.top; y <= r.bottom; y++ {
		row := []string{}
		for x := r.left; x <= r.right; x++ {
			cell, _ := excelize.CoordinatesToCellName(x, y)
			v, err := snap.book.GetCellValue(in.Sheet, cell)
			if err != nil {
				return nil, nil, err
			}
			row = append(row, v)
		}
		values = append(values, row)
	}
	return nil, map[string]any{"workbook_id": in.WorkbookID, "sheet": in.Sheet, "range": in.Range, "revision": snap.revision, "values": values}, nil
}

type workbookSnapshot struct {
	book     *excelize.File
	revision int64
	path     string
	data     []byte
}

func (h handlers) workbookSnapshot(ctx context.Context, id, sheet string) (workbookSnapshot, error) {
	var s workbookSnapshot
	var data []byte
	var tables, prefix, mapping string
	err := h.opts.Management.DB.QueryRowContext(ctx, "SELECT B.CONTENT_,B.REVISION_,S.PATH_,S.SHEETS_,S.PREFIX_,S.IMPORT_SCHEMA_"+workbookJoin+" AND B.ID_=?", h.opts.DatabaseID, id).Scan(&data, &s.revision, &s.path, &tables, &prefix, &mapping)
	if err != nil {
		return s, err
	}
	names, err := catalog.WorkbookSheetNames(tables, prefix, mapping)
	if err != nil {
		return s, err
	}
	if !slices.Contains(names, sheet) {
		return s, errors.New("请选择关联工作表")
	}
	s.data = data
	s.book, err = excelize.OpenReader(bytes.NewReader(data), excelize.Options{UnzipSizeLimit: 64 << 20, UnzipXMLSizeLimit: 8 << 20})
	return s, err
}

type workbookCell struct {
	Cell  string `json:"cell"`
	Value any    `json:"value"`
}

type updateWorkbookInput struct {
	SourceSelection
	WorkbookID string         `json:"workbook_id"`
	Sheet      string         `json:"sheet"`
	Revision   int64          `json:"revision"`
	Cells      []workbookCell `json:"cells"`
}

var revisionConflict = errors.New("工作簿版本冲突，请重新读取并核对目标单元格")

func (h handlers) updateWorkbook(ctx context.Context, _ *mcp.CallToolRequest, in updateWorkbookInput) (result *mcp.CallToolResult, output any, err error) {
	m, src := h.opts.Management, h.opts.DatabaseID
	for _, p := range []string{"raw_query", "workbook.write"} {
		if err := guard.Require(ctx, m, src, p); err != nil {
			return nil, nil, err
		}
	}
	if len(in.Cells) == 0 || len(in.Cells) > 500 {
		return nil, nil, errors.New("每批需要 1 至 500 个单元格")
	}
	auditor := m.AuditFor(src)
	event, _ := auditor.Start(ctx, "workbook.update", "")
	if event != nil {
		cells := make([]string, len(in.Cells))
		for i, c := range in.Cells {
			cells[i] = c.Cell
		}
		event.Detail = map[string]any{"workbook_id": in.WorkbookID, "sheet": in.Sheet, "revision": in.Revision, "cells": cells}
		defer func() { _ = auditor.Finish(event, err) }()
	}
	s, err := h.workbookSnapshot(ctx, in.WorkbookID, in.Sheet)
	if err != nil {
		return nil, nil, err
	}
	defer s.book.Close()
	if in.Revision != s.revision {
		return nil, nil, revisionConflict
	}
	locations, err := editCells(s, in.Sheet, in.Cells)
	if err != nil {
		return nil, nil, err
	}
	buf, err := s.book.WriteToBuffer()
	if err != nil {
		return nil, nil, err
	}
	if buf.Len() > catalog.MaxImportFileBytes {
		return nil, nil, errors.New("工作簿超过大小限制")
	}
	db, err := catalog.OpenWorkbookProjection(ctx, m.Path, s.path)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	var generation int64
	var busy bool
	err = tx.QueryRowContext(ctx, `SELECT B.GENERATION_, EXISTS(SELECT 1 FROM main.WORKBOOK_EDITOR_LEASE L WHERE L.BOOK_=B.ID_ AND L.GENERATION_=B.GENERATION_ AND L.EXPIRES_>?)`+workbookJoin+" AND B.ID_=? AND B.REVISION_=? AND S.PATH_=?", time.Now().Unix(), src, in.WorkbookID, in.Revision, s.path).Scan(&generation, &busy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, revisionConflict
	}
	if err != nil {
		return nil, nil, err
	}
	if busy {
		return nil, nil, errors.New("工作簿正在在线编辑，请在关闭编辑器后重新读取")
	}
	if err = catalog.SyncWorkbook(ctx, tx, in.WorkbookID, buf.Bytes()); err != nil {
		return nil, nil, err
	}
	var problem string
	if err = tx.QueryRowContext(ctx, "SELECT SYNC_ERROR_ FROM main.SOURCE_WORKBOOK WHERE BOOK_=?", in.WorkbookID).Scan(&problem); err != nil {
		return nil, nil, err
	}
	if problem != "" {
		return nil, nil, errors.New(problem)
	}
	if err = catalog.SaveWorkbookContent(ctx, tx, in.WorkbookID, buf.Bytes(), generation+1); err != nil {
		return nil, nil, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM main.WORKBOOK_SAVE_EVENT WHERE BOOK_=?", in.WorkbookID); err != nil {
		return nil, nil, err
	}
	if err = catalog.UpdateWorkbookStorage(ctx, tx, src); err != nil {
		return nil, nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{"workbook_id": in.WorkbookID, "sheet": in.Sheet, "revision": in.Revision + 1, "cells": locations, "synced": true}, nil
}
