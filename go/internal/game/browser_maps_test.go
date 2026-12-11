package game

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func TestBrowserMapsAndHelpAuthority(t *testing.T) {
	f := newEnrollmentActor(t)
	a := enrollActor(t, f, actorEnrollmentRequest("operator")).Placement
	b := enrollActor(t, f, actorEnrollmentRequest("account-2")).Placement
	ctx := ctxT(t, 30*time.Second)
	star, orbit := int(a.Star), int(a.Planet)+1
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cs.txt"), []byte("Fixture navigation note."), 0600); err != nil {
		t.Fatal(err)
	}
	onEnrollmentActor(t, f, func() {
		s := f.state
		s.cfg.DocsDir = dir
		r := s.races[b.Player-1]
		r.Governors = 1
		r.Governor[1] = r.Governor[0]
		st := s.stars[a.Star]
		st.Explored = 0
		p := s.planet(star, orbit-1)
		p.Info[b.Player-1] = model.PlInfo{Explored: true, Resource: 17}
		p.MaxX, p.MaxY = 3, 2
		p.Sectors = []model.Sector{{Type: model.SectorSea, Owner: 1, Crystals: 8}, {Type: model.SectorIce}, {Type: model.SectorMount},
			{Type: model.SectorLand, Condition: model.SectorWasted, Owner: 2}, {Type: model.SectorForest}, {Type: model.SectorDesert}}
		template := model.Ship{Owner: 2, Governor: 1, Type: model.StypeShuttle, Alive: true, Docked: true, StOrbits: a.Star, DestStar: a.Star,
			WhatOrbits: model.LevelPlan, WhatDest: model.LevelPlan, PNumOrbits: a.Planet, DestPNum: a.Planet, LandX: 0, LandY: 1}
		// Two overlapping owned ships, followed by each distinct exclusion.
		for n, change := range []func(*model.Ship){
			func(sh *model.Ship) { sh.Name = "A" }, func(sh *model.Ship) { sh.Name = "B" },
			func(sh *model.Ship) { sh.Owner = 1 }, func(sh *model.Ship) { sh.Alive = false }, func(sh *model.Ship) { sh.Governor = 0 },
			func(sh *model.Ship) { sh.Docked = false }, func(sh *model.Ship) { sh.WhatDest = model.LevelShip },
			func(sh *model.Ship) { sh.WhatOrbits = model.LevelShip }, func(sh *model.Ship) { sh.StOrbits, sh.DestStar = b.Star, b.Star },
			func(sh *model.Ship) { sh.PNumOrbits++; sh.DestPNum++ }, func(sh *model.Ship) { sh.LandX = p.MaxX }, func(sh *model.Ship) { sh.LandY = p.MaxY },
			func(sh *model.Ship) { sh.DestPNum++ },
		} {
			sh := template
			sh.Number = uint32(20 + n)
			change(&sh)
			s.ships[sh.Number] = &sh
		}
	})
	auth, err := f.state.AuthenticateDual(ctx, "account-2 species", "fixture-r", "fixture-g", 1)
	if err != nil || !auth.OK {
		t.Fatal("fixture login", err)
	}
	id := gbnet.Identity{PlayerNum: b.Player, Governor: 1, Revision: auth.Revision, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	if _, err := f.state.SurfaceMap(ctx, id, &star, orbit); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("unexplored star surface", err)
	}
	if _, err := f.state.SystemMap(ctx, id, star, true); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("unexplored star", err)
	}
	onEnrollmentActor(t, f, func() {
		f.state.stars[star].SetExplored(b.Player)
		f.state.planet(star, orbit-1).Info[b.Player-1].Explored = false
	})
	unexplored, err := f.state.SystemMap(ctx, id, star, true)
	if err != nil || len(unexplored.Planets) != 2 || unexplored.Planets[0].Known != nil || unexplored.Planets[1].Known != nil {
		t.Fatal(unexplored, err)
	}
	// A delegated governor can see the terminal map classification, but not
	// the explored details or surface of this other player's homeworld.
	for _, tc := range []struct {
		kind uint8
		want string
	}{{model.PlanetEarth, "Class M"}, {model.PlanetAsteroid, "Asteroid"}, {model.PlanetMars, "Airless"},
		{model.PlanetIceball, "Iceball"}, {model.PlanetGasGiant, "Jovian"}, {model.PlanetWater, "Waterball"},
		{model.PlanetForest, "Forest"}, {model.PlanetDesert, "Desert"}, {255, "unknown"}} {
		onEnrollmentActor(t, f, func() { f.state.planet(star, orbit-1).Type = tc.kind })
		system, err := f.state.SystemMap(ctx, id, star, true)
		if err != nil || system.Planets[orbit-1] != (engine.Orbit{Orbit: orbit, Type: tc.want}) {
			t.Fatalf("type-only orbit %s: %v, %v", tc.want, system, err)
		}
	}
	if _, err := f.state.SurfaceMap(ctx, id, &star, orbit); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("type-only planet returned a surface", err)
	}
	legacy, err := f.state.SystemMap(ctx, id, star, false)
	if err != nil || legacy.Planets[orbit-1] != (engine.Orbit{Orbit: orbit}) {
		t.Fatal("legacy orbit", legacy, err)
	}
	onEnrollmentActor(t, f, func() { f.state.planet(star, orbit-1).Info[b.Player-1].Explored = true })
	before := actorEnrollmentSnapshot(t, f)
	sys, err := f.state.SystemMap(ctx, id, star, true)
	if err != nil || len(sys.Planets) != 2 || sys.Planets[orbit-1].Known == nil || sys.Planets[2-orbit].Known != nil {
		t.Fatal(sys, err)
	}
	if sys.Planets[orbit-1].Type != "unknown" || sys.Planets[orbit-1].Known.Type != "unknown" {
		t.Fatal("unknown stored kind", sys)
	}
	if _, err := f.state.SurfaceMap(ctx, id, &star, 3-orbit); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("unexplored planet", err)
	}
	v, err := f.state.SurfaceMap(ctx, id, &star, orbit)
	if err != nil || v.Width != 3 || v.Height != 2 || len(v.Sectors) != 6 || v.Holdings.Resources != 17 {
		t.Fatal(v, err)
	}
	for i, terrain := range []string{"sea", "ice", "mountain", "land", "forest", "desert"} {
		cell := v.Sectors[i]
		if cell.X != i%3 || cell.Y != i/3 || cell.Terrain != terrain || cell.Controlled != (i == 3) {
			t.Fatal(cell)
		}
	}
	if len(v.Ships) != 2 || v.Ships[0] != (engine.LandedShip{Number: 20, Name: "A", Type: model.ShipNames[model.StypeShuttle], X: 0, Y: 1}) ||
		v.Ships[1] != (engine.LandedShip{Number: 21, Name: "B", Type: model.ShipNames[model.StypeShuttle], X: 0, Y: 1}) {
		t.Fatal(v.Ships)
	}
	help, err := f.state.BrowserHelp(ctx, id, "cs")
	if err != nil || help.Topic == nil || help.Topic.Notes != "Fixture navigation note." || !slices.Contains(help.Topic.Aliases, "c") || !slices.IsSorted(help.Commands) {
		t.Fatal(help, err)
	}
	for _, hidden := range []string{"quit", "q", "shout", "dissolve", "zoom", "missing"} {
		if slices.Contains(help.Commands, hidden) {
			t.Fatal("listed", hidden)
		}
		if _, err := f.state.BrowserHelp(ctx, id, hidden); !errors.Is(err, engine.ErrSurveyNotFound) {
			t.Fatal(hidden, err)
		}
	}
	if before != actorEnrollmentSnapshot(t, f) {
		t.Fatal("browser read modified actor state")
	}
	onEnrollmentActor(t, f, func() {
		p := f.state.planet(star, orbit-1)
		p.Sectors[0].Owner = 0
		p.Sectors[0].Crystals = 0
		p.Sectors[0].Popn = 938
	})
	other, err := f.state.SurfaceMap(ctx, id, &star, orbit)
	if err != nil || !reflect.DeepEqual(other, v) {
		t.Fatal("foreign or neutral identity leaked")
	}
	deny := func(want error) {
		t.Helper()
		chart, e := f.state.SystemChart(ctx, id)
		if !errors.Is(e, want) || chart.Stars != nil {
			t.Fatal(chart, e)
		}
		system, e := f.state.SystemMap(ctx, id, star, true)
		if !errors.Is(e, want) || system.Planets != nil {
			t.Fatal(system, e)
		}
		surface, e := f.state.SurfaceMap(ctx, id, &star, orbit)
		if !errors.Is(e, want) || surface.Sectors != nil {
			t.Fatal(surface, e)
		}
		h, e := f.state.BrowserHelp(ctx, id, "cs")
		if !errors.Is(e, want) || h.Topic != nil || h.Commands != nil {
			t.Fatal(h, e)
		}
	}
	// Even a record carrying exploration/ownership from another slot must
	// not contribute its type or details to this orbit.
	index := a.Planet
	var original *model.Planet
	onEnrollmentActor(t, f, func() { original = f.state.planets[a.Star][index] })
	for _, bad := range []*model.Planet{nil, {StarNum: b.Star, PlanetNum: index, Type: model.PlanetForest},
		{StarNum: a.Star, PlanetNum: index + 1, Type: model.PlanetWater}} {
		if bad != nil {
			bad.Info[b.Player-1].Explored = true
		}
		onEnrollmentActor(t, f, func() { f.state.planets[a.Star][index] = bad })
		m, err := f.state.SystemMap(ctx, id, star, true)
		if err != nil || m.Planets[index] != (engine.Orbit{Orbit: orbit}) {
			t.Fatal("invalid orbit record contributed data", m, err)
		}
	}
	onEnrollmentActor(t, f, func() { f.state.planets[a.Star][index] = original; f.state.setMode(ModeQuiesced) })
	deny(ErrNotServing)
	onEnrollmentActor(t, f, func() { f.state.setMode(ModeServing) })
	id.Revision = "stale"
	deny(ErrSessionRevoked)
}
