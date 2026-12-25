package browseraccount

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/wirejson"
	bolt "go.etcd.io/bbolt"
)

func TestReviewerFormatAndRebind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "accounts.db")
	open := func() *Store {
		s, e := OpenStore(path)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	defer func() { _ = s.Close() }()
	format := func(want string) {
		t.Helper()
		if e := s.db.View(func(tx *bolt.Tx) error {
			if string(tx.Bucket([]byte("schema")).Get([]byte("format"))) != want {
				return ErrConflict
			}
			return nil
		}); e != nil {
			t.Fatal("format", want, e)
		}
	}
	format(formatV1)
	only := Target{Intent: "account"}
	old := External{"https://old.invalid", "original"}
	newX := External{"https://new.invalid", "replacement"}
	id, e := s.SubmitExternal("original", only, old)
	if e != nil {
		t.Fatal(e)
	}
	c := ApproverChange{id, old, true}
	if s.SetApprover(c) == nil {
		t.Fatal("pending migrated")
	}
	format(formatV1)
	if _, e = s.Decide(Decision{ID: id, Username: "original", External: &old, Target: only, Action: "approve"}, nil); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	format(formatV1)
	if e = s.SetApprover(c); e != nil {
		t.Fatal(e)
	}
	format(formatV2)
	grant, e := s.GrantEvent(id, "")
	if e != nil || grant.Action != "grant" || grant.Operator != "private-admin" {
		t.Fatal("grant event", e)
	}
	in := Rebind{Account: id, Previous: old, Replacement: newX, Revocation: grant.Generation, Receipt: "missing"}
	if s.RebindRevoked(in) == nil {
		t.Fatal("active grant rebound")
	}
	c.Enabled = false
	if e = s.SetApprover(c); e != nil {
		t.Fatal(e)
	}
	revoke, e := s.GrantEvent(id, "")
	if e != nil || revoke.Previous != grant.Generation {
		t.Fatal("revocation event", e)
	}
	in.Revocation = revoke.Generation
	if s.RebindRevoked(in) == nil {
		t.Fatal("rebound without verified proof")
	}
	in.Receipt, e = s.SubmitExternal("new-proof", only, newX)
	if e != nil {
		t.Fatal(e)
	}
	for _, bad := range []Rebind{
		{id, grant.Generation, old, newX, in.Receipt}, {id, revoke.Generation, old, External{newX.Issuer, "wrong"}, in.Receipt}, {id, revoke.Generation, newX, old, in.Receipt},
	} {
		if s.RebindRevoked(bad) == nil {
			t.Fatal("mismatched evidence")
		}
	}
	// The replacement callback must be recent and must follow this revocation.
	for _, at := range []time.Time{revoke.Changed.Add(-time.Second), time.Now().Add(-16 * time.Minute), time.Now().Add(time.Minute)} {
		abort := errors.New("discard synthetic callback timestamp")
		err := s.db.Update(func(tx *bolt.Tx) error {
			links := tx.Bucket(externalIDs)
			key := "account:" + in.Receipt
			var proof linkRecord
			if err := wirejson.Decode(links.Get([]byte(key)), &proof); err != nil {
				return err
			}
			proof.Verified = at
			if err := saveJSON(links, key, proof); err != nil {
				return err
			}
			if !errors.Is(rebind(tx, in), ErrConflict) {
				t.Fatal("invalid callback time accepted")
			}
			return abort
		})
		if !errors.Is(err, abort) {
			t.Fatal(err)
		}
	}
	// Inject an error just before commit. All link, request and history changes
	// made earlier in the transaction must roll back.
	if e = s.db.Update(func(tx *bolt.Tx) error {
		if err := rebind(tx, in); err != nil {
			t.Fatalf("fixture did not reach commit boundary: %v", err)
		}
		return errors.New("fixture abort before commit")
	}); e == nil {
		t.Fatal("unexpected commit")
	}
	if actual, _ := s.ExternalAccount(old); actual != id {
		t.Fatal("old identity lost on abort")
	}
	if actual, _ := s.ExternalAccount(newX); actual != "" {
		t.Fatal("pending proof authorized")
	}
	if tip, _ := s.GrantEvent(id, ""); tip.Generation != revoke.Generation {
		t.Fatal("phantom history")
	}
	if e = s.RebindRevoked(in); e != nil {
		t.Fatal(e)
	}
	if s.RebindRevoked(in) == nil {
		t.Fatal("proof replayed")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	format(formatV2)
	tip, e := s.GrantEvent(id, "")
	if e != nil || tip.Action != "rebind" || tip.Previous != revoke.Generation || tip.Receipt != in.Receipt || tip.External != newX {
		t.Fatal("rebind audit", e)
	}
	if id2, member := s.ExternalAccount(newX); id2 != id || member {
		t.Fatal("wrong replacement authority")
	}
	if _, e = s.BindingVersion(id, &old); e == nil {
		t.Fatal("old identity can still issue sessions")
	}
	if g, _ := s.ApproverGeneration(id, newX); g != "" {
		t.Fatal("grant transferred")
	}
	if e = s.SetApprover(ApproverChange{id, newX, true}); e != nil {
		t.Fatal(e)
	}
	if s.Allows(ApproverProof{id, grant.Generation}) {
		t.Fatal("old grant restored")
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	// Corrupt/incomplete metadata must stop startup without repair.
	db, e := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Update(func(tx *bolt.Tx) error { return tx.DeleteBucket(grantEvents) }); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	if opened, e := OpenStore(path); e == nil {
		_ = opened.Close()
		t.Fatal("missing v2 history accepted")
	}
}
