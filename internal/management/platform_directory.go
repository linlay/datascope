package management

import "context"

type DirectorySource struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Organization string `json:"organization_id"`
}
type PlatformDirectory struct {
	Organizations []Organization    `json:"organizations"`
	Sources       []DirectorySource `json:"sources"`
}

// PlatformDirectory returns searchable metadata without opening each source's business database.
func (s *Store) PlatformDirectory(ctx context.Context, actor User) (*PlatformDirectory, error) {
	if !actor.Active || !actor.SystemAdmin {
		return nil, ErrDenied
	}
	groups, err := s.Organizations(ctx, actor)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT R.DATABASE_ID_, R.NAME_, COALESCE(S.ORG_,?)
 FROM SOURCE_REGISTRY R LEFT JOIN ORG_SOURCE S ON R.DATABASE_ID_=S.SOURCE_
 WHERE R.STATE_='ACTIVE' ORDER BY R.NAME_,R.DATABASE_ID_`, LegacyOrganization)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	d := &PlatformDirectory{Organizations: groups, Sources: []DirectorySource{}}
	for rows.Next() {
		var src DirectorySource
		if err := rows.Scan(&src.ID, &src.Name, &src.Organization); err != nil {
			return nil, err
		}
		d.Sources = append(d.Sources, src)
	}
	return d, rows.Err()
}
