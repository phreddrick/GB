package browseraccount

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestDurableRequestDecisions(t *testing.T) {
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
	world := "universe-" + strings.Repeat("a", 64)
	claim := Target{Intent: "link", GameID: world, Player: 2, Race: "Testers", Governor: 1}
	member := &Membership{GameID: world, Player: 2, Race: "Testers", Governor: 1, GovernorName: "Deputy", CredentialRevision: strings.Repeat("b", 64)}
	const password = "test-password-only"
	receipts := map[string]string{}
	for user, target := range map[string]Target{"mapped": claim, "collision": claim, "refused": {Intent: "account"}, "designer": {Intent: "new-race", GameID: world}} {
		receipt, e := s.Submit(user, password, target)
		receipts[user] = receipt
		if e != nil {
			t.Fatal(e)
		}
	}
	if receipt, e := s.Submit("mapped", "different-test-password", Target{Intent: "account"}); e != nil || receipt == receipts["mapped"] {
		t.Fatal("duplicate disclosed the incumbent receipt", e)
	}
	if id, _ := s.Directory().Verify("mapped", password); id != "" {
		t.Fatal("pending account authenticated")
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	rows, e := s.List("")
	if e != nil || len(rows) != 4 {
		t.Fatal("pending inventory", len(rows), e)
	}
	decisions := map[string]Decision{}
	for _, r := range rows {
		if r.ID != receipts[r.Username] {
			t.Fatal("receipt mismatch")
		}
		decisions[r.Username] = Decision{ID: r.ID, Username: r.Username, Action: "approve", Target: r.Target}
	}
	d := decisions["mapped"]
	d.Binding = member
	stale := *member
	stale.GovernorName = "Replacement"
	if _, e := s.Decide(d, &stale); !errors.Is(e, ErrConflict) {
		t.Fatal("stale authority accepted", e)
	}
	altered := d
	altered.Target = Target{Intent: "account"}
	if _, e := s.Decide(altered, nil); !errors.Is(e, ErrConflict) {
		t.Fatal("altered target accepted", e)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := s.Decide(d, member)
			if e != nil || r.State != "approved" {
				t.Error("decision replay", e)
			}
		}()
	}
	wg.Wait()
	conflict := decisions["collision"]
	conflict.Binding = member
	if _, e = s.Decide(conflict, member); !errors.Is(e, ErrConflict) {
		t.Fatal("duplicate placement", e)
	}
	denied := decisions["refused"]
	denied.Action = "reject"
	if _, e = s.Decide(denied, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Decide(decisions["refused"], nil); !errors.Is(e, ErrConflict) {
		t.Fatal("reversed rejection", e)
	}
	if _, e = s.Decide(decisions["designer"], nil); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	defer func() { _ = s.Close() }()
	if id, m := s.Directory().Verify("designer", password); id == "" || m {
		t.Fatal("new race request issued a grant or lost account")
	}
	if id, _ := s.Directory().Verify("refused", password); id != "" {
		t.Fatal("rejected account authenticated")
	}
	id, ok := s.Directory().Verify("mapped", password)
	if !ok || id != d.ID {
		t.Fatal("wrong mapped identity")
	}
	if m, ok := s.Directory().Membership(id, world); !ok || m != *member {
		t.Fatal("wrong governor")
	}
	if _, ok := s.Directory().Membership(id, "universe-"+strings.Repeat("c", 64)); ok {
		t.Fatal("cross-world mapping")
	}
	if id, _ := s.Directory().Verify("mapped", "different-test-password"); id != "" {
		t.Fatal("duplicate request replaced verifier")
	}
	r, e := s.Review(d)
	if e != nil || r.Operator != "private-admin" || r.Decided == nil || !sameBinding(r.Binding, member) {
		t.Fatal("audit/replay lost", e)
	}
}

func TestExplicitGovernorZero(t *testing.T) {
	world := "universe-" + strings.Repeat("0", 64)
	claim := Target{Intent: "link", GameID: world, Player: 2, Race: "Testers"}
	raw, e := json.Marshal(claim)
	if e != nil {
		t.Fatal(e)
	}
	var restored Target
	if e = json.Unmarshal(raw, &restored); e != nil || restored != claim {
		t.Fatal("explicit leader roundtrip", e)
	}
	without := strings.Replace(string(raw), ",\"governor\":0", "", 1)
	if without == string(raw) || json.Unmarshal([]byte(without), &restored) == nil {
		t.Fatal("omitted governor selects leader")
	}
}

func TestStoreRejectsUnprotectedOrUnapprovedRecords(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "private")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "accounts")
	if e := os.WriteFile(path, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if s, e := OpenStore(path); e == nil {
		_ = s.Close()
		t.Fatal("repurposed an existing empty file")
	}
	linked := filepath.Join(dir, "link")
	if e := os.Symlink(path, linked); e != nil {
		t.Fatal(e)
	}
	if s, e := OpenStore(linked); e == nil {
		_ = s.Close()
		t.Fatal("symlink accepted")
	}
	path = filepath.Join(dir, "authority.db")
	s, e := OpenStore(path)
	if e != nil {
		t.Fatal(e)
	}
	target := Target{Intent: "account"}
	id, e := s.Submit("user", "unpublished-test-password", target)
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.Decide(Decision{ID: id, Username: "user", Target: target, Action: "approve"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket([]byte("requests-v1")).Delete([]byte(id)) }); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if reopened, e := OpenStore(path); e == nil {
		_ = reopened.Close()
		t.Fatal("accepted account without approved decision")
	}
}
