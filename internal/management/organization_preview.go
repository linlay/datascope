package management

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// PreviewOrganizationMigration runs against a stopped installation or its backup.
// It reads only the registry and the grants required to compare effective access.
func PreviewOrganizationMigration(ctx context.Context, path string) ([]OrganizationSource, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(abs + ".configuration-pending"); err == nil {
		return nil, errors.New("存在待恢复的配置提交，请先完成恢复后再生成清单")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro"}).String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT DATABASE_ID_,NAME_ FROM SOURCE_REGISTRY WHERE STATE_='ACTIVE' ORDER BY DATABASE_ID_")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrganizationSource{}
	for rows.Next() {
		var src OrganizationSource
		if err = rows.Scan(&src.ID, &src.Name); err != nil {
			return nil, err
		}
		if !sourceID.MatchString(src.ID) {
			return nil, fmt.Errorf("非法数据源 ID %q", src.ID)
		}
		var doc struct {
			Grants []Grant `json:"grants"`
		}
		if err = readDocument(filepath.Join(filepath.Dir(abs), "databases", src.ID, "management", "grant.yml"), &doc); err != nil {
			return nil, err
		}
		src.Grants = doc.Grants
		out = append(out, src)
	}
	return out, rows.Err()
}
