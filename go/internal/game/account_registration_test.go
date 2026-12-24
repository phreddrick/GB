package game

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/phreddrick/GB/go/internal/browseraccount"
)

func TestRegistrationPlacementReplay(t *testing.T) {
	for _, named := range []bool{false, true} {
		name := "private-admin"
		if named {
			name = "named-reviewer"
		}
		t.Run(name, func(t *testing.T) { checkRegistrationPlacementReplay(t, named) })
	}
}

func checkRegistrationPlacementReplay(t *testing.T, named bool) {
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
	// Exercise the same actor recovery path with a specifically granted OIDC
	// account. The private operator may also finish a previously admitted job.
	if named {
		x := browseraccount.External{Issuer: "https://issuer.invalid", Subject: "reviewer-fixture"}
		targetOnly := browseraccount.Target{Intent: "account"}
		aid, e := a.SubmitExternal("reviewer", targetOnly, x)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = a.Decide(browseraccount.Decision{ID: aid, Username: "reviewer", Action: "approve", Target: targetOnly, External: &x}, nil); e != nil {
			t.Fatal(e)
		}
		change := browseraccount.ApproverChange{Account: aid, External: x, Enabled: true}
		if e = a.SetApprover(change); e != nil {
			t.Fatal(e)
		}
		generation, e := a.ApproverGeneration(aid, x)
		if e != nil {
			t.Fatal(e)
		}
		proof := browseraccount.ApproverProof{Account: aid, Generation: generation}
		dec.Approver = &proof
		change.Enabled = false
		if e = a.SetApprover(change); e != nil {
			t.Fatal(e)
		}
		for _, action := range []string{"approve", "reject"} {
			denied := dec
			denied.Action = action
			if _, e = f.state.DecideRegistration(context.Background(), denied); e == nil {
				t.Fatal("actor accepted revoked grant")
			}
		}
		change.Enabled = true
		if e = a.SetApprover(change); e != nil {
			t.Fatal(e)
		}
		proof.Generation, e = a.ApproverGeneration(aid, x)
		if e != nil {
			t.Fatal(e)
		}

	}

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
	originalProof := dec.Approver
	revoke := func() error {
		return a.SetApprover(browseraccount.ApproverChange{Account: originalProof.Account, External: browseraccount.External{Issuer: "https://issuer.invalid", Subject: "reviewer-fixture"}, Enabled: false})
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
	if named {
		// The world committed. Revoke in the existing after-commit seam before
		// membership publication. The admitted operation must still finish once.
		f.store.SetMetaFault(func(op string) error {
			if op == "enrollment.after-commit" {
				return revoke()
			}
			return nil
		})
	}
	if _, e = f.state.DecideRegistration(context.Background(), dec); e != nil {
		t.Fatal(e)
	}
	f.store.SetMetaFault(nil)
	if named && a.Allows(*originalProof) {
		t.Fatal("after-commit revocation did not execute")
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
	if named {
		// The older account snapshot also restored the old grant. Fence it again.
		if e = revoke(); e != nil {
			t.Fatal(e)
		}
		if _, e = f.state.DecideRegistration(context.Background(), dec); e == nil {
			t.Fatal("revoked admission after restart")
		}
		dec.Approver = nil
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
	receipt, e := a.RegistrationReceipt(id, world)
	expectedActor := ""
	if named {
		expectedActor = "account:" + originalProof.Account
		if receipt.ApprovalGrant != originalProof.Generation {
			t.Fatal("lost grant reference on recovery")
		}
	}
	if e != nil || receipt.State != "placed" || receipt.ID != dec.ID || receipt.ApprovedBy != expectedActor || receipt.DeclinedBy != "" {
		t.Fatal("replayed placement lost its deciding principal", e)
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
