package browseraccount

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExternalRequestAndLinkAuthority(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	s, e := OpenStore(filepath.Join(dir, "accounts.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = s.Close() }()
	x := External{"https://issuer.invalid", "same-subject"}
	target := Target{Intent: "account"}
	id, e := s.SubmitExternal("requested", target, x)
	if e != nil {
		t.Fatal(e)
	}
	if got, _ := s.ExternalAccount(x); got != "" {
		t.Fatal("pending authenticated")
	}
	d := Decision{ID: id, Username: "requested", Target: target, Action: "reject"}
	if _, e = s.Decide(d, nil); !errors.Is(e, ErrConflict) {
		t.Fatal("operator omitted subject")
	}
	d.External = &x
	if _, e = s.Decide(d, nil); e != nil {
		t.Fatal(e)
	}
	if got, _ := s.ExternalAccount(x); got != "" {
		t.Fatal("rejection authenticated")
	}
	id, e = s.SubmitExternal("second", target, x)
	if e != nil {
		t.Fatal(e)
	}
	d = Decision{ID: id, Username: "second", Target: target, Action: "approve", External: &x}
	if _, e = s.Decide(d, nil); e != nil {
		t.Fatal(e)
	}
	if got, member := s.ExternalAccount(x); got != id || member {
		t.Fatal("bad external-only grant")
	}
	local, e := s.Submit("local", "disposable-password", target)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.LinkAuthenticated(local, x); !errors.Is(e, ErrConflict) {
		t.Fatal("linked pending local user")
	}
	if _, e = s.Decide(Decision{ID: local, Username: "local", Target: target, Action: "approve"}, nil); e != nil {
		t.Fatal(e)
	}
	if e = s.LinkAuthenticated(local, x); !errors.Is(e, ErrConflict) {
		t.Fatal("reassigned existing subject")
	}
	different := External{"https://different.invalid", x.Subject}
	if got, _ := s.ExternalAccount(different); got != "" {
		t.Fatal("issuer collision")
	}
	if e = s.LinkAuthenticated(local, different); e != nil {
		t.Fatal(e)
	}
	if e = s.LinkAuthenticated(local, External{different.Issuer, "replacement"}); !errors.Is(e, ErrConflict) {
		t.Fatal("silently replaced link")
	}
}
