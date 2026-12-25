package browseraccount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestNamedApproverAuthorityAndReopen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "accounts")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	open := func() *Store {
		s, e := OpenStore(filepath.Join(dir, "accounts.db"))
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	defer func() { _ = s.Close() }()
	x := External{"https://issuer.invalid", "opaque-subject"}
	target := Target{Intent: "account"}
	id, e := s.SubmitExternal("fixture", target, x)
	if e != nil {
		t.Fatal(e)
	}
	c := ApproverChange{id, x, true}
	if s.SetApprover(c) == nil {
		t.Fatal("pending principal")
	}
	if _, e = s.Decide(Decision{ID: id, Username: "fixture", Target: target, Action: "approve", External: &x}, nil); e != nil {
		t.Fatal(e)
	}
	for _, wrong := range []External{{"https://other.invalid", x.Subject}, {x.Issuer, "other"}} {
		if s.SetApprover(ApproverChange{id, wrong, true}) == nil {
			t.Fatal("wrong external identity")
		}
	}
	if e = s.SetApprover(c); e != nil {
		t.Fatal(e)
	}
	generation := func(ext External) string {
		t.Helper()
		g, e := s.ApproverGeneration(id, ext)
		if e != nil {
			t.Fatal(e)
		}
		return g
	}
	proof := ApproverProof{id, generation(x)}
	if !s.Allows(proof) || generation(External{x.Issuer, "other"}) != "" || generation(External{"https://other.invalid", x.Subject}) != "" {
		t.Fatal("issuer/subject binding")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	if !s.Allows(proof) {
		t.Fatal("lost grant on reopen")
	}
	world := "universe-" + strings.Repeat("a", 64)
	target = Target{Intent: "link", GameID: world, Player: 2, Race: "Existing", Governor: 0}
	memberX := External{x.Issuer, "member-subject"}
	mid, e := s.SubmitExternal("member", target, memberX)
	if e != nil {
		t.Fatal(e)
	}
	member := Membership{GameID: world, Player: 2, Race: "Existing", Governor: 0, GovernorName: "Leader", CredentialRevision: strings.Repeat("b", 64)}
	d := Decision{ID: mid, Username: "member", Target: target, Action: "approve", Binding: &member, External: &memberX, Approver: &proof}
	c.Enabled = false
	if e = s.SetApprover(c); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Decide(d, &member); e == nil {
		t.Fatal("revoked between preview and commit")
	}
	c.Enabled = true
	if e = s.SetApprover(c); e != nil {
		t.Fatal(e)
	}
	if s.Allows(proof) {
		t.Fatal("regrant revived old session")
	}
	proof.Generation = generation(x)
	operator := d
	operator.Approver = nil
	stale := member
	stale.GovernorName = "Changed"
	if _, e = s.Decide(operator, &stale); e == nil {
		t.Fatal("operator accepted stale actor binding")
	}
	// Race the private assignment against a named decision carrying the same
	// valid binding. Even after the operator succeeds, named replay is denied.
	start := make(chan struct{})
	namedResult := make(chan error, 1)
	go func() {
		<-start
		_, err := s.Decide(d, &member)
		namedResult <- err
	}()
	close(start)
	for i := 0; i < 2; i++ {
		r, e := s.Decide(operator, &member)
		if e != nil || r.Operator != "private-admin" || r.Grant != "" {
			t.Fatal("confirmed operator decision", e)
		}
	}
	if <-namedResult == nil {
		t.Fatal("concurrent named assignment accepted")
	}
	if _, e = s.Decide(d, &member); e == nil {
		t.Fatal("named replay of operator assignment accepted")
	}
	if s.SetApprover(ApproverChange{mid, memberX, true}) == nil || s.Allows(ApproverProof{mid, proof.Generation}) {
		t.Fatal("member got approval authority")
	}
	// A stored external link must still resolve in both directions.
	if e = s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(externalIDs).Delete(x.key()) }); e != nil {
		t.Fatal(e)
	}
	if s.Allows(proof) {
		t.Fatal("stale identity directory")
	}
}
