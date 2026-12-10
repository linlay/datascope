package management

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"datascope-server/internal/audit"
)

// A link locates a resource. It never conveys authority to use it.
type ShareLink struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Key  string `json:"key"`
}
type ShareRequest struct {
	ID        string `json:"id"`
	Link      string `json:"link"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	State     string `json:"state"`
	Requested string `json:"requested"`
	Reviewed  string `json:"reviewed,omitempty"`
	Reviewer  int64  `json:"reviewer,omitempty"`
}
type Sharing struct {
	Links    []ShareLink    `json:"links,omitempty"`
	Requests []ShareRequest `json:"requests,omitempty"`
}

func (s *Store) Sharing(ctx context.Context, db string) (Sharing, error) {
	x, e := s.Source(ctx, db)
	if e != nil {
		return Sharing{}, e
	}
	var out Sharing
	e = x.withState(ctx, false, func(st *sourceState) error {
		out = Sharing{slices.Clone(st.Sharing.Links), slices.Clone(st.Sharing.Requests)}
		return nil
	})
	return out, e
}
func (s Sharing) Find(id string) (ShareLink, bool) {
	for _, v := range s.Links {
		if v.ID == id {
			return v, true
		}
	}
	return ShareLink{}, false
}
func (s Sharing) bookAllowed(user int64, book string) bool {
	if book == "" {
		return false
	}
	for _, r := range s.Requests {
		if r.UserID == user && r.State == "approved" {
			l, ok := s.Find(r.Link)
			if ok && l.Kind == "workbook" && l.Key == book {
				return true
			}
		}
	}
	return false
}
func (s *Store) SharedBook(ctx context.Context, user int64, db, book string) bool {
	if book == "" {
		return false
	}
	org, e := s.SourceOrganization(ctx, db)
	if e != nil || !s.Member(ctx, org, user) {
		return false
	}
	sharing, e := s.Sharing(ctx, db)
	return e == nil && sharing.bookAllowed(user, book)
}
func (s *Store) ResourceLink(ctx context.Context, db, kind, key string) (ShareLink, error) {
	var out ShareLink
	e := s.sourceChange(ctx, db, "share.link", map[string]string{"kind": kind, "resource": key}, func(st *sourceState) error {
		out = st.ensureShareLink(kind, key)
		return nil
	})
	return out, e
}
func (s *Store) RequestShare(ctx context.Context, db, link string, u User) (ShareRequest, error) {
	var out ShareRequest
	e := s.sourceChange(ctx, db, "share.request", map[string]any{"link": link, "user": u.ID}, func(st *sourceState) error {
		l, ok := st.Sharing.Find(link)
		if !ok {
			return sql.ErrNoRows
		}
		for _, r := range st.Sharing.Requests {
			if r.Link == link && r.UserID == u.ID && (r.State == "pending" || l.Kind == "workbook" && r.State == "approved") {
				out = r
				return nil
			}
		}
		out = ShareRequest{ID: audit.ID(), Link: link, UserID: u.ID, Username: u.Username, State: "pending", Requested: time.Now().UTC().Format(time.RFC3339Nano)}
		st.Sharing.Requests = append(st.Sharing.Requests, out)
		return nil
	})
	return out, e
}

// DecideShare serializes membership checks with grant changes and publishes the
// decision and permission in one source configuration generation.
func (s *Store) DecideShare(ctx context.Context, db, id, decision string, actor User, business int64) error {
	return fileLock(ctx, s.Path+".organization.lock", func() error {
		if !s.Can(ctx, actor.ID, db, "grant") {
			return ErrDenied
		}
		manageIdentity := actor.SystemAdmin || s.OwnsSource(ctx, actor.ID, db)
		canQuery := s.Can(ctx, actor.ID, db, "query")
		canEdit := s.Can(ctx, actor.ID, db, "raw_query") && s.Can(ctx, actor.ID, db, "config.write")
		org, e := s.SourceOrganization(ctx, db)
		if e != nil {
			return e
		}
		detail := map[string]any{"request": id, "reviewer": actor.ID}
		return s.sourceChange(ctx, db, "share."+decision, detail, func(st *sourceState) error {
			for i := range st.Sharing.Requests {
				r := &st.Sharing.Requests[i]
				if r.ID != id {
					continue
				}
				l, ok := st.Sharing.Find(r.Link)
				if !ok {
					return sql.ErrNoRows
				}
				detail["target_user"] = r.UserID
				detail["resource"] = l.Key
				detail["kind"] = l.Kind
				switch decision {
				case "revoke":
					if l.Kind != "workbook" || r.State != "approved" {
						return errors.New("仅可撤销已批准的工作簿授权")
					}
					r.State = "revoked"
				case "reject", "approve":
					if r.State != "pending" {
						return errors.New("申请已处理，请刷新")
					}
					if decision == "reject" {
						r.State = "rejected"
						break
					}
					target, e := s.User(ctx, r.UserID)
					if e != nil || !target.Active || !s.Member(ctx, org, r.UserID) {
						return errors.New("请先确认申请人已启用并加入该空间")
					}
					if l.Kind == "workbook" {
						if !canEdit && !st.Sharing.bookAllowed(actor.ID, l.Key) {
							return ErrDenied
						}
					} else {
						if !canQuery {
							return ErrDenied
						}
						if err := st.addQueryAccess(db, r.UserID, manageIdentity, business); err != nil {
							return err
						}
					}
					r.State = "approved"
				default:
					return errors.New("无效的审批操作")
				}
				r.Reviewer = actor.ID
				r.Reviewed = time.Now().UTC().Format(time.RFC3339Nano)
				return nil
			}
			return sql.ErrNoRows
		})
	})
}

// addQueryAccess modifies only the query permission and an unbound business identity.
func (st *sourceState) addQueryAccess(db string, user int64, manageIdentity bool, business int64) error {
	index := slices.IndexFunc(st.Grants, func(g Grant) bool { return g.UserID == user })
	if index < 0 {
		index = len(st.Grants)
		st.Grants = append(st.Grants, Grant{UserID: user, DatabaseID: db})
	}
	grant := &st.Grants[index]
	if grant.BusinessUserID == 0 && manageIdentity && business > 0 {
		grant.BusinessUserID = business
	}
	if grant.BusinessUserID <= 0 {
		return errors.New("需要空间所有者或系统管理员绑定申请人的业务身份")
	}
	if !slices.Contains(grant.Permissions, "query") {
		grant.Permissions = append(grant.Permissions, "query")
	}
	return nil
}

// SharedWorkbookKeys returns only file grants for a current space member.
func (s *Store) SharedWorkbookKeys(ctx context.Context, user int64, db string) (map[string]bool, error) {
	org, e := s.SourceOrganization(ctx, db)
	if e != nil {
		return nil, e
	}
	if !s.Member(ctx, org, user) {
		return nil, nil
	}
	sharing, e := s.Sharing(ctx, db)
	if e != nil {
		return nil, e
	}
	approved := map[string]bool{}
	for _, r := range sharing.Requests {
		if r.UserID == user && r.State == "approved" {
			approved[r.Link] = true
		}
	}
	books := map[string]bool{}
	for _, l := range sharing.Links {
		if l.Kind == "workbook" && approved[l.ID] {
			books[l.Key] = true
		}
	}
	return books, nil
}

func (st *sourceState) ensureShareLink(kind, key string) ShareLink {
	for _, l := range st.Sharing.Links {
		if l.Kind == kind && l.Key == key {
			return l
		}
	}
	l := ShareLink{audit.ID(), kind, key}
	st.Sharing.Links = append(st.Sharing.Links, l)
	return l
}

// AddCollaborator grants a single file and resolves any pending request for that file.
func (s *Store) AddCollaborator(ctx context.Context, db, book string, actor, target int64) error {
	return fileLock(ctx, s.Path+".organization.lock", func() error {
		if !s.Can(ctx, actor, db, "grant") {
			return ErrDenied
		}
		inherited := s.Can(ctx, actor, db, "raw_query") && s.Can(ctx, actor, db, "config.write")
		org, e := s.SourceOrganization(ctx, db)
		if e != nil {
			return e
		}
		person, e := s.User(ctx, target)
		if e != nil || !person.Active || !s.Member(ctx, org, target) {
			return ErrDenied
		}
		if s.Can(ctx, target, db, "raw_query") && s.Can(ctx, target, db, "config.write") {
			return errors.New("成员已通过数据源权限获得编辑权")
		}
		return s.sourceChange(ctx, db, "share.add_collaborator", map[string]any{"resource": book, "target_user": target, "actor": actor}, func(st *sourceState) error {
			if !inherited && !st.Sharing.bookAllowed(actor, book) {
				return ErrDenied
			}
			link := st.ensureShareLink("workbook", book)
			now := time.Now().UTC().Format(time.RFC3339Nano)
			for i := range st.Sharing.Requests {
				r := &st.Sharing.Requests[i]
				if r.Link != link.ID || r.UserID != target {
					continue
				}
				if r.State == "approved" {
					return nil
				}
				if r.State == "pending" {
					r.State = "approved"
					r.Reviewer = actor
					r.Reviewed = now
					return nil
				}
			}
			st.Sharing.Requests = append(st.Sharing.Requests, ShareRequest{ID: audit.ID(), Link: link.ID, UserID: target, Username: person.Username, State: "approved", Requested: now, Reviewed: now, Reviewer: actor})
			return nil
		})
	})
}
