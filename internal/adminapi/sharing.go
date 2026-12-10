package adminapi

import (
	"database/sql"
	"errors"
	"net/http"

	"datascope-server/internal/application"
	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
)

func shareTitle(app *application.Service, r *http.Request, db *catalog.Database, kind, key string) (string, bool) {
	if kind == "table" && db.Config != nil {
		for _, p := range db.Config.Tables {
			if p != nil && p.Table == key && (p.Enabled == nil || *p.Enabled) {
				return key, true
			}
		}
	}
	if kind == "workbook" && key != "" {
		var title string
		err := app.Management.DB.QueryRowContext(r.Context(), "SELECT B.TITLE_ FROM SOURCE_WORKBOOK S JOIN PERSONAL_WORKBOOK B ON B.ID_=S.BOOK_ JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ AND R.STATE_='ACTIVE' WHERE S.SOURCE_=? AND S.BOOK_=?", db.ID, key).Scan(&title)
		return title, err == nil
	}
	return "", false
}
func shareAccess(app *application.Service, r *http.Request, u management.User, db, kind, key string) bool {
	m := app.Management
	ctx := r.Context()
	if kind == "table" {
		bid, e := m.BusinessID(ctx, u.ID, db)
		return e == nil && bid > 0 && m.Can(ctx, u.ID, db, "query")
	}
	return kind == "workbook" && (m.SharedBook(ctx, u.ID, db, key) || m.Can(ctx, u.ID, db, "raw_query") && m.Can(ctx, u.ID, db, "config.write"))
}
func serveSharing(w http.ResponseWriter, r *http.Request, app *application.Service, u management.User, id, op string) {
	m := app.Management
	ctx := r.Context()
	db, err := app.Catalog.Get(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var input struct {
		Kind, Key, Link, Request string
		Business, UserID         int64
	}
	if r.Method == http.MethodPost && !decode(w, r, &input) {
		return
	}
	var out any
	switch {
	case op == "collaborators" && (r.Method == "GET" || r.Method == "POST"):
		key := r.URL.Query().Get("book")
		if !shareAccess(app, r, u, id, "workbook", key) {
			err = management.ErrDenied
			break
		}
		if _, ok := shareTitle(app, r, db, "workbook", key); !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method == "POST" {
			err = m.AddCollaborator(ctx, id, key, u.ID, input.UserID)
			out = map[string]bool{"ok": err == nil}
		} else {
			out, err = workbookCollaborators(r, m, u.ID, id, key)
		}
	case op == "link" && r.Method == "POST":
		if !shareAccess(app, r, u, id, input.Kind, input.Key) {
			err = management.ErrDenied
			break
		}
		if _, ok := shareTitle(app, r, db, input.Kind, input.Key); !ok {
			http.NotFound(w, r)
			return
		}
		out, err = m.ResourceLink(ctx, id, input.Kind, input.Key)
	case (op == "open" && r.Method == "GET") || (op == "request" && r.Method == "POST"):
		sharing, e := m.Sharing(ctx, id)
		if e != nil {
			err = e
			break
		}
		token := input.Link
		if op == "open" {
			token = r.URL.Query().Get("link")
		}
		l, ok := sharing.Find(token)
		if !ok {
			http.NotFound(w, r)
			return
		}
		title, ok := shareTitle(app, r, db, l.Kind, l.Key)
		if !ok {
			http.NotFound(w, r)
			return
		}
		allowed := shareAccess(app, r, u, id, l.Kind, l.Key)
		if op == "request" {
			if allowed {
				out = map[string]bool{"allowed": true}
				break
			}
			out, err = m.RequestShare(ctx, id, l.ID, u)
			break
		}
		status := ""
		for _, v := range sharing.Requests {
			if v.UserID == u.ID && v.Link == l.ID {
				status = v.State
			}
		}
		view := map[string]any{"allowed": allowed, "status": status, "kind": l.Kind}
		if allowed {
			org, e := m.SourceOrganization(ctx, id)
			if e != nil {
				err = e
				break
			}
			view["space"] = org
			view["source"] = db.Name
			view["key"] = l.Key
			view["title"] = title
		}
		out = view
	case op == "reviews" && r.Method == "GET":
		if !m.Can(ctx, u.ID, id, "grant") {
			err = management.ErrDenied
			break
		}
		var state management.Sharing
		state, err = m.Sharing(ctx, id)
		links := make([]map[string]string, 0, len(state.Links))
		for _, l := range state.Links {
			title, _ := shareTitle(app, r, db, l.Kind, l.Key)
			links = append(links, map[string]string{"id": l.ID, "key": l.Key, "kind": l.Kind, "title": title})
		}
		out = map[string]any{"links": links, "requests": state.Requests}
	case (op == "approve" || op == "reject" || op == "revoke") && r.Method == "POST":
		if !m.Can(ctx, u.ID, id, "grant") {
			err = management.ErrDenied
			break
		}
		if op == "approve" {
			state, e := m.Sharing(ctx, id)
			if e != nil {
				err = e
				break
			}
			for _, v := range state.Requests {
				if v.ID == input.Request {
					l, _ := state.Find(v.Link)
					if _, ok := shareTitle(app, r, db, l.Kind, l.Key); !ok {
						http.NotFound(w, r)
						return
					}
					break
				}
			}
		}
		err = m.DecideShare(ctx, id, input.Request, op, u, input.Business)
		out = map[string]bool{"ok": err == nil}
	default:
		http.NotFound(w, r)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		platformError(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func sharedBooks(w http.ResponseWriter, r *http.Request, m *management.Store, u management.User) {
	ctx := r.Context()
	rows, e := m.DB.QueryContext(ctx, `SELECT S.SOURCE_,S.ORG_,R.NAME_,B.ID_,B.TITLE_ FROM ORG_SOURCE S JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ JOIN SOURCE_WORKBOOK W ON W.SOURCE_=S.SOURCE_ JOIN PERSONAL_WORKBOOK B ON B.ID_=W.BOOK_ JOIN ORGANIZATION O ON O.ID_=S.ORG_ WHERE R.STATE_='ACTIVE' AND (O.OWNER_=? OR EXISTS (SELECT 1 FROM ORG_MEMBER M WHERE M.ORG_=S.ORG_ AND M.USER_=?)) ORDER BY S.SOURCE_,B.ID_`, u.ID, u.ID)
	if e != nil {
		platformError(w, e)
		return
	}
	type entry struct {
		DB     string `json:"db"`
		Space  string `json:"space"`
		Source string `json:"source"`
		ID     string `json:"id"`
		Title  string `json:"title"`
	}
	var candidates []entry
	for rows.Next() {
		var b entry
		if e = rows.Scan(&b.DB, &b.Space, &b.Source, &b.ID, &b.Title); e != nil {
			break
		}
		candidates = append(candidates, b)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		platformError(w, e)
		return
	}
	result := []entry{}
	var previous string
	var allowed map[string]bool
	for _, b := range candidates {
		if previous != b.DB {
			allowed, e = m.SharedWorkbookKeys(ctx, u.ID, b.DB)
			if e != nil {
				platformError(w, e)
				return
			}
			previous = b.DB
		}
		if allowed[b.ID] {
			result = append(result, b)
		}
	}
	writeJSON(w, 200, result)
}

func workbookCollaborators(r *http.Request, m *management.Store, actor int64, db, book string) (any, error) {
	ctx := r.Context()
	orgID, e := m.SourceOrganization(ctx, db)
	if e != nil {
		return nil, e
	}
	org, e := m.Organization(ctx, orgID)
	if e != nil {
		return nil, e
	}
	members, e := m.Members(ctx, orgID)
	if e != nil {
		return nil, e
	}
	state, e := m.Sharing(ctx, db)
	if e != nil {
		return nil, e
	}
	manage := m.Can(ctx, actor, db, "grant")
	type person struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Username string `json:"username"`
		Role     string `json:"role,omitempty"`
		Grant    string `json:"grant,omitempty"`
	}
	allowed := []person{}
	available := []person{}
	scopes := map[int64]string{}
	for _, link := range state.Links {
		if link.Kind == "workbook" && link.Key == book {
			for _, item := range state.Requests {
				if item.Link == link.ID && item.State == "approved" {
					scopes[item.UserID] = item.ID
				}
			}
			break
		}
	}
	for _, u := range members {
		if !u.Active {
			continue
		}
		p := person{ID: u.ID, Username: u.Username, Name: u.Name}
		switch {
		case u.ID == org.Owner:
			p.Role = "owner"
		case m.Can(ctx, u.ID, db, "raw_query") && m.Can(ctx, u.ID, db, "config.write"):
			p.Role = "source"
		case scopes[u.ID] != "":
			p.Role = "workbook"
			if manage {
				p.Grant = scopes[u.ID]
			}
		default:
			if manage {
				available = append(available, p)
			}
			continue
		}
		allowed = append(allowed, p)
	}
	return map[string]any{"members": allowed, "available": available, "manage": manage}, nil
}
