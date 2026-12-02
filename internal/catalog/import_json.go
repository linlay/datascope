package catalog

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"datascope-server/internal/management"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Walk the bounded upload twice: discover the union of fields, then insert
// records individually without retaining a decoded copy of the entire dataset.
func importJSON(ctx context.Context, db *sql.DB, src io.Reader, format string) error {
	data, err := io.ReadAll(io.LimitReader(src, MaxImportFileBytes+1))
	if err != nil {
		return err
	}
	if len(data) > MaxImportFileBytes {
		return errors.New("文件不能超过 20 MiB")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(data) {
		return errors.New("JSON 需要 UTF-8 编码")
	}
	records, err := jsonRecords(data, format)
	if err != nil {
		return err
	}
	fields := map[string]bool{}
	err = records(func(row map[string]json.RawMessage) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for k := range row {
			fields[k] = true
		}
		if len(fields) > 2000 {
			return errors.New("JSON 字段超过 2000 列")
		}
		return nil
	})
	if err != nil {
		return err
	}
	headers := make([]string, 0, len(fields))
	for k := range fields {
		headers = append(headers, k)
	}
	slices.Sort(headers)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var stmt *sql.Stmt
	mapping := management.ImportSchema(ctx)
	if len(mapping) > 0 {
		if len(mapping) != 1 || mapping[0].Source != "data" {
			return errors.New("JSON 导入映射与源表不一致")
		}
		stmt, err = createMappedImportTable(ctx, tx, "main", mapping[0], headers)
	} else {
		stmt, err = createImportTable(ctx, tx, "data", headers, "")
	}
	if err != nil {
		return err
	}
	defer stmt.Close()
	rowNumber := 0
	err = records(func(row map[string]json.RawMessage) error {
		rowNumber++
		values := make([]any, len(headers))
		for i, k := range headers {
			raw := row[k]
			if len(raw) == 0 {
				continue
			}
			value, err := jsonCell(raw)
			if err != nil {
				return err
			}
			values[i] = value
		}
		if len(mapping) > 0 {
			if err := convertImportValues(values, mapping[0], rowNumber); err != nil {
				return err
			}
		}
		_, err := stmt.ExecContext(ctx, values...)
		return err
	})
	if err != nil {
		return err
	}
	return tx.Commit()
}

type visitJSONRecords func(func(map[string]json.RawMessage) error) error

func jsonRecords(data []byte, format string) (visitJSONRecords, error) {
	lines := format == "jsonl" || format == "ndjson"
	if !lines {
		data = bytes.TrimSpace(data)
		if !json.Valid(data) {
			return nil, errors.New("无效的 JSON 文件")
		}
		if data[0] == '{' {
			var wrapper map[string]json.RawMessage
			if err := json.Unmarshal(data, &wrapper); err != nil {
				return nil, err
			}
			if format == "jsonld" && wrapper["@graph"] != nil {
				data = wrapper["@graph"]
				if data[0] != '[' {
					return nil, errors.New("@graph 必须是对象数组")
				}
			} else {
				return func(visit func(map[string]json.RawMessage) error) error { return visit(wrapper) }, nil
			}
		}
		if data[0] != '[' {
			return nil, errors.New("请提供对象或对象数组")
		}
	}
	return func(visit func(map[string]json.RawMessage) error) error {
		if lines {
			scanner := bufio.NewScanner(bytes.NewReader(data))
			scanner.Buffer(make([]byte, 4096), MaxImportFileBytes+1)
			for line := 1; scanner.Scan(); line++ {
				b := bytes.TrimSpace(scanner.Bytes())
				if len(b) == 0 {
					continue
				}
				var row map[string]json.RawMessage
				if err := json.Unmarshal(b, &row); err != nil || row == nil {
					return fmt.Errorf("第 %d 行必须是单个 JSON 对象", line)
				}
				if err := visit(row); err != nil {
					return err
				}
			}
			return scanner.Err()
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		if _, err := dec.Token(); err != nil {
			return err
		}
		for i := 1; dec.More(); i++ {
			var row map[string]json.RawMessage
			if err := dec.Decode(&row); err != nil || row == nil {
				return fmt.Errorf("第 %d 条记录必须是 JSON 对象", i)
			}
			if err := visit(row); err != nil {
				return err
			}
		}
		return nil
	}, nil
}

func jsonCell(raw json.RawMessage) (any, error) {
	switch raw[0] {
	case 'n':
		return nil, nil
	case 't':
		return true, nil
	case 'f':
		return false, nil
	case '"':
		var value string
		err := json.Unmarshal(raw, &value)
		return value, err
	case '{', '[':
		return string(raw), nil
	default:
		number := string(raw)
		if n, err := strconv.ParseInt(number, 10, 64); err == nil {
			return n, nil
		}
		if strings.ContainsAny(number, ".eE") {
			if n, err := strconv.ParseFloat(number, 64); err == nil {
				return n, nil
			}
		}
		return number, nil
	}
}
