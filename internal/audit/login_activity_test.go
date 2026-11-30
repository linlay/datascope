package audit

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestDashboardLoginActivity(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	end := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()
	put := func(offset time.Duration, status string, actor int64) {
		t.Helper()
		err := s.Put(ctx, Event{Metadata: Metadata{ActorID: actor, Tool: "oidc"}, Status: status, StartedAt: end.Add(offset).Format(time.RFC3339Nano), Kind: "auth.login"})
		if err != nil {
			t.Fatal(err)
		}
	}
	put(-24*time.Hour, "success", 1)
	put(-7*time.Minute, "failed", 0)
	put(-6*time.Minute, "success", 1)
	put(-5*time.Minute, "failed", 0)
	put(-time.Second, "failed", 0)
	put(0, "success", 2)
	a, err := s.LoginActivity(ctx, end.Add(-24*time.Hour), end, time.Hour, 24)
	if err != nil || a.Users != 1 || a.Success != 2 || a.Failed != 3 || a.Trend[0] != 1 || a.Trend[23] != 4 || a.OIDCFailures != 2 {
		t.Fatalf("%+v err=%v", a, err)
	}
}
