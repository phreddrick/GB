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
	// The chart shares only coordinates until this particular race explores a star.
	checkChart := func(id gbnet.Identity, named []engine.ChartStar, dots []engine.StarPosition) {
		t.Helper()
		v, err := f.state.SystemChart(ctx, id, engine.MapOptions{Unexplored: true, Ships: true})
		if err != nil || len(v.Stars) != len(named) || len(v.Unexplored) != len(dots) {
			t.Fatalf("unexpected chart %+v, %v", v, err)
		}
		for i, point := range v.Unexplored {
			if point.Name != "" || point.StarPosition != dots[i] {
				t.Fatalf("position-only chart point %+v, want %+v", point, dots[i])
			}
		}
		for _, star := range named {
			if !slices.Contains(v.Stars, star) {
				t.Fatalf("missing explored star %+v", star)
			}
		}
	}
	// Give the two remaining stars a common X in reverse Y order. Their
	// positions must not reveal their relative order in the star table.
	onEnrollmentActor(t, f, func() {
		y := 42.0
		for _, st := range f.state.stars {
			if st != nil && st.Number != a.Star && st.Number != b.Star {
				st.XPos, st.YPos = 102, y
				y = -y
			}
		}
	})
	namedNorth := engine.ChartStar{KnownStar: north, ID: int(a.Star)}
	namedEast := engine.ChartStar{KnownStar: east, ID: int(b.Star)}
	far := []engine.StarPosition{{X: 102, Y: -42}, {X: 102, Y: 42}}
	checkChart(god, []engine.ChartStar{namedNorth}, append([]engine.StarPosition{{X: east.X, Y: east.Y}}, far...))
	checkChart(delegate, []engine.ChartStar{namedEast}, append([]engine.StarPosition{{X: north.X, Y: north.Y}}, far...))
	inspect := func(id gbnet.Identity, want, explored engine.KnownStar) {
		t.Helper()
		chart, err := f.state.SystemChart(ctx, id, engine.MapOptions{Unexplored: true, StarNames: true})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, point := range chart.Unexplored {
			if point.Name == "" || point.Name == explored.Name {
				t.Fatal("incorrect inspection point", point)
			}
			if point.Name == want.Name && point.X == want.X && point.Y == want.Y {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing inspection point %+v", want)
		}
	}
	inspect(delegate, north, east)
	inspect(god, east, north)
	if _, err := f.state.SurfaceMap(ctx, delegate, &namedNorth.ID, 1, engine.MapOptions{Ships: true}); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("inspection granted access to a surface", err)
	}
	if _, err := f.state.SystemMap(ctx, delegate, int(a.Star), engine.MapOptions{OrbitTypes: true, Ships: true}); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("coordinates granted access to an unexplored system", err)
	}
	onEnrollmentActor(t, f, func() { f.state.stars[a.Star].SetExplored(b.Player) })
	t.Run("settlement follows current own visible civilians", func(t *testing.T) {
		check := func(id gbnet.Identity, want bool) {
			t.Helper()
			chart, err := f.state.SystemChart(ctx, id, engine.MapOptions{Settlements: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, star := range chart.Stars {
				if star.ID == int(a.Star) {
					if star.Settled == nil || *star.Settled != want {
						t.Fatalf("player %d settlement should be %t", id.PlayerNum, want)
					}
					return
				}
			}
			t.Fatal("missing explored star")
		}
		check(god, true)
		onEnrollmentActor(t, f, func() {
			pl := f.state.planets[a.Star][a.Planet]
			pl.Info[b.Player-1].Explored = true
		})
		check(delegate, false) // Other race's populated planet.
		onEnrollmentActor(t, f, func() {
			pl := f.state.planets[a.Star][a.Planet]
			for i := range pl.Sectors {
				if int(pl.Sectors[i].Owner) == a.Player {
					pl.Sectors[i].Popn = 0
					pl.Sectors[i].Troops = 3
				}
			}
		})
		check(god, false) // Stale positive census, government ship and troops remain.
		onEnrollmentActor(t, f, func() {
			pl := f.state.planets[a.Star][a.Planet]
			pl.Sectors[0].Owner, pl.Sectors[0].Popn = 2, 1
			pl.Info[b.Player-1].Popn = 0
		})
		check(delegate, true)
		check(god, false)
		onEnrollmentActor(t, f, func() { f.state.planets[a.Star][a.Planet].Info[b.Player-1].Explored = false })
		check(delegate, false)
	})
	checkChart(delegate, []engine.ChartStar{namedNorth, namedEast}, far)
	checkChart(god, []engine.ChartStar{namedNorth}, append([]engine.StarPosition{{X: east.X, Y: east.Y}}, far...))
	if m, err := f.state.SystemMap(ctx, delegate, int(a.Star), engine.MapOptions{OrbitTypes: true, Ships: true}); err != nil || m.Name != north.Name {
		t.Fatal("newly explored system unavailable", err)
	}
	after, err := f.state.SystemChart(ctx, delegate, engine.MapOptions{Unexplored: true, StarNames: true})
	if err != nil || len(after.Unexplored) != 2 {
		t.Fatal(after, err)
	}
	for _, dot := range after.Unexplored {
		if dot.Name == north.Name {
			t.Fatal("explored star still listed as unexplored")
		}
	}
	inspect(god, east, north)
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
		v, err := f.state.SystemChart(ctx, id, engine.MapOptions{Unexplored: true, StarNames: true, Settlements: true})
		if !errors.Is(err, want) || v.Stars != nil || v.Unexplored != nil {
			t.Fatal("inspection did not fail closed", err)
		}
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
