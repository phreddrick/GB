package game

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/phreddrick/GB/go/internal/browseraccount"
)

func TestRegistrationPlacementReplay(t *testing.T) {
	f := newEnrollmentActor(t)
	enrollActor(t, f, actorEnrollmentRequest("operator"))
	world := f.state.Status().Universe.GameID()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = root.Close() }()
	path := filepath.Join(dir, "accounts.db")
	open := func() *browseraccount.Store {
		s, e := browseraccount.OpenStore(path)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	a := open()
	bind := func() {
		onEnrollmentActor(t, f, func() { f.state.accountWorld = world; f.state.browserAccounts = a.Directory() })
	}
	bind()
	target := browseraccount.Target{Intent: "new-race", GameID: world}
	id, e := a.Submit("designer", "disposable-password", target)
	if e != nil {
		t.Fatal(e)
	}
	decision := browseraccount.Decision{ID: id, Username: "designer", Action: "approve", Target: target}
	if _, e = a.Decide(decision, nil); e != nil {
		t.Fatal(e)
	}
	in := browseraccount.DesignEdit{Game: world, Spec: actorEnrollmentRequest("designer").Spec}
	if _, e = a.EditDesign(id, in); e == nil {
		t.Fatal("closed window")
	}
	if e = a.Window(world, true); e != nil {
		t.Fatal(e)
	}
	bad := in
	bad.Submit = true
	bad.Spec.Name = ""
	if _, e = a.EditDesign(id, bad); e == nil {
		t.Fatal("invalid submission")
	}
	if _, e = a.EditDesign("another", in); e == nil {
		t.Fatal("cross-account draft")
	}
	draft, e := a.EditDesign(id, in)
	if e != nil {
		t.Fatal(e)
	}
	in.Revision = draft.Revision
	in.Submit = true
	sub, e := a.EditDesign(id, in)
	if e != nil {
		t.Fatal(e)
	}
	dec := browseraccount.RegistrationDecision{Game: world, Account: id, ID: sub.ID, Revision: sub.Revision, Action: "approve"}
	if e = a.Window(world, false); e != nil {
		t.Fatal(e)
	}
	if _, e = f.state.DecideRegistration(context.Background(), dec); e == nil {
		t.Fatal("approved closed window")
	}
	if e = a.Window(world, true); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = a.BeginPlacement(dec); e != nil {
		t.Fatal(e)
	}
	if e = a.Close(); e != nil {
		t.Fatal(e)
	}
	before, e := root.ReadFile("accounts.db")
	if e != nil {
		t.Fatal(e)
	}
	a = open()
	bind()
	if _, e = f.state.DecideRegistration(context.Background(), dec); e != nil {
		t.Fatal(e)
	}
	m, ok := a.Directory().Membership(id, world)
	if !ok || m.Player != 2 || m.Race != in.Spec.Name {
		t.Fatal("missing membership", m)
	}
	if e = a.Close(); e != nil {
		t.Fatal(e)
	}
	// Reopen the committed world with the exact account file captured before
	// placement. This is the two-file crash boundary, without a process kill.
	f.restart(t)
	if e = root.WriteFile("accounts.db", before, 0600); e != nil {
		t.Fatal(e)
	}
	a = open()
	defer func() { _ = a.Close() }()
	bind()
	if e = a.Window(world, false); e != nil {
		t.Fatal(e)
	}
	reject := dec
	reject.Action = "reject"
	if _, e = f.state.DecideRegistration(context.Background(), reject); e == nil {
		t.Fatal("rejected a committed placement")
	}
	if _, ok = a.Directory().Membership(id, world); ok {
		t.Fatal("premature member")
	}
	for i := 0; i < 2; i++ {
		if _, e = f.state.DecideRegistration(context.Background(), dec); e != nil {
			t.Fatal(e)
		}
	}
	got, ok := a.Directory().Membership(id, world)
	if !ok || got != m {
		t.Fatal("replay changed membership")
	}
	grant, e := f.state.BrowserMembership(context.Background(), id)
	if e != nil || !grant.OK || grant.PlayerNum != m.Player || grant.Governor != 0 || grant.God {
		t.Fatal("placement failed actor authorization", e)
	}
	onEnrollmentActor(t, f, func() {
		if f.state.commandPrincipal(3, 0) != nil {
			t.Errorf("unexpected races: %d", len(f.state.races))
		}
	})
	dec.Game = "different-world"
	if _, e = f.state.DecideRegistration(context.Background(), dec); e == nil {
		t.Fatal("stale world")
	}
}
