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
		p.Sectors = []model.Sector{
			{Type: model.SectorSea, Condition: model.SectorSea, Owner: 1, Crystals: 8, Popn: 982},
			{Type: model.SectorIce, Condition: model.SectorIce},
			{Type: model.SectorMount, Condition: model.SectorMount},
			{Type: model.SectorLand, Condition: model.SectorForest, Owner: 2, Popn: 17},
			{Type: model.SectorForest, Condition: model.SectorWasted},
			{Type: model.SectorDesert, Condition: model.SectorDesert},
		}
		template := model.Ship{Owner: 2, Governor: 1, Type: model.StypeShuttle, Alive: true, Active: true, Speed: 1, Docked: true, StOrbits: a.Star, DestStar: a.Star,
			WhatOrbits: model.LevelPlan, WhatDest: model.LevelPlan, PNumOrbits: a.Planet, DestPNum: a.Planet, LandX: 0, LandY: 1}
		// Two overlapping owned ships, followed by each distinct exclusion.
		for n, change := range []func(*model.Ship){
			func(sh *model.Ship) { sh.Name, sh.Fuel, sh.Mounted = "A", 21.5, true }, func(sh *model.Ship) { sh.Name = "B" },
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
		// Seed the same exclusion cases in both exterior scopes. Stale
		// planetary fields must never turn a star- or universe-scope ship
		// into a planet marker. A hold list can outlive a location update.
		for i, scope := range []uint8{model.LevelPlan, model.LevelUniv} {
			for j, change := range []func(*model.Ship){
				func(sh *model.Ship) { sh.Name = "visible" },
				func(sh *model.Ship) { sh.Cloaked = true },
				func(sh *model.Ship) { sh.Alive = false },
				func(sh *model.Ship) { sh.Owner = 1 },
				func(sh *model.Ship) { sh.Governor = 0 },
				func(sh *model.Ship) { sh.WhatOrbits = model.LevelShip },
				func(sh *model.Ship) { sh.Docked = true; sh.WhatDest = model.LevelShip },
				func(sh *model.Ship) { sh.WhatOrbits = model.LevelStar },
				func(sh *model.Ship) { sh.Number++ }, // map key mismatch
				func(sh *model.Ship) { sh.Name = "held" },
			} {
				n := uint32(40 + 20*i + j)
				sh := template
				sh.Number, sh.WhatOrbits, sh.WhatDest, sh.Docked = n, scope, model.LevelStar, false
				sh.XPos, sh.YPos = -123.25, 456.75
				change(&sh)
				s.ships[n] = &sh
			}
		}
		s.ships[90] = &model.Ship{Number: 90, Ships: 49}
		s.ships[49].NextShip = 69
		s.ships[69].NextShip = 49 // malformed hold cycle still fails closed
	})
	auth, err := f.state.AuthenticateDual(ctx, "account-2 species", "fixture-r", "fixture-g", 1)
	if err != nil || !auth.OK {
		t.Fatal("fixture login", err)
	}
	id := gbnet.Identity{PlayerNum: b.Player, Governor: 1, Revision: auth.Revision, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	if _, err := f.state.SurfaceMap(ctx, id, &star, orbit, engine.MapOptions{Ships: true}); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("unexplored star surface", err)
	}
	namedOpts := engine.MapOptions{OrbitNames: true, OrbitTypes: true, Ships: true}
	if _, err := f.state.SystemMap(ctx, id, star, namedOpts); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("unexplored star", err)
	}
	onEnrollmentActor(t, f, func() {
		f.state.stars[star].PlanetNames[0], f.state.stars[star].PlanetNames[1] = "Arcadia", "Arc"
		f.state.stars[star].SetExplored(b.Player)
		f.state.planet(star, orbit-1).Info[b.Player-1].Explored = false
	})
	unexplored, err := f.state.SystemMap(ctx, id, star, namedOpts)
	if err != nil || len(unexplored.Planets) != 2 || unexplored.Planets[0].Known != nil || unexplored.Planets[1].Known != nil {
		t.Fatal(unexplored, err)
	}
	for i, want := range []string{"Arcadia", "Arc"} {
		slot := unexplored.Planets[i]
		if slot.Orbit != i+1 || slot.Name == nil || *slot.Name != want || slot.Type == "" {
			t.Fatalf("unexplored planet %d: %+v", i, slot)
		}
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
		system, err := f.state.SystemMap(ctx, id, star, engine.MapOptions{OrbitTypes: true, Ships: true})
		if err != nil || system.Planets[orbit-1] != (engine.Orbit{Orbit: orbit, Type: tc.want}) {
			t.Fatalf("type-only orbit %s: %v, %v", tc.want, system, err)
		}
	}
	if _, err := f.state.SurfaceMap(ctx, id, &star, orbit, engine.MapOptions{Ships: true}); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("type-only planet returned a surface", err)
	}
	legacy, err := f.state.SystemMap(ctx, id, star, engine.MapOptions{})
	if err != nil || legacy.Planets[orbit-1] != (engine.Orbit{Orbit: orbit}) {
		t.Fatal("legacy orbit", legacy, err)
	}
	onEnrollmentActor(t, f, func() { f.state.planet(star, orbit-1).Info[b.Player-1].Explored = true })
	before := actorEnrollmentSnapshot(t, f)
	sys, err := f.state.SystemMap(ctx, id, star, engine.MapOptions{OrbitTypes: true, Ships: true})
	if err != nil || len(sys.Planets) != 2 || sys.Planets[orbit-1].Known == nil || sys.Planets[2-orbit].Known != nil {
		t.Fatal(sys, err)
	}
	if sys.Planets[orbit-1].Type != "unknown" || sys.Planets[orbit-1].Known.Type != "unknown" {
		t.Fatal("unknown stored kind", sys)
	}
	if _, err := f.state.SurfaceMap(ctx, id, &star, 3-orbit, engine.MapOptions{Ships: true}); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatal("unexplored planet", err)
	}
	v, err := f.state.SurfaceMap(ctx, id, &star, orbit, engine.MapOptions{Ships: true})
	if err != nil || v.Width != 3 || v.Height != 2 || len(v.Sectors) != 6 || v.Holdings.Resources != 17 {
		t.Fatal(v, err)
	}
	for i, terrain := range []string{"sea", "ice", "mountain", "forest", "wasted", "desert"} {
		cell := v.Sectors[i]
		if cell.X != i%3 || cell.Y != i/3 || cell.Terrain != terrain || cell.Controlled != (i == 3) || cell.CivilianPopulation != nil {
			t.Fatal(cell)
		}
	}
	if len(v.Ships) != 2 || v.Ships[0] != (engine.LandedShip{Number: 20, Name: "A", Type: model.ShipNames[model.StypeShuttle], X: 0, Y: 1}) ||
		v.Ships[1] != (engine.LandedShip{Number: 21, Name: "B", Type: model.ShipNames[model.StypeShuttle], X: 0, Y: 1}) {
		t.Fatal(v.Ships)
	}
	opts := engine.MapOptions{Ships: true, ShipDetails: true}
	detailed, err := f.state.SurfaceMap(ctx, id, &star, orbit, opts)
	if err != nil || len(detailed.Ships) != 2 || len(detailed.Orbiting) != 2 || detailed.Ships[0].Details == nil ||
		detailed.Ships[0].Details.Fuel != 21.5 || !detailed.Ships[0].Details.MountedCrystal || detailed.Orbiting[0].Details == nil {
		t.Fatalf("authorized surface details: %+v, %v", detailed, err)
	}
	detailedChart, err := f.state.SystemChart(ctx, id, opts)
	if err != nil || len(detailedChart.Interstellar) != 1 || detailedChart.Interstellar[0].Number != 60 || detailedChart.Interstellar[0].Details == nil {
		t.Fatalf("authorized chart details: %+v, %v", detailedChart, err)
	}
	detailedSystem, err := f.state.SystemMap(ctx, id, star, opts)
	if err != nil || len(detailedSystem.Planets[orbit-1].Known.Orbiting) != 2 || detailedSystem.Planets[orbit-1].Known.Orbiting[0].Details == nil {
		t.Fatalf("authorized system details: %+v, %v", detailedSystem, err)
	}
	census, err := f.state.SurfaceMap(ctx, id, &star, orbit, engine.MapOptions{SectorCivilians: true})
	if err != nil || len(census.Sectors) != len(v.Sectors) {
		t.Fatalf("surface civilian counts: %+v, %v", census, err)
	}
	for i, cell := range census.Sectors {
		if i == 3 {
			if cell.CivilianPopulation == nil || *cell.CivilianPopulation != 17 {
				t.Fatalf("owned sector population: %+v", cell)
			}
		} else if cell.CivilianPopulation != nil {
			t.Fatalf("exposed civilian population outside the player's control: %+v", cell)
		}
	}
	wantOrbit := []engine.MapShip{
		{Number: 25, Type: "Shuttle"}, // launched despite stale planetary destination
		{Number: 40, Name: "visible", Type: "Shuttle"},
	}
	if !reflect.DeepEqual(sys.Planets[orbit-1].Known.Orbiting, wantOrbit) || !reflect.DeepEqual(v.Orbiting, wantOrbit) {
		t.Fatalf("governor's planet orbit differs across maps: %+v, %+v", sys.Planets[orbit-1].Known, v.Orbiting)
	}
	chart, err := f.state.SystemChart(ctx, id, engine.MapOptions{Ships: true})
	wantTransit := []engine.InterstellarShip{{MapShip: engine.MapShip{Number: 60, Name: "visible", Type: "Shuttle"}, StarPosition: engine.StarPosition{X: -123.25, Y: 456.75}}}
	if err != nil || !reflect.DeepEqual(chart.Interstellar, wantTransit) {
		t.Fatalf("governor's interstellar positions: %+v, %v", chart.Interstellar, err)
	}
	// The opt-in must preserve the exact same authorized source set.
	routes, err := f.state.SystemChart(ctx, id, engine.MapOptions{Ships: true, ShipRoutes: true})
	if err != nil || len(routes.Interstellar) != 1 || routes.Interstellar[0].Number != 60 ||
		routes.Interstellar[0].Destination == nil || routes.Interstellar[0].Destination.Label != sys.Name {
		t.Fatalf("governor's courses: %+v, %v", routes.Interstellar, err)
	}
	otherAuth, err := f.state.AuthenticateDual(ctx, "account-2 species", "fixture-r", "fixture-g", 0)
	if err != nil || !otherAuth.OK {
		t.Fatal("leader login", err)
	}
	leader := gbnet.Identity{PlayerNum: b.Player, Revision: otherAuth.Revision, ExpiresAt: id.ExpiresAt}
	chart, err = f.state.SystemChart(ctx, leader, engine.MapOptions{Ships: true})
	if err != nil || len(chart.Interstellar) != 2 || chart.Interstellar[1].Number != 64 {
		t.Fatal("race leader's second authorized ship", chart, err)
	}
	legacyChart, err := f.state.SystemChart(ctx, id, engine.MapOptions{})
	if err != nil || legacyChart.Interstellar != nil {
		t.Fatal("legacy chart", legacyChart, err)
	}
	legacy, err = f.state.SystemMap(ctx, id, star, engine.MapOptions{})
	if err != nil || legacy.Planets[orbit-1].Known.Orbiting != nil {
		t.Fatal("legacy system", legacy, err)
	}
	legacySurface, err := f.state.SurfaceMap(ctx, id, &star, orbit, engine.MapOptions{})
	if err != nil || legacySurface.Orbiting != nil || !reflect.DeepEqual(legacySurface.Ships, v.Ships) {
		t.Fatal("legacy surface", legacySurface, err)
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
	other, err := f.state.SurfaceMap(ctx, id, &star, orbit, engine.MapOptions{Ships: true})
	if err != nil || !reflect.DeepEqual(other, v) {
		t.Fatal("foreign or neutral identity leaked")
	}
	deny := func(want error) {
		t.Helper()
		chart, e := f.state.SystemChart(ctx, id, engine.MapOptions{Unexplored: true, Ships: true, ShipRoutes: true})
		if !errors.Is(e, want) || chart.Stars != nil || chart.Unexplored != nil || chart.Interstellar != nil {
			t.Fatal(chart, e)
		}
		system, e := f.state.SystemMap(ctx, id, star, namedOpts)
		if !errors.Is(e, want) || system.Planets != nil {
			t.Fatal(system, e)
		}
		surface, e := f.state.SurfaceMap(ctx, id, &star, orbit, engine.MapOptions{Ships: true})
		if !errors.Is(e, want) || surface.Sectors != nil || surface.Orbiting != nil {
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
		m, err := f.state.SystemMap(ctx, id, star, namedOpts)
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

func TestInterstellarDestinationVisibility(t *testing.T) {
	// Its former refueling destination is no longer eligible. The real mover
	// must replace it with the owned fuel stop at Cache/Target.
	returning := autoProbe(13, model.LevelUniv, 10000, 1)
	returning.ProbeOrder = model.ProbeOrder{Owner: 1, Mode: model.ProbeScout, FuelState: model.ProbeReturning}
	returning.WhatDest, returning.DestStar = model.LevelPlan, 4
	path := seedAutoProbes(t, autoProbe(11, model.LevelUniv, 10000, 2), autoProbe(12, model.LevelUniv, 12000, 1), returning)
	state, store, close := autoProbeActor(t, path)
	defer close()
	id := probeMapIdentity(t, store, 1, 1)
	opts := engine.MapOptions{Ships: true, ShipRoutes: true, Unexplored: true, StarNames: true}
	// Exercise a real Scout tick before examining its assigned and cleared legs.
	autoProbeCommand(t, state, 1, 1, "order #11 explore scout")
	nextProbeFuelTurn(t, state)
	ctx := ctxT(t, 10*time.Second)
	chart, err := state.SystemChart(ctx, id, opts)
	requirePhaseSave(t, err)
	cache := savedProbeStar(t, store, 0)
	wantReturn := engine.RouteEndpoint{Label: "Cache/Target", StarPosition: engine.StarPosition{X: cache.XPos, Y: cache.YPos}}
	if len(chart.Interstellar) != 3 || chart.Interstellar[2].Number != 13 || !reflect.DeepEqual(chart.Interstellar[2].Destination, &wantReturn) {
		t.Fatalf("chart did not follow the assigned return leg: %+v", chart.Interstellar)
	}
	for _, who := range []gbnet.Identity{probeMapIdentity(t, store, 1, 2), probeMapIdentity(t, store, 2, 0)} {
		other, err := state.SystemChart(ctx, who, opts)
		requirePhaseSave(t, err)
		if len(other.Interstellar) != 0 {
			t.Fatal("private ships or orders in another governor's chart", other.Interstellar)
		}
	}
	onActor(t, state, func() {
		ship := *state.ships[11]
		check := func(want string, x, y float64) {
			t.Helper()
			end := state.interstellarDestination(id, &ship, opts, state.heldMapShips())
			if want == "" {
				if end != nil {
					t.Errorf("unexpected endpoint %+v", end)
				}
				return
			}
			if end == nil || end.Label != want || end.X != x || end.Y != y {
				t.Errorf("endpoint %+v, want %s at (%v,%v)", end, want, x, y)
			}
		}
		star := state.stars[2]
		if ship.WhatOrbits != model.LevelUniv || ship.ProbeOrder.Mode != model.ProbeScout || ship.DestStar != star.Number {
			t.Errorf("missing interstellar Scout flight: %+v", ship)
			return
		}
		check(star.Name, star.XPos, star.YPos)
		opts.StarNames = false
		check("Unexplored star", star.XPos, star.YPos)
		opts.Unexplored = false
		check("", 0, 0)
		ship.StopProbeExploration()
		check("", 0, 0)

		// A fuel return targets a specific planet, but deep-space movement
		// aims at its star. Only explored planet names can label that endpoint.
		home := state.stars[0]
		ship.ProbeOrder = model.ProbeOrder{Owner: 1, Mode: model.ProbeScout, FuelState: model.ProbeReturning, Speed: 2}
		ship.Speed, ship.WhatDest, ship.DestStar, ship.DestPNum = 0, model.LevelPlan, 0, 0
		check(home.Name+"/"+home.PlanetNames[0], home.XPos, home.YPos)
		ship.DestPNum = 1
		check(home.Name, home.XPos, home.YPos)
		ship.DestPNum = 250
		check("", 0, 0)
		ship.DestPNum = 0
		ship.ProbeOrder.Owner = 2
		check("", 0, 0)
		ship.ProbeOrder.Owner, ship.ProbeOrder.FuelState = 1, model.ProbeStranded
		check("", 0, 0)
		ship.StopProbeExploration()
		ship.WhatDest, ship.DestShipNo = model.LevelShip, 12
		target := state.ships[12]
		check("Ship #12", target.XPos, target.YPos)
		for _, change := range []func(*model.Ship){
			func(s *model.Ship) { s.Owner = 2 }, func(s *model.Ship) { s.Governor = 2 }, func(s *model.Ship) { s.Cloaked = true },
			func(s *model.Ship) { s.Alive = false }, func(s *model.Ship) { s.Docked = true }, func(s *model.Ship) { s.WhatOrbits = model.LevelShip },
			func(s *model.Ship) { s.XPos, s.YPos = ship.XPos, ship.YPos },
			func(s *model.Ship) { s.WhatOrbits, s.StOrbits = model.LevelStar, 2 },
			func(s *model.Ship) { s.WhatOrbits, s.StOrbits, s.PNumOrbits = model.LevelPlan, 0, 1 },
		} {
			copy := *target
			change(&copy)
			state.ships[12] = &copy
			check("", 0, 0)
		}
		state.ships[12] = target
		state.ships[11].Ships = 12
		check("", 0, 0)
		state.ships[11].Ships = 0
		ship.DestShipNo = 6000
		check("", 0, 0)
		ship.WhatDest, ship.DestStar = model.LevelStar, 250
		check("", 0, 0)
		ship.DestStar, ship.Speed = 0, 0
		check("", 0, 0)
		ship.HyperDrive.Has, ship.HyperDrive.On = true, true
		check(home.Name, home.XPos, home.YPos)
		ship.Speed, ship.HyperDrive.On, ship.Navigate.On = 2, false, true
		check("", 0, 0)
	})
}
