package management

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func TestOIDCUserBindingPersistsAcrossLogins(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "management.sqlite")
	open := func() *Store {
		t.Helper()
		s, err := Open(path, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	cfg := PlatformOIDCConfig{Enabled: true, AutoCreateUsers: true, Issuer: "https://id.example", ClientID: "console"}
	save := func() {
		t.Helper()
		if err := s.SavePlatformOIDC(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		var err error
		cfg, err = s.PlatformOIDC(ctx)
		if err != nil {
			t.Fatal(err)
		}
	}
	save()
	identity := oidcIdentity{issuer: cfg.Issuer, subject: "subject-1", username: "employee-1"}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			u, err := s.ResolveOIDCUser(ctx, cfg, identity)
			if err != nil || u.Source != "oidc" || !u.OIDCBound {
				t.Errorf("concurrent first sign-in: %+v, %v", u, err)
			}
		})
	}
	wg.Wait()
	s.Close()
	s = open()
	users, err := s.Users(ctx)
	if err != nil || len(users) != 1 || users[0].Name != identity.username {
		t.Fatalf("unexpected accounts after reopening: %+v, %v", users, err)
	}
	bound := users[0]
	identity.username = "renamed"
	u, err := s.ResolveOIDCUser(ctx, cfg, identity)
	if err != nil || u != bound {
		t.Fatalf("changed username claim lost the original account: %+v, %v", u, err)
	}
	identity.username, identity.subject = bound.Username, "subject-2"
	if _, err := s.ResolveOIDCUser(ctx, cfg, identity); !errors.Is(err, ErrDenied) {
		t.Fatalf("same username linked to a second subject: %v", err)
	}
	old := cfg
	cfg.Issuer = "https://other.example"
	save()
	if _, err := s.ResolveOIDCUser(ctx, old, oidcIdentity{issuer: old.Issuer, subject: "new", username: "new"}); !errors.Is(err, ErrDenied) {
		t.Fatalf("stale config allowed provisioning: %v", err)
	}
	identity.issuer, identity.subject = cfg.Issuer, "subject-1"
	if _, err := s.ResolveOIDCUser(ctx, cfg, identity); !errors.Is(err, ErrDenied) {
		t.Fatalf("second issuer reused account: %v", err)
	}
}
