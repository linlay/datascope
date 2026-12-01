package management

import "testing"

func TestOneIDPublishedAddressCompatibility(t *testing.T) {
	p := ResolvedAuth{Policy: AuthPolicy{Mode: "ONEID"}, Provider: AuthProvider{Type: "ONEID", ID: "test", Name: "First", Issuer: "https://id.example", Audience: "desktop", JWKSURL: "https://id.example/keys"}}
	old := p.providerSpaceProfile("first")
	shared := p.SpaceProfile("first")
	if !p.MatchesSpacePublication("first", old, old) || !p.MatchesSpacePublication("first", old, shared) {
		t.Fatal("previous publication must serve its saved and shared addresses")
	}
	second := p
	second.Provider.Name = "Second"
	second.Provider.ID = "another"
	second.Provider.SubjectClaim = "sub"
	second.Provider.BusinessIDClaim = "employee_id"
	if second.SpaceProfile("second") != shared || second.MatchesSpacePublication("second", second.providerSpaceProfile("second"), old) {
		t.Fatal("shared address or legacy isolation incorrect")
	}
	for _, change := range []func(*AuthProvider){
		func(p *AuthProvider) { p.Issuer += "/other" }, func(p *AuthProvider) { p.Audience = "mobile" }, func(p *AuthProvider) { p.JWKSURL += "/other" },
		func(p *AuthProvider) { p.PublicKeyPEM = "different key" }, func(p *AuthProvider) { p.SubjectClaim = "uid" }, func(p *AuthProvider) { p.UsernameClaim = "login" }, func(p *AuthProvider) { p.BusinessIDClaim = "staff" },
	} {
		changed := p
		change(&changed.Provider)
		if changed.SpaceProfile("first") == shared || changed.MatchesSpacePublication("first", old, old) || changed.MatchesSpacePublication("first", shared, shared) {
			t.Fatal("different trust or identity configuration accepted")
		}
	}
}
