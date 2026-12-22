package browseraccount

import (
	"encoding/json"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestDirectoryBindings(t *testing.T) {
	h, err := bcrypt.GenerateFromPassword([]byte("fixture-account-only"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	other, err := bcrypt.GenerateFromPassword([]byte("distinct-fixture-account"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	m := Membership{GameID: "universe-" + strings.Repeat("a", 64), Player: 2, Race: "Testers", Governor: 1, CredentialRevision: strings.Repeat("b", 64)}
	a := Account{ID: "first", Username: "one", Verifier: string(h), Memberships: []Membership{m}}
	b := Account{ID: "second", Username: "two", Verifier: string(other), Memberships: []Membership{}}
	decode := func(accounts ...Account) (*Directory, error) {
		raw, e := json.Marshal(map[string]any{"version": 1, "accounts": accounts})
		if e != nil {
			t.Fatal(e)
		}
		return Decode(raw)
	}
	d, err := decode(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if id, member := d.Verify("two", "distinct-fixture-account"); id != "second" || member {
		t.Fatal("independent account denied")
	}
	for _, name := range []string{"two", "missing"} {
		if id, _ := d.Verify(name, "fixture-account-only"); id != "" {
			t.Fatal("wrong password accepted")
		}
	}
	if _, ok := d.Membership("second", m.GameID); ok {
		t.Fatal("account acquired membership")
	}
	rotated := b
	rotated.Verifier = a.Verifier
	after, err := decode(rotated)
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := after.Verify("two", "distinct-fixture-account"); id != "" {
		t.Fatal("rotated password still works")
	}
	if id, _ := after.Verify("two", "fixture-account-only"); id != "second" {
		t.Fatal("rotated account lost its independent identity")
	}
	for _, tc := range []struct {
		name   string
		change func(*Account)
	}{
		{"duplicate-id", func(x *Account) { x.ID = a.ID }},
		{"duplicate-name", func(x *Account) { x.Username = a.Username }},
		{"duplicate-verifier", func(x *Account) { x.Verifier = a.Verifier }},
		{"duplicate-governor", func(x *Account) { x.Memberships = []Membership{m} }},
		{"same-world-twice", func(x *Account) { n := m; n.Player = 3; x.Memberships = []Membership{n, n} }},
		{"reserved-player", func(x *Account) { n := m; n.Player = 1; x.Memberships = []Membership{n} }},
		{"invalid-world", func(x *Account) { n := m; n.GameID = "dev"; x.Memberships = []Membership{n} }},
		{"invalid-revision", func(x *Account) { n := m; n.CredentialRevision = ""; x.Memberships = []Membership{n} }},
		{"plaintext", func(x *Account) { x.Verifier = "plaintext" }},
		{"expensive-hash", func(x *Account) { x.Verifier = strings.Replace(x.Verifier, "$10$", "$31$", 1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := b
			tc.change(&x)
			if _, err := decode(a, x); err == nil {
				t.Fatal("accepted invalid directory")
			}
		})
	}
	for _, raw := range []string{`{"version":1,"accounts":[],"password":"invalid"}`, `{"version":1,"version":1,"accounts":[]}`} {
		if _, e := Decode([]byte(raw)); e == nil {
			t.Fatal("accepted ambiguous file")
		}
	}
}
