package game

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func TestPlanetSurveyVisibility(t *testing.T) {
	f := newEnrollmentActor(t)
	a := enrollActor(t, f, actorEnrollmentRequest("operator")).Placement
	b := enrollActor(t, f, actorEnrollmentRequest("account-2")).Placement
	if a.Player != 1 || b.Player != 2 {
		t.Fatal("unexpected fixture player numbers")
	}
	ctx := ctxT(t, 30*time.Second)
	orbit := int(a.Planet) + 1
	// Share one explored planet between two races. Player two can see
	// it only through a delegated governor assigned to this star.
	onEnrollmentActor(t, f, func() {
		r := f.state.races[b.Player-1]
		r.Governors = 1
		r.Governor[1] = r.Governor[0]
		g := &r.Governor[1]
		g.HomeSystem, g.HomePlanetNum, g.HomeLevel = a.Star, a.Planet, model.LevelPlan
		st := f.state.stars[a.Star]
		st.SetExplored(b.Player)
		st.Governor[b.Player-1] = 1
		pl := f.state.planet(int(a.Star), int(a.Planet))
		pl.Info[a.Player-1] = model.PlInfo{Explored: true, Popn: 33, Troops: 3, Resource: 30}
		pl.Info[b.Player-1] = model.PlInfo{Explored: true, Popn: 77, Troops: 7, Resource: 70}
		// Two rows of three. Both (0,1) and its transpose are in bounds.
		pl.Sectors = []model.Sector{
			{}, {}, {},
			{Owner: 1, Condition: model.SectorLand}, {Owner: 2, Condition: model.SectorIce}, {},
		}
	})
	session := func(name string, governor int) gbnet.Identity {
		t.Helper()
		auth, err := f.state.AuthenticateDual(ctx, name, "fixture-r", "fixture-g", governor)
		if err != nil || !auth.OK {
			t.Fatal("fixture login", err)
		}
		return gbnet.Identity{PlayerNum: auth.PlayerNum, Governor: governor, God: auth.God, Revision: auth.Revision, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	}
	owner := session("operator species", 0)
	delegate := session("account-2 species", 1)
	read := func(id gbnet.Identity) engine.PlanetSurvey {
		t.Helper()
		view, err := f.state.PlanetSurvey(ctx, id, orbit)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	refused := func(id gbnet.Identity, selected int, want error) {
		t.Helper()
		v, err := f.state.PlanetSurvey(ctx, id, selected)
		if !errors.Is(err, want) || !reflect.DeepEqual(v, engine.PlanetSurvey{}) {
			t.Fatalf("refusal for orbit %d: %+v, %v", selected, v, err)
		}
	}
	before := actorEnrollmentSnapshot(t, f)
	own, other := read(owner), read(delegate)
	wantOwnerSectors := []engine.SurveySector{{X: 0, Y: 1, Terrain: "land"}}
	if !reflect.DeepEqual(own.Sectors, wantOwnerSectors) {
		t.Fatalf("owner sector coordinates: got %+v, want %+v", own.Sectors, wantOwnerSectors)
	}
	if own.Width != 3 || own.Height != 2 || own.Orbit != orbit || own.Planet != other.Planet || own.Star != other.Star ||
		!reflect.DeepEqual(other.Sectors, []engine.SurveySector{{X: 1, Y: 1, Terrain: "ice"}}) ||
		own.Holdings != (engine.SurveyHoldings{Population: 33, Troops: 3, Resources: 30}) ||
		other.Holdings != (engine.SurveyHoldings{Population: 77, Troops: 7, Resources: 70}) {
		t.Fatalf("unexpected surveys: %+v %+v", own, other)
	}
	if before != actorEnrollmentSnapshot(t, f) {
		t.Fatal("survey modified actor state")
	}
	onEnrollmentActor(t, f, func() {
		pl := f.state.planet(int(a.Star), int(a.Planet))
		pl.Info[b.Player-1].Resource++
		pl.Sectors[4] = model.Sector{Condition: model.SectorForest, Popn: 800, Crystals: 7}
		pl.Ships = b.GovernmentShip
	})
	if !reflect.DeepEqual(own, read(owner)) {
		t.Fatal("hidden change altered caller's response")
	}
	if empty := read(delegate); empty.Sectors == nil || len(empty.Sectors) != 0 {
		t.Fatal("expected empty known sector list")
	}
	refused(owner, 0, engine.ErrSurveyNotFound)
	refused(owner, model.MaxPlanets+1, engine.ErrSurveyNotFound)
	otherOrbit := 3 - orbit
	onEnrollmentActor(t, f, func() { f.state.planet(int(a.Star), otherOrbit-1).Info[a.Player-1].Explored = false })
	refused(owner, otherOrbit, engine.ErrSurveyNotFound)
	onEnrollmentActor(t, f, func() { f.state.stars[a.Star].Governor[b.Player-1] = 0 })
	refused(delegate, orbit, engine.ErrSurveyNotFound)
	onEnrollmentActor(t, f, func() { f.state.setMode(ModeQuiesced) })
	refused(owner, orbit, ErrNotServing)
	onEnrollmentActor(t, f, func() {
		f.state.setMode(ModeServing)
		f.state.races[a.Player-1].Governor[0].Password = f.state.races[a.Player-1].Password
	})
	refused(owner, orbit, ErrSessionRevoked)
}

func TestPlanetSurveyDuringTurn(t *testing.T) {
	f := newEnrollmentActor(t)
	a := enrollActor(t, f, actorEnrollmentRequest("operator")).Placement
	ctx := ctxT(t, 30*time.Second)
	auth, err := f.state.AuthenticateDual(ctx, "operator species", "fixture-r", "fixture-g", 0)
	if err != nil || !auth.OK {
		t.Fatal(err)
	}
	id := gbnet.Identity{PlayerNum: a.Player, Revision: auth.Revision, God: auth.God, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	orbit := int(a.Planet) + 1
	entered, release := make(chan struct{}), make(chan struct{})
	onEnrollmentActor(t, f, func() { f.state.testHooks.beforeTurn = func(turnKind) { close(entered); <-release } })
	updated := make(chan error, 1)
	go func() { updated <- f.state.TriggerUpdate(ctx) }()
	<-entered
	wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	blocked, err := f.state.PlanetSurvey(wait, id, orbit)
	cancel()
	close(release)
	if !errors.Is(err, ErrNotExecuted) || blocked.Sectors != nil {
		t.Fatal("partial turn read", err)
	}
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	view, err := f.state.PlanetSurvey(ctx, id, orbit)
	if err != nil {
		t.Fatal(err)
	}
	onEnrollmentActor(t, f, func() {
		pl := f.state.planet(int(a.Star), int(a.Planet))
		info := pl.Info[a.Player-1]
		if view.Holdings != (engine.SurveyHoldings{Population: info.Popn, Troops: info.Troops, Resources: info.Resource}) {
			t.Error("holdings differ from completed turn")
		}
		i := 0
		for n, sector := range pl.Sectors {
			if int(sector.Owner) != a.Player {
				continue
			}
			if i >= len(view.Sectors) || view.Sectors[i] != (engine.SurveySector{X: n % int(pl.MaxX), Y: n / int(pl.MaxX), Terrain: sectorNames[sector.Condition]}) {
				t.Error("survey differs from completed surface")
				return
			}
			i++
		}
		if i != len(view.Sectors) {
			t.Error("extra sectors")
		}
	})
}
