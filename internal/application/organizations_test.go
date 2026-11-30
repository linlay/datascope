package application

import (
	"errors"
	"testing"

	"datascope-server/internal/catalog"
	"datascope-server/internal/management"
	"datascope-server/internal/store"
)

func TestSelfServiceNetworkRegistration(t *testing.T) {
	// An obsolete deployment setting must not restrict a member's server selection.
	t.Setenv("DATASCOPE_REGISTRATION_ENDPOINTS", "previous.example:3306")
	for _, tc := range []struct {
		name       string
		connection *store.Connection
		denied     bool
	}{
		{"new hostname and custom port", &store.Connection{Host: "new.internal", Port: 15432}, false},
		{"IPv6 and default port", &store.Connection{Host: "2001:db8::2"}, false},
		{"missing connection", nil, true},
		{"server environment credential", &store.Connection{Host: "new.internal", PasswordEnv: "PRIVATE_PASSWORD"}, true},
		{"stored credential reference", &store.Connection{Host: "new.internal", CredentialID: "other-source"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := Input{Database: &catalog.Database{Name: "Research", Driver: "postgresql", Connection: tc.connection}}
			err := (&Service{}).selfServiceInput(&in)
			if tc.denied {
				if !errors.Is(err, management.ErrDenied) {
					t.Fatalf("expected permission denial, got %v", err)
				}
				return
			}
			if err != nil || in.Database.Connection != tc.connection {
				t.Fatalf("member connection was rejected or replaced: %v", err)
			}
		})
	}
}
