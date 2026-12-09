package game

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/engine"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func TestBrowserDisplaysActorScope(t *testing.T) {
	f := newEnrollmentActor(t)
	a := enrollActor(t, f, actorEnrollmentRequest("operator")).Placement
	b := enrollActor(t, f, actorEnrollmentRequest("account-2")).Placement
	ctx := ctxT(t, 30*time.Second)
	onEnrollmentActor(t, f, func() {
		for _, star := range f.state.stars {
			if star != nil {
				star.Explored = 0
			}
		}
		first, second := f.state.stars[a.Star], f.state.stars[b.Star]
		first.Name, first.XPos, first.YPos = "North", -21.25, 17
		second.Name, second.XPos, second.YPos = "East", 82, -5.5
		first.SetExplored(a.Player)
		second.SetExplored(b.Player)
		r := f.state.races[b.Player-1]
		r.Governors = 1
		r.Governor[1] = r.Governor[0]
		r.Tech, r.Morale, r.ControlledPlanets = 43.125, -19, 7
		r.Mass, r.Metabolism, r.Fighters = 2.5, 1.5, 3
	})
	session := func(name string, governor int) gbnet.Identity {
		t.Helper()
		auth, err := f.state.AuthenticateDual(ctx, name, "fixture-r", "fixture-g", governor)
		if err != nil || !auth.OK {
			t.Fatal("fixture sign-in failed", err)
		}
		return gbnet.Identity{PlayerNum: auth.PlayerNum, Governor: governor, God: auth.God, Revision: auth.Revision, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	}
	god, delegate := session("operator species", 0), session("account-2 species", 1)
	read := func(id gbnet.Identity) []engine.KnownStar {
		t.Helper()
		v, err := f.state.UniverseView(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return v.Stars
	}
	north := engine.KnownStar{Name: "North", X: -21.25, Y: 17}
	east := engine.KnownStar{Name: "East", X: 82, Y: -5.5}
	if !reflect.DeepEqual(read(god), []engine.KnownStar{north}) || !reflect.DeepEqual(read(delegate), []engine.KnownStar{east}) {
		t.Fatal("exploration filter or coordinates differ")
	}
	onEnrollmentActor(t, f, func() { f.state.stars[a.Star].SetExplored(b.Player) })
	both := read(delegate)
	if len(both) != 2 || !slices.Contains(both, north) || !slices.Contains(both, east) {
		t.Fatal("newly explored system missing")
	}
	want := engine.RaceProfile{Player: b.Player, Name: "account-2 species", Tech: 43.125, Morale: -19, ControlledPlanets: 7, Mass: 2.5, Metabolism: 1.5, Fighters: 3}
	if got, err := f.state.RaceProfile(ctx, delegate); err != nil || got != want {
		t.Fatal("incorrect own profile", got, err)
	}
	if got, err := f.state.RaceProfile(ctx, god); err != nil || got.Player != a.Player || got.Name != "operator species" {
		t.Fatal("incorrect first profile", err)
	}
	deny := func(id gbnet.Identity, want error) {
		t.Helper()
		u, err := f.state.UniverseView(ctx, id)
		if !errors.Is(err, want) || u.Stars != nil {
			t.Fatal("universe did not fail closed", err)
		}
		p, err := f.state.RaceProfile(ctx, id)
		if !errors.Is(err, want) || p != (engine.RaceProfile{}) {
			t.Fatal("profile did not fail closed", err)
		}
	}
	onEnrollmentActor(t, f, func() { f.state.races[b.Player-1].Governor[1].Active = false })
	deny(delegate, ErrSessionRevoked)
	expired := god
	expired.ExpiresAt = 1
	deny(expired, ErrSessionRevoked)
	if err := f.state.Quiesce(ctx); err != nil {
		t.Fatal(err)
	}
	deny(god, ErrNotServing)
}
