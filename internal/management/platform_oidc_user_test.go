package management

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func TestOIDCUserPersistsAcrossLogins(t *testing.T) {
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
			if err != nil || u.Source != "oidc" {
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
	if _, err := s.ResolveOIDCUser(ctx, cfg, identity); !errors.Is(err, ErrUsernameConflict) {
		t.Fatalf("same username linked to a second subject: %v", err)
	}
	old := cfg
	cfg.Issuer = "https://other.example"
	save()
	if _, err := s.ResolveOIDCUser(ctx, old, oidcIdentity{issuer: old.Issuer, subject: "new", username: "new"}); !errors.Is(err, ErrDenied) {
		t.Fatalf("stale config allowed provisioning: %v", err)
	}
	identity.issuer, identity.subject = cfg.Issuer, "subject-1"
	if _, err := s.ResolveOIDCUser(ctx, cfg, identity); !errors.Is(err, ErrUsernameConflict) {
		t.Fatalf("second issuer reused account: %v", err)
	}
}
func TestOIDCAccountDirectoryUpgrade(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "management.sqlite")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	local, err := s.CreateUser(ctx, "local", "Local", "local-password")
	if err != nil {
		t.Fatal(err)
	}
	imported, err := s.CreateUser(ctx, "imported", "Imported", "unused-password")
	if err != nil {
		t.Fatal(err)
	}
	cfg := PlatformOIDCConfig{Enabled: true, AutoCreateUsers: true, Issuer: "https://id.example", ClientID: "console"}
	if err = s.SavePlatformOIDC(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = s.PlatformOIDC(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec("INSERT INTO PLATFORM_OIDC_IDENTITY VALUES(?,?,?,0),(?,?,?,1)", cfg.Issuer, "old-local", local.ID, cfg.Issuer, "old-oidc", imported.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Exec("DELETE FROM SCHEMA_VERSION WHERE VERSION_=5")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	oldOIDC, err := s.ResolveOIDCUser(ctx, cfg, oidcIdentity{issuer: cfg.Issuer, subject: "old-oidc", username: imported.Username})
	if err != nil || oldOIDC.ID != imported.ID || oldOIDC.Source != "oidc" {
		t.Fatalf("old OIDC account: %+v %v", oldOIDC, err)
	}
	if _, err = s.Authenticate(ctx, imported.Username, "unused-password"); err == nil {
		t.Fatal("OIDC account accepted legacy password")
	}
	if _, err = s.ResolveOIDCUser(ctx, cfg, oidcIdentity{issuer: cfg.Issuer, subject: "old-local", username: local.Username}); !errors.Is(err, ErrUsernameConflict) {
		t.Fatalf("legacy local account claimed: %v", err)
	}
	if _, err = s.Authenticate(ctx, local.Username, "local-password"); err != nil {
		t.Fatal(err)
	}
}
func TestLocalAndOIDCCannotCreateSameUsernameConcurrently(t *testing.T) {
	ctx := t.Context()
	s, err := Open(filepath.Join(t.TempDir(), "management.sqlite"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := PlatformOIDCConfig{Enabled: true, AutoCreateUsers: true, Issuer: "https://id.example", ClientID: "app"}
	if err = s.SavePlatformOIDC(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = s.PlatformOIDC(ctx)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	go func() {
		_, err := s.ResolveOIDCUser(ctx, cfg, oidcIdentity{issuer: cfg.Issuer, subject: "unique-sub", username: "same"})
		results <- err
	}()
	go func() { _, err := s.CreateUser(ctx, "same", "Local", "sample-password"); results <- err }()
	successes, conflicts := 0, 0
	for range 2 {
		switch e := <-results; {
		case e == nil:
			successes++
		case errors.Is(e, ErrUsernameConflict):
			conflicts++
		default:
			t.Fatal(e)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes %d conflicts %d", successes, conflicts)
	}
}
