package game

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/browseraccount"
	gbnet "github.com/phreddrick/GB/go/internal/net"
	"golang.org/x/crypto/bcrypt"
)

func TestBrowserAccountCurrentAuthority(t *testing.T) {
	f := newEnrollmentActor(t)
	enrollActor(t, f, actorEnrollmentRequest("operator"))
	enrollActor(t, f, actorEnrollmentRequest("account-2"))
	s := f.state
	hash, err := bcrypt.GenerateFromPassword([]byte("independent-test-password"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	var manifest []byte
	onEnrollmentActor(t, f, func() {
		r := s.races[1]
		r.Governors = 1
		r.Governor[1] = r.Governor[0]
		s.accountWorld = s.status.universe.GameID()
		m := browseraccount.Membership{GameID: s.accountWorld, Player: 2, Race: r.Name, Governor: 1, GovernorName: r.Governor[1].Name, CredentialRevision: authRevision(r, 1, true)}
		manifest, err = json.Marshal(map[string]any{"version": 1, "accounts": []browseraccount.Account{{ID: "stable", Username: "user", Verifier: string(hash), Memberships: []browseraccount.Membership{m}}}})
		if err == nil {
			s.browserAccounts, err = browseraccount.Decode(manifest)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	auth, err := s.BrowserMembership(ctx, "stable")
	if err != nil || !auth.OK || auth.PlayerNum != 2 || auth.Governor != 1 {
		t.Fatalf("missing mapped deputy, %v", err)
	}
	ident := gbnet.Identity{PlayerNum: 2, Governor: 1, Revision: auth.Revision, ExpiresAt: s.now().Add(time.Hour).Unix()}
	if ok, e := s.ValidateSession(ctx, ident); e != nil || !ok {
		t.Fatal("valid mapped session denied", e)
	}
	for _, change := range []string{"world", "missing", "dissolved", "inactive", "god", "guest", "rename", "replace-governor", "password", "slot"} {
		t.Run(change, func(t *testing.T) {
			var restore func()
			onEnrollmentActor(t, f, func() {
				r := s.races[1]
				old := *r
				world := s.accountWorld
				restore = func() { *r = old; s.races[1] = r; s.accountWorld = world }
				switch change {
				case "world":
					replacement := *s.status.universe
					replacement.InitializedAt = replacement.InitializedAt.Add(time.Second)
					s.accountWorld = replacement.GameID()
				case "missing":
					s.races[1] = nil
				case "dissolved":
					r.Dissolved = true
				case "inactive":
					r.Governor[1].Active = false
				case "god":
					r.God = true
				case "guest":
					r.Guest = true
				case "rename":
					r.Name += " II"
				case "replace-governor":
					r.Governor[1].Name += " II"
				case "password":
					r.Governor[1].Password += "changed"
				case "slot":
					r.PlayerNum = 3
				}
			})
			defer onEnrollmentActor(t, f, restore)
			if grant, e := s.BrowserMembership(ctx, "stable"); e != nil || grant.OK {
				t.Error("stale binding granted", e)
			}
			if ok, e := s.ValidateSession(ctx, ident); e != nil || ok {
				t.Error("stale gameplay session accepted", e)
			}
		})
	}
	// A valid account grant does not change maintenance command admission.
	if err := s.Quiesce(ctx); err != nil {
		t.Fatal(err)
	}
	refusal := &recordingResponder{}
	if err := s.HandleCommand(ctx, ident.PlayerNum, ident.Governor, "toggle autoload", refusal); err != nil || !strings.Contains(refusal.text(), "paused") {
		t.Fatalf("maintenance refusal missing, %v", err)
	}
	onEnrollmentActor(t, f, func() { s.browserAccounts = nil })
	if ok, e := s.ValidateSession(ctx, ident); e != nil || ok {
		t.Fatal("removed account retained a session", e)
	}
	// Restart with an unchanged file also expires previous account gameplay grants.
	onEnrollmentActor(t, f, func() { s.browserAccounts, err = browseraccount.Decode(manifest) })
	if err != nil {
		t.Fatal(err)
	}
	if ok, e := s.ValidateSession(ctx, ident); e != nil || ok {
		t.Fatal("old process epoch accepted", e)
	}
}
