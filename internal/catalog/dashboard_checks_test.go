package catalog

import (
	"testing"
	"time"
)

func TestDashboardCheckSummaries(t *testing.T) {
	c := &Catalog{}
	if len(c.CheckSummaries()) != 0 {
		t.Fatal("unexpected observations before first check")
	}
	for i := 1; i <= 2; i++ {
		c.recordFailedObservation("one")
		if got := c.CheckSummaries()["one"]; got.Failures != i || got.Attempted.IsZero() {
			t.Fatalf("failure %d: %+v", i, got)
		}
	}
	c.recordDiscoveryCheck("one", time.Now(), nil)
	if got := c.CheckSummaries()["one"]; got.Failures != 0 || got.Attempted.IsZero() {
		t.Fatalf("recovery: %+v", got)
	}
}
