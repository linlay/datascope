package adminapi

import (
	"bytes"
	"datascope-server/deploy/connectors"
	"datascope-server/internal/application"
	"datascope-server/internal/audit"
	"datascope-server/internal/catalog"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
	"encoding/json"
	"errors"
	"golang.org/x/time/rate"
	"net/http"
	"strings"
	"time"
)

type webUser struct {
	management.User
	DocumentHubEnabled bool `json:"document_hub_enabled"`
}

// PlatformHandler protects every legacy and new API. There is no unauthenticated API fallback.
func PlatformHandler(app *application.Service, next http.Handler) http.Handler {
	m := app.Management
	files := newDocumentHub()
	direct := newWorkbookOffice(m)
	if direct != nil && direct.callbackBase != "" {
		direct.callbackBase += app.APIPrefix
	}
	filesEnabled := direct != nil || files.enabled()
	limiter := rate.NewLimiter(2, 10)
	external := newExternalAuth(app)
	confirmation := ActionConfirmationHandler(app)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if external.handle(w, r) {
			return
		}
		if r.URL.Path == "/api/action-oauth/callback" && r.Method == "GET" {
			businessOAuthCallback(app, w, r)
			return
		}
		if r.URL.Path == "/actions/confirm" {
			confirmation.ServeHTTP(w, external.withIdentity(r))
			return
		}
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if direct != nil && strings.HasPrefix(r.URL.Path, workbookServicePath) {
			direct.service(w, r)
			return
		}
		ctx := audit.With(r.Context(), audit.Metadata{RequestID: audit.From(r.Context()).RequestID, Source: "web", Tool: r.URL.Path})
		w.Header().Set("X-Request-ID", audit.From(ctx).RequestID)
		r = r.WithContext(ctx)
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/spaces/"); ok {
			org, action, ok := strings.Cut(rest, "/")
			if !ok {
				http.NotFound(w, r)
				return
			}
			if action == "login-info" || action == "token" {
				configured, err := m.SpaceAuthentication(ctx, org)
				if err != nil {
					http.Error(w, "无法读取空间认证配置", 503)
					return
				}
				if configured != nil && configured.Mode != "ACCOUNT" {
					writeJSON(w, 400, map[string]string{"error": "请使用空间独立鉴权连接器"})
					return
				}
			}
			if action == "login-info" && r.Method == "GET" {
				o, err := m.Organization(ctx, org)
				if err != nil {
					http.NotFound(w, r)
					return
				}
				writeJSON(w, 200, map[string]any{"space_id": org, "name": o.Name, "mcp_endpoint": strings.TrimRight(app.MCPBase, "/") + "/spaces/" + org, "expires_in": 3600})
				return
			}
			if action == "token" && r.Method == "POST" {
				writeJSON(w, http.StatusGone, map[string]string{"error": "请登录 DataScope，在空间设置的个人 Token 中签发目录账号凭据"})
				return
			}
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/api/auth/login" && r.Method == "POST" {
			if !limiter.Allow() {
				writeJSON(w, 429, map[string]string{"error": "登录过于频繁，请稍后重试"})
				return
			}
			var in struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			if !decode(w, r, &in) {
				return
			}
			ev, e := m.Audit.Start(ctx, "auth.login", "")
			if e != nil {
				platformError(w, e)
				return
			}
			policy, e := m.ResolveAuth(ctx, "API", "platform")
			var u management.User
			if e == nil {
				if policy.Provider.Type == "PLATFORM_ACCOUNT" {
					u, e = m.Authenticate(ctx, in.Username, in.Password)
				} else {
					var a management.BusinessAccount
					a, e = m.VerifyAccount(ctx, policy, "", in.Username, in.Password)
					if e == nil {
						u, e = m.PlatformIdentity(ctx, policy, a)
					}
				}
			}
			if ev != nil {
				ev.ActorID = u.ID
			}
			if done := m.Audit.Finish(ev, e); done != nil {
				platformError(w, done)
				return
			}
			if e != nil {
				writeJSON(w, 401, map[string]string{"error": e.Error()})
				return
			}
			if e := setWebSession(w, r, app, u, policy, 0, management.SessionCredentials{}); e != nil {
				platformError(w, e)
				return
			}
			writeJSON(w, 200, webUser{u, filesEnabled})
			return
		}
		var u management.User
		var credentials management.SessionCredentials
		var e error
		var session string
		if headers := r.Header.Values("Authorization"); len(headers) > 0 {
			fields := strings.Fields(headers[0])
			if len(headers) != 1 || len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
				e = management.ErrDenied
			} else {
				u, e = m.PlatformBearerUser(ctx, fields[1])
			}
			if e != nil {
				w.Header().Set("WWW-Authenticate", "Bearer")
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "用户 Token 无效或已过期"})
				return
			}
			// Downstream integrations use their own credentials.
			r.Header.Del("Authorization")
		} else {
			if c, err := r.Cookie("platform_session"); err == nil {
				session = c.Value
			}
			u, credentials, e = m.SessionIdentity(ctx, session, "web")
			if e != nil {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "请先登录"})
				return
			}
		}
		meta := audit.From(ctx)
		meta.ActorID = u.ID
		audit.UpdateRequest(ctx, "", u.ID)
		ctx = guard.WithUser(audit.With(ctx, meta), u)
		r = r.WithContext(ctx)
		if r.URL.Path == "/api/shared-books" && r.Method == "GET" {
			sharedBooks(w, r, m, u)
			return
		}
		if strings.HasPrefix(r.URL.Path, xiaojunPrefix) {
			xiaojun(w, r, credentials, m, u.SystemAdmin)
			return
		}
		if r.URL.Path == personalFilesPath || strings.HasPrefix(r.URL.Path, personalFilesPath+"/") {
			if direct != nil {
				direct.personal(w, r, u)
			} else {
				files.serve(w, r, u, m, credentials.AccessToken)
			}
			return
		}
		if r.URL.Path == "/api/auth/me" && r.Method == "GET" {
			writeJSON(w, 200, webUser{u, filesEnabled})
			return
		}
		if r.URL.Path == "/api/auth/logout" && r.Method == "POST" {
			if session == "" {
				writeJSON(w, 200, map[string]bool{"ok": true})
				return
			}
			e := m.Logout(ctx, session)
			if e != nil {
				platformError(w, e)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "platform_session", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		}
		if r.URL.Path == "/api/connectors/datascope-admin.zip" {
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			archive, err := connectors.AdminArchive(app.ManagementMCPURL)
			if err != nil {
				platformError(w, err)
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="datascope-admin.zip"`)
			w.Write(archive)
			return
		}
		releaseRoute := r.URL.Path == "/api/management/release"
		if (releaseRoute || r.URL.Path == "/api/management/call") && r.Method == "POST" {
			limit := int64(1 << 20)
			if releaseRoute {
				if !u.SystemAdmin {
					platformError(w, management.ErrDenied)
					return
				}
				limit = 17 << 20
			}
			var in struct {
				Action    string          `json:"action"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "管理参数无效: " + err.Error()})
				return
			}
			if releaseRoute && in.Action != "export_release" && in.Action != "preview_release" && in.Action != "publish_release" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "不支持的发布操作"})
				return
			}
			arguments, e := application.DecodeInput(in.Arguments)
			if e != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "管理参数无效: " + e.Error()})
				return
			}
			out, e := app.Call(ctx, in.Action, arguments)
			if e != nil {
				platformError(w, e)
				return
			}
			writeJSON(w, 200, out)
			return
		}
		if r.URL.Path == "/api/databases/import" && r.Method == http.MethodPost {
			in := application.Input{RequestID: r.URL.Query().Get("request_id"), OrganizationID: r.URL.Query().Get("organization_id"), Database: &catalog.Database{Name: strings.TrimSpace(r.URL.Query().Get("name"))}, Kind: r.URL.Query().Get("format"), Upload: http.MaxBytesReader(w, r.Body, catalog.MaxImportFileBytes)}
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				if in.OrganizationID == "" {
					var err error
					in.OrganizationID, err = m.EnsurePersonal(ctx, u.ID)
					if err != nil {
						platformError(w, err)
						return
					}
				}
				if !m.CanRegister(ctx, in.OrganizationID, u.ID) {
					platformError(w, management.ErrDenied)
					return
				}
				books, err := readWorkbookUploads(w, r, true)
				if err != nil {
					platformError(w, err)
					return
				}
				if len(books) == 1 {
					books[0].Prefix = ""
				}
				if r.URL.Query().Get("preview") == "1" {
					previewWorkbooks(ctx, w, books)
					return
				}
				if books[0].Raw || !catalog.WorkbookImportFormat(books[0].Format) {
					in.Upload, in.Kind = bytes.NewReader(books[0].Content), books[0].Format
					ctx = management.WithImportSchema(ctx, books[0].Schema)
				} else {
					in.Workbooks, in.Upload, in.Kind = books, nil, "xlsx"
				}
			}
			out, err := app.Call(ctx, "create_database", in)
			if err != nil {
				var limit *http.MaxBytesError
				if errors.As(err, &limit) {
					writeJSON(w, 413, map[string]string{"error": "文件不能超过 20 MiB"})
					return
				}
				platformError(w, err)
				return
			}
			writeJSON(w, 200, out)
			return
		}
		if r.URL.Path == "/api/databases" {
			action := "list_databases"
			in := application.Input{RequestID: r.URL.Query().Get("request_id"), OrganizationID: r.URL.Query().Get("organization_id")}
			if r.Method == "POST" {
				action = "create_database"
				var create struct {
					catalog.Database
					CreateSQLite bool   `json:"create_sqlite"`
					Password     string `json:"password"`
				}
				if !decode(w, r, &create) {
					return
				}
				in.Database = &create.Database
				in.Password = create.Password
				in.CreateSQLite = create.CreateSQLite
			} else if r.Method != "GET" {
				http.NotFound(w, r)
				return
			}
			out, e := app.Call(ctx, action, in)
			if e != nil {
				platformError(w, e)
				return
			}
			writeJSON(w, 200, out)
			return
		}
		id := "default"
		rest := strings.TrimPrefix(r.URL.Path, "/api/")
		if strings.HasPrefix(rest, "databases/") {
			parts := strings.SplitN(strings.TrimPrefix(rest, "databases/"), "/", 2)
			id = parts[0]
			rest = ""
			if len(parts) > 1 {
				rest = parts[1]
			}
		}
		meta = audit.From(ctx)
		meta.DatabaseID = id
		audit.UpdateRequest(ctx, id, 0)
		ctx = audit.With(ctx, meta)
		r = r.WithContext(ctx)
		if rest == "" {
			in := application.Input{DatabaseID: id}
			action := "get_database"
			if r.Method == "PUT" {
				in.Database = newDatabase()
				if !decode(w, r, in.Database) {
					return
				}
				in.Database.ID = id
				action = "save_database"
			} else if r.Method != "GET" {
				http.NotFound(w, r)
				return
			}
			out, e := app.Call(ctx, action, in)
			if e != nil {
				platformError(w, e)
				return
			}
			writeJSON(w, 200, out)
			return
		}
		if op, ok := strings.CutPrefix(rest, "sharing/"); ok {
			serveSharing(w, r, app, u, id, op)
			return
		}
		if rest == "freshness" && r.Method == "GET" {
			if e := guard.Require(ctx, m, id, "query"); e != nil {
				platformError(w, e)
				return
			}
			rows, e := m.DB.QueryContext(ctx, `SELECT B.TITLE_,COALESCE(T.synced_at,''),S.SYNC_ERROR_!='' FROM SOURCE_WORKBOOK S JOIN PERSONAL_WORKBOOK B ON B.ID_=S.BOOK_ LEFT JOIN workbook_sync_time T ON T.book=S.BOOK_ WHERE S.SOURCE_=? ORDER BY B.TITLE_,B.ID_`, id)
			if e != nil {
				platformError(w, e)
				return
			}
			defer rows.Close()
			type item struct {
				Title string `json:"title"`
				At    string `json:"at"`
				Stale bool   `json:"stale"`
			}
			out := []item{}
			for rows.Next() {
				var x item
				if e = rows.Scan(&x.Title, &x.At, &x.Stale); e != nil {
					platformError(w, e)
					return
				}
				out = append(out, x)
			}
			if e = rows.Err(); e != nil {
				platformError(w, e)
				return
			}
			writeJSON(w, 200, out)
			return
		}
		if strings.HasPrefix(rest, "bi/") {
			biHandler(app, w, r, id, strings.TrimPrefix(rest, "bi/"))
			return
		}
		if rest == "workbooks" || strings.HasPrefix(rest, "workbooks/") {
			handleSourceWorkbooks(w, r, m, id, strings.TrimPrefix(rest, "workbooks"))
			return
		}
		if rest == "workbook/editor-config" || rest == "workbook/status" {
			scoped := m.SharedBook(ctx, u.ID, id, r.URL.Query().Get("book"))
			if err := guard.Require(ctx, m, id, "raw_query"); !scoped && err != nil {
				platformError(w, err)
				return
			}
			if rest == "workbook/status" && r.Method == http.MethodGet {
				var syncError string
				var revision int64
				if err := m.DB.QueryRowContext(ctx, "SELECT S.SYNC_ERROR_,B.REVISION_ FROM SOURCE_WORKBOOK S JOIN PERSONAL_WORKBOOK B ON B.ID_=S.BOOK_ JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ WHERE S.SOURCE_=? AND R.STATE_='ACTIVE' AND (?='' OR S.BOOK_=?) ORDER BY S.rowid LIMIT 1", id, r.URL.Query().Get("book"), r.URL.Query().Get("book")).Scan(&syncError, &revision); err != nil {
					http.NotFound(w, r)
					return
				}
				writeJSON(w, 200, map[string]any{"sync_error": syncError, "revision": revision})
				return
			}
			if rest != "workbook/editor-config" || r.Method != http.MethodPost {
				http.NotFound(w, r)
				return
			}
			if err := guard.Require(ctx, m, id, "config.write"); !scoped && err != nil {
				platformError(w, err)
				return
			}
			var file workbookInfo
			if err := m.DB.QueryRowContext(ctx, "SELECT B.ID_,B.TITLE_,B.GENERATION_ FROM SOURCE_WORKBOOK S JOIN PERSONAL_WORKBOOK B ON S.BOOK_=B.ID_ JOIN SOURCE_REGISTRY R ON R.DATABASE_ID_=S.SOURCE_ WHERE S.SOURCE_=? AND R.STATE_='ACTIVE' AND (?='' OR S.BOOK_=?) ORDER BY S.rowid LIMIT 1", id, r.URL.Query().Get("book"), r.URL.Query().Get("book")).Scan(&file.ID, &file.Title, &file.Generation); err != nil {
				http.NotFound(w, r)
				return
			}
			if direct == nil || !direct.ready() {
				writeJSON(w, 503, map[string]string{"error": "在线编辑服务配置不完整"})
				return
			}
			if err := direct.editor(w, file, u, r.URL.Query().Get("lang")); err != nil {
				platformError(w, err)
			}
			return
		}
		if rest == "business-mcp" {
			businessWorkbench(app, w, r, id)
			return
		}
		permission := "config.read"
		switch {
		case rest == "query" || strings.HasSuffix(rest, "/rows"):
			permission = "raw_query"
		case rest == "rewrite":
			permission = "query"
		case rest == "mcp/call":
			permission = "query"
		case rest == "mcp/verify":
			permission = "impersonate"
		case rest == "employees" || rest == "users":
			permission = "query"
		}
		if e := guard.Require(ctx, m, id, permission); e != nil {
			original := ""
			if r.Method == "POST" && (rest == "query" || rest == "rewrite") {
				var in struct {
					SQL string `json:"sql"`
				}
				_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in)
				original = in.SQL
			}
			ev, ae := m.Audit.Start(ctx, "access.denied", original)
			if ae == nil {
				ae = m.Audit.Finish(ev, e)
			}
			platformError(w, audit.Join(e, ae))
			return
		}
		// Production verification relies on demo-specific direct reads and is not a public API.
		if rest == "mcp/verify" {
			writeJSON(w, 403, map[string]string{"error": "请通过独立测试运行演示验收"})
			return
		}
		if rest == "employees" || rest == "users" {
			d, e := app.Catalog.Get(id)
			if e != nil {
				platformError(w, e)
				return
			}
			if e = d.ValidateAuthentication(); e != nil {
				platformError(w, e)
				return
			}
			if e = guard.Require(ctx, m, id, "impersonate"); e != nil {
				platformError(w, e)
				return
			}
			grants, e := m.Grants(ctx, id)
			if e != nil {
				platformError(w, e)
				return
			}
			org, e := m.SourceOrganization(ctx, id)
			if e != nil {
				platformError(w, e)
				return
			}
			out := []map[string]any{}
			for _, g := range grants {
				if !m.Member(ctx, org, g.UserID) {
					continue
				}
				u, e := m.User(ctx, g.UserID)
				if e != nil || !u.Active {
					continue
				}
				a := management.BusinessAccount{DatabaseID: id, Username: u.Username, Active: true, BusinessUserID: g.BusinessUserID, BusinessUsername: u.Username}
				if _, e = app.Catalog.CheckSourceIdentity(ctx, d, a); e == nil {
					out = append(out, map[string]any{"id": a.Subject().Value(), "emp_no": u.Username, "name": u.Name, "status": "active", "role_code": "", "roles": "空间成员"})
				}
			}
			writeJSON(w, 200, out)
			return
		}
		next.ServeHTTP(w, r)
	})
	return localhostOnlyHost(http.NewCrossOriginProtection().Handler(audit.HTTPHandler(m.Audit, "web", h)))
}

func setWebSession(w http.ResponseWriter, r *http.Request, app *application.Service, u management.User, policy management.ResolvedAuth, oidcRevision int, credentials management.SessionCredentials) error {
	const lifetime = 12 * time.Hour
	token, err := app.Management.NewSessionForPolicy(r.Context(), u, "web", lifetime, policy, oidcRevision, credentials)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: "platform_session", Value: token, Path: "/", HttpOnly: true, Secure: app.SecureCookies || r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: int(lifetime.Seconds())})
	audit.UpdateRequest(r.Context(), "", u.ID)
	return nil
}
func platformError(w http.ResponseWriter, e error) {
	code := 400
	if errors.Is(e, management.ErrDenied) {
		code = 403
	}
	if errors.Is(e, management.ErrUsernameConflict) {
		code = http.StatusConflict
	}
	writeJSON(w, code, map[string]string{"error": e.Error()})
}
func newDatabase() *catalog.Database { return &catalog.Database{} }
