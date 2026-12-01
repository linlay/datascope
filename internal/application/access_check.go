package application

import (
	"context"
	"database/sql"
	"datascope-server/internal/management"
	"errors"
	"fmt"
)

// Evaluate the main space endpoint for a directory user. A signed row claim
// can be supplied for simulation; this never authenticates a submitted identity.
func (s *Service) checkSpaceAccess(ctx context.Context, in Input) ([]string, error) {
	u, err := s.Management.User(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	org, err := s.Management.SourceOrganization(ctx, in.DatabaseID)
	if err != nil {
		return nil, err
	}
	d, err := s.Catalog.GetContext(ctx, in.DatabaseID)
	if err != nil {
		return nil, err
	}
	cfg, err := s.Management.SpaceAuthentication(ctx, org)
	if err != nil {
		return nil, err
	}
	notes := []string{fmt.Sprintf("空间 %s · 数据源 %s", org, d.Name)}
	if !u.Active {
		return append(notes, "账号已停用"), nil
	}
	if !s.Management.Member(ctx, org, u.ID) {
		return append(notes, "账号不是此空间成员"), nil
	}
	notes = append(notes, "账号已启用且属于此空间")
	if !d.MCPEnabled {
		return append(notes, "数据源未开启 MCP"), nil
	}
	if cfg == nil {
		p, err := s.Management.ResolveAuth(ctx, "DATABASE", d.ID)
		if err != nil {
			return nil, err
		}
		if !p.Local() {
			return append(notes, "兼容入口仅对个人 Token 开放本地账号模式的数据源"), nil
		}
	} else {
		switch cfg.Mode {
		case "NONE", "TOKEN":
			return append(notes, "此入口使用专用服务身份，请查看该身份的逐库授权"), nil
		case "ONEID", "OAUTH":
			var ok bool
			err = s.Management.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM OIDC_ACCOUNT WHERE USER_ID_=? AND ISSUER_=?)", u.ID, cfg.Issuer).Scan(&ok)
			if err != nil {
				return nil, err
			}
			if !ok {
				return append(notes, "账号来源或签发方与空间配置不匹配"), nil
			}
		}
	}
	g, err := s.Management.Grant(ctx, u.ID, d.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return append(notes, "没有该数据源的显式授权"), nil
	}
	if err != nil {
		return nil, err
	}
	permissions := management.GrantCapabilities(g)
	if len(permissions) == 0 {
		return append(notes, "已有授权未包含查询、知识读取或动作执行权限"), nil
	}
	row := g.BusinessUserID
	if cfg != nil && (cfg.Mode == "ONEID" || cfg.Mode == "OAUTH") {
		if in.BusinessUserID <= 0 {
			return append(notes, fmt.Sprintf("已获业务权限 %v。请填写令牌中的业务身份编号以核对行权限（授权编号 %d）", permissions, row)), nil
		}
		if row != 0 && row != in.BusinessUserID {
			return append(notes, "令牌中的业务身份编号与库授权不匹配"), nil
		}
		row = in.BusinessUserID
	}
	_, err = s.Catalog.CheckSourceIdentity(ctx, d, management.BusinessAccount{Username: u.Username, Active: true, DatabaseID: d.ID, BusinessUserID: row})
	if errors.Is(err, management.ErrDenied) {
		return append(notes, "数据源身份校验未通过"), nil
	}
	if err != nil {
		return nil, err
	}
	return append(notes, fmt.Sprintf("可列出数据源。业务身份 %d，授权能力 %v；实际工具还受数据源工具开关控制", row, permissions)), nil
}
