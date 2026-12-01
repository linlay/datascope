package mcpserver

import (
	"net/http"
	"slices"
	"sort"
	"strings"

	"datascope-server/internal/catalog"
	"datascope-server/internal/guard"
	"datascope-server/internal/management"
)

// A profile pins credential validation to one provider configuration. Never
// forward a submitted credential to other providers in the organization.
func serveSpaceProfile(w http.ResponseWriter, r *http.Request, c *catalog.Catalog, opts Options, suffix, base, issuer string) {
	w.Header().Set("Cache-Control", "private, no-store")
	org, key, ok := strings.Cut(suffix, "/auth/")
	if !ok || org == "" || strings.Contains(org, "/") || len(key) != 64 {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	published, err := c.Management.SpaceAuthSources(ctx, org)
	if err != nil {
		http.Error(w, "无法读取空间配置", 500)
		return
	}
	ids := []string{}
	policies := map[string]management.ResolvedAuth{}
	for id, saved := range published {
		if saved != key {
			continue
		}
		d, e := c.GetContext(ctx, id)
		if e != nil || !d.MCPEnabled {
			continue
		}
		p, e := c.Management.ResolveAuth(ctx, "DATABASE", id)
		if e != nil || p.SpaceProfile(id) != key {
			continue
		}
		ids = append(ids, id)
		policies[id] = p
	}
	if len(ids) == 0 {
		http.NotFound(w, r)
		return
	}
	sort.Strings(ids)
	anchor, err := c.GetContext(ctx, ids[0])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	p := policies[anchor.ID]
	resource := strings.TrimRight(base, "/") + "/spaces/" + suffix
	if p.Provider.Type == "DEMO_OAUTH" {
		p.Provider.Issuer = anchor.AuthorizationIssuer(issuer)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := guard.Business(r.Context())
		if !ok {
			http.Error(w, "身份认证失败", 401)
			return
		}
		grants := []management.BusinessAccount{}
		for _, id := range ids {
			policy := policies[id].Policy
			a := identity
			a.DatabaseID = id
			a.Permissions = policy.Permissions
			if policy.Mode == "TOKEN" || policy.Mode == "NONE" {
				a.BusinessUserID = policy.BusinessUserID
			} else {
				grant, e := c.Management.BusinessAccount(ctx, id, identity.Username)
				if e != nil || !grant.Active || grant.BusinessUserID != identity.BusinessUserID {
					continue
				}
				a = grant
				// Built-in account policies historically leave the capability list
				// empty and delegate authorization to the live source grant.
				if !policies[id].Local() || len(policy.Permissions) > 0 {
					a.Permissions = slices.DeleteFunc(slices.Clone(grant.Permissions), func(s string) bool { return !slices.Contains(policy.Permissions, s) })
				}
			}
			grants = append(grants, a)
		}
		serveSpaceAccounts(w, r, c, opts, grants)
	})
	policyAuthentication(next, c, anchor, p, resource, issuer, r.URL.Path).ServeHTTP(w, r)
}
