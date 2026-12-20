package game

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

// Start with an ordinary, crewed, repaired, offline factory. Configure and
// activate it through the same actor commands as the reported live sequence.
func configuredLandedFactory(t *testing.T, letter string) *factoryFixture {
	t.Helper()
	f := newFactoryBuildFixture(t, false)
	f.command(t, fmt.Sprintf("cs #%d", f.factory))
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		dir := f.state.dirs[0][0]
		if dir.Level != model.LevelShip || dir.ShipNo != f.factory {
			t.Error("cs must select the actual factory", dir)
		}
	})
	if reply := f.command(t, "make "+letter); !strings.Contains(reply, "Factory designated to produce") {
		t.Fatal("factory design failed", reply)
	}
	if reply := f.activate(t); !strings.Contains(reply, "Factory activated") || f.state.Mode() != ModeServing {
		t.Fatal("normal factory activation failed", reply)
	}
	if sh := f.snapshot(t).StoredShip; !sh.On || !sh.Active || !landed(sh) || sh.Popn == 0 || sh.Damage != 0 || sh.BuildType != uint16(shipTypeFromLetter(letter[0])) {
		t.Fatal("expected the saved eligible factory and selected design")
	}
	return f
}

func TestLandedFactoryBuildShuttle(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		affordable    uint16
		sectorCrew    uint16
		autoload      bool
		shortfall     bool
	}{
		{"default", "build", 1, 35, false, false},
		{"two with autoload", "build 2", 2, 35, true, false},
		{"affordable prefix", "build 2", 1, 35, true, true},
		{"second hull after sector evacuation", "build 2", 2, 7, true, false},
		{"zero affordable", "build 2", 0, 35, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := configuredLandedFactory(t, "s")
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				sh := s.ships[f.factory]
				pl := s.planets[f.star][f.planet]
				r := s.races[0]
				r.Governor[0].Toggle.AutoLoad = tc.autoload
				sector := pl.SectorAt(int(sh.LandX), int(sh.LandY))
				sector.Popn, sector.Troops = tc.sectorCrew, 0
				populationTotals(pl)
				pl.Info[0].Resource = tc.affordable * sh.BuildCost
				pl.Info[0].Fuel = 29
				for _, err := range []error{f.store.PutRace(r), f.store.PutPlanet(pl)} {
					if err != nil {
						t.Error(err)
					}
				}
			})
			before := f.snapshot(t)
			wantReply := ""
			if tc.shortfall {
				wantReply = fmt.Sprintf("You need %dr to construct this ship.\n", before.StoredShip.BuildCost)
			}
			if reply := f.command(t, tc.command); reply != wantReply || f.state.Mode() != ModeServing {
				t.Fatalf("factory build reply = %q, want %q", reply, wantReply)
			}
			x, y := int(before.StoredShip.LandX), int(before.StoredShip.LandY)
			head, fuel, crew := before.ActorPlanet.Ships, before.ActorPlanet.Info[0].Fuel, before.ActorPlanet.SectorAt(x, y).Popn
			for i := range tc.affordable {
				id := f.factory + uint32(i+1)
				sh := landingShip(t, f, id)
				var loadFuel, loadCrew uint16
				if tc.autoload {
					loadFuel, loadCrew = min(sh.MaxFuel, fuel), min(sh.MaxCrew, crew)
				}
				fuel, crew = fuel-loadFuel, crew-loadCrew
				if sh.Type != model.StypeShuttle || !landed(sh) || sh.Owner != 1 || sh.Governor != 0 || sh.NextShip != head ||
					int(sh.LandX) != x || int(sh.LandY) != y || sh.Fuel != float64(loadFuel) || sh.Popn != loadCrew {
					t.Fatalf("wrong landed Shuttle or autoload for #%d", id)
				}
				head = id
			}
			if extra, err := f.store.GetShip(f.factory + uint32(tc.affordable) + 1); err != nil || extra != nil {
				t.Fatal("unaffordable or unrequested hull exists", err)
			}
			after := f.snapshot(t)
			if !reflect.DeepEqual(after.StoredPlanet, after.ActorPlanet) {
				t.Fatal("saved planet head or stock differs immediately after the build")
			}
			wantTotals := copyCommandPlanet(after.StoredPlanet)
			populationTotals(wantTotals)
			if !reflect.DeepEqual(wantTotals, after.StoredPlanet) ||
				(crew == 0) != (after.StoredPlanet.SectorAt(x, y).Owner == 0) {
				t.Fatal("saved population, ownership or mobilization totals do not match sectors")
			}
			if after.ActorPlanet.Ships != head || after.ActorPlanet.Info[0].Resource != 0 || after.ActorPlanet.Info[0].Fuel != fuel ||
				after.ActorPlanet.SectorAt(x, y).Popn != crew || after.Star.AP != before.Star.AP || !reflect.DeepEqual(after.StoredShip, before.StoredShip) {
				t.Fatal("factory production did not conserve stock, autoload or AP")
			}
			if tc.affordable == 2 && tc.sectorCrew > 10 {
				waitTransferSegment(t, f.actorEnrollmentFixture)
				reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
				persisted := f.snapshot(t)
				if persisted.StoredPlanet.Info[0].Resource != 0 || persisted.StoredPlanet.Info[0].Fuel != fuel ||
					persisted.StoredPlanet.SectorAt(x, y).Popn != crew {
					t.Fatal("normal segment/reopen lost production accounting")
				}
				assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			}
		})
	}
}

func TestLandedFactoryBuildKeepsEligibility(t *testing.T) {
	t.Run("factory build information is read-only", func(t *testing.T) {
		f := configuredLandedFactory(t, "s")
		before := factoryBuildRecords(t, f)
		if reply := f.command(t, "build ?"); !strings.Contains(reply, "Default ship parameters") {
			t.Fatal("expected the ship catalog", reply)
		}
		if reply := f.command(t, "build ? s"); !strings.Contains(reply, "Shuttle") {
			t.Fatal("expected the Shuttle design information", reply)
		}
		if f.state.Mode() != ModeServing || !reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
			t.Fatal("a construction information request changed the world")
		}
	})
	t.Run("direct planet cannot build a Shuttle", func(t *testing.T) {
		f := newFactoryBuildFixture(t, false)
		repointTransferScope(t, f)
		before := factoryBuildRecords(t, f)
		if reply := f.command(t, "build s 0,0"); reply != "This ship cannot be built by a planet.\n" || !reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
			t.Fatal("direct planet changed eligibility or durable state", reply)
		}
	})
	t.Run("wrong builder", func(t *testing.T) {
		f := newFactoryBuildFixture(t, false)
		r, err := f.store.GetRace(1)
		if err != nil || r == nil {
			t.Fatal("missing original race", err)
		}
		f.command(t, fmt.Sprintf("cs #%d", r.GovShip))
		before := factoryBuildRecords(t, f)
		if reply := f.command(t, "make s"); reply != "That is not a factory.\n" {
			t.Fatal("nonfactory make unexpectedly accepted", reply)
		}
		if reply := f.command(t, "build s"); reply != "This ship cannot construct other ships.\n" ||
			!reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
			t.Fatal("nonfactory build changed eligibility or durable state", reply)
		}
	})
	for _, tc := range []struct{ name, design, command string }{
		{"other factory product", "c", "build"},
		{"above admitted Shuttle count", "s", "build 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := configuredLandedFactory(t, tc.design)
			before := factoryBuildRecords(t, f)
			if reply := f.command(t, tc.command); reply != "This ship type cannot be built on a planet.\n" ||
				f.state.Mode() != ModeServing || !reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
				t.Fatal("out-of-slice command changed its original result", reply)
			}
		})
	}
	for _, tc := range []struct {
		name, refusal string
		change        func(*model.Ship, *model.Sector, *model.Race)
	}{
		{"unowned", "You don't own that sector.", func(_ *model.Ship, sec *model.Sector, _ *model.Race) { sec.Owner = 0 }},
		{"uninhabited", "You have no more civs in the sector!", func(_ *model.Ship, sec *model.Sector, _ *model.Race) { sec.Popn = 0 }},
		{"wasted", "You can't build on wasted sectors.", func(_ *model.Ship, sec *model.Sector, _ *model.Race) { sec.Condition = model.SectorWasted }},
		{"unlanded", "Factories must be landed on a planet.", func(sh *model.Ship, _ *model.Sector, _ *model.Race) { sh.Docked = false }},
		{"offline", "This factory is not online.", func(sh *model.Ship, _ *model.Sector, _ *model.Race) { sh.On = false }},
		{"uncrewed", "This ship has no crew.", func(sh *model.Ship, _ *model.Sector, _ *model.Race) { sh.Popn = 0 }},
		{"inactive", "You can't build here.", func(sh *model.Ship, _ *model.Sector, _ *model.Race) { sh.Active = false }},
		{"insufficient tech", "You are not advanced enough to build this ship.", func(_ *model.Ship, _ *model.Sector, r *model.Race) { r.Tech = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := configuredLandedFactory(t, "s")
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				sh, pl, r := s.ships[f.factory], s.planets[f.star][f.planet], s.races[0]
				tc.change(sh, pl.SectorAt(int(sh.LandX), int(sh.LandY)), r)
				for _, err := range []error{f.store.PutShip(sh), f.store.PutPlanet(pl), f.store.PutRace(r)} {
					if err != nil {
						t.Error(err)
					}
				}
			})
			before := factoryBuildRecords(t, f)
			actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			if reply := f.command(t, "build"); !strings.Contains(reply, tc.refusal) || f.state.Mode() != ModeServing ||
				!reflect.DeepEqual(before, factoryBuildRecords(t, f)) || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
				t.Fatal("factory eligibility refusal changed world or output", reply)
			}
		})
	}
}

func TestLandedFactoryBuildShuttleAuthority(t *testing.T) {
	for _, tc := range []struct {
		name, refusal                             string
		caller                                    int
		factoryGovernor, systemGovernor, slavedTo uint8
	}{
		{name: "another governor's factory", caller: 1, factoryGovernor: 2, systemGovernor: 1, refusal: "You don't govern this factory."},
		{name: "unassigned system", caller: 1, factoryGovernor: 1, systemGovernor: 2, refusal: "You are not authorized in this system."},
		{name: "foreign enslaved planet", caller: 1, factoryGovernor: 1, systemGovernor: 1, slavedTo: 2, refusal: "This planet is enslaved by player 2."},
		{name: "governor zero on foreign enslaved planet", factoryGovernor: 1, systemGovernor: 2, slavedTo: 2, refusal: "This planet is enslaved by player 2."},
		{name: "assigned governor", caller: 1, factoryGovernor: 1, systemGovernor: 1},
		{name: "governor zero", factoryGovernor: 1, systemGovernor: 2},
		{name: "enslaved to own race", caller: 1, factoryGovernor: 1, systemGovernor: 1, slavedTo: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := configuredLandedFactory(t, "s")
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				r, star, pl, sh := s.races[0], s.stars[f.star], s.planets[f.star][f.planet], s.ships[f.factory]
				activateFixtureGovernor(r, 1)
				activateFixtureGovernor(r, 2)
				star.Governor[0], sh.Governor, pl.SlavedTo = tc.systemGovernor, tc.factoryGovernor, tc.slavedTo
				for _, err := range []error{f.store.PutRace(r), f.store.PutStar(star), f.store.PutPlanet(pl), f.store.PutShip(sh)} {
					if err != nil {
						t.Fatal(err)
					}
				}
			})
			run := func(cmd string) string {
				t.Helper()
				reply := &recordingResponder{}
				if err := f.state.HandleCommand(ctxT(t, 10*time.Second), 1, tc.caller, cmd, reply); err != nil {
					t.Fatal(err)
				}
				return reply.text()
			}
			if reply := run(fmt.Sprintf("cs #%d", f.factory)); reply != "" {
				t.Fatal("could not select the fixture factory", reply)
			}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				dir := f.state.dirs[0][tc.caller]
				if dir.Level != model.LevelShip || dir.ShipNo != f.factory {
					t.Fatal("dispatcher must exercise the actual selected factory")
				}
			})
			before := factoryBuildRecords(t, f)
			actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			baseline := f.snapshot(t)
			reg := &fakeRegistry{}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() { f.state.SetRegistry(reg) })
			writerEntered := false
			f.store.SetMetaFault(func(op string) error {
				writerEntered = writerEntered || op == "factory-shuttle-build.before"
				return nil
			})
			reply := run("build 1")
			f.store.SetMetaFault(nil)
			if f.state.Mode() != ModeServing {
				t.Fatal("build should leave the engine serving", reply)
			}
			if tc.refusal != "" {
				if reply != tc.refusal+"\n" || writerEntered || reg.count() != 0 ||
					!reflect.DeepEqual(before, factoryBuildRecords(t, f)) || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
					t.Fatalf("expected a write-free refusal, got %q (writer entered %t)", reply, writerEntered)
				}
				return
			}
			child := landingShip(t, f, f.factory+1)
			after := f.snapshot(t)
			if reply != "" || !writerEntered || reg.count() == 0 || int(child.Governor) != tc.caller ||
				child.Owner != 1 || child.NextShip != baseline.StoredPlanet.Ships || after.StoredPlanet.Ships != child.Number ||
				after.StoredPlanet.Info[0].Resource != baseline.StoredPlanet.Info[0].Resource-child.BuildCost ||
				after.Star.AP != baseline.Star.AP || !reflect.DeepEqual(after.StoredPlanet, after.ActorPlanet) {
				t.Fatal("authorized build did not persist the expected result", reply)
			}
		})
	}
}

func TestLandedFactoryBuildShuttleColdAndSameTurnFuel(t *testing.T) {
	f := configuredLandedFactory(t, "s")
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		s := f.state
		star, planet := s.stars[f.star], s.planets[f.star][f.planet]
		star.AP[0], planet.Info[0].Fuel = 12, 30
		for _, err := range []error{f.store.PutStar(star), f.store.PutPlanet(planet)} {
			if err != nil {
				t.Error(err)
			}
		}
	})
	before := f.snapshot(t)
	if reply := f.command(t, "build"); reply != "" {
		t.Fatal(reply)
	}
	built := f.snapshot(t)
	if built.StoredPlanet.Ships != 78 || built.StoredPlanet.Info[0].Resource+landingShip(t, f, 78).BuildCost != before.StoredPlanet.Info[0].Resource {
		t.Fatal("new saved hull requires its saved head and full resource debit")
	}
	if reply := f.command(t, "load #78 f 1"); !strings.Contains(reply, "1 fuel transferred.") {
		t.Fatal("same-turn Shuttle fuel command did not complete", reply)
	}
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	if reply := f.command(t, "load #78 f"); !strings.Contains(reply, "19 fuel transferred.") {
		t.Fatal("immediate cold-open fuel command did not complete", reply)
	}
	if x := f.snapshot(t); x.StoredPlanet.Ships != 78 || x.StoredPlanet.Info[0].Resource != built.StoredPlanet.Info[0].Resource ||
		x.StoredPlanet.Info[0].Fuel != 10 || x.Star.AP[0] != 10 || landingShip(t, f, 78).Fuel != 20 {
		t.Fatal("wrong durable construction or transfer accounting after reopen")
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
}

func TestLandedFactoryBuildShuttlePendingBeforeWrite(t *testing.T) {
	f := configuredLandedFactory(t, "s")
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() { f.state.stars[f.star].AP[0]++ })
	expectPendingSurfaceAction(t, f, "build 2", "factory-shuttle-build.before", "Construction deferred")
	waitTransferSegment(t, f.actorEnrollmentFixture)
	if reply := f.command(t, "build 2"); reply != "" {
		t.Fatal("settled clock boundary did not admit production", reply)
	}
	if x := f.snapshot(t); x.StoredPlanet.Ships != 79 || !reflect.DeepEqual(x.ActorPlanet, x.StoredPlanet) {
		t.Fatal("settled build did not persist both linked output hulls")
	}
}

// Independently construct the expected saved result with legacy design and
// autoload calculations, plus sector-derived planet totals for the crew debit.
func expectedFactoryShuttleRecords(t *testing.T, f *factoryFixture, before map[string]string) map[string]string {
	t.Helper()
	planet, err := f.store.GetPlanet(f.star, f.planet)
	if err != nil || planet == nil {
		t.Fatal("missing saved planet", err)
	}
	r, err := f.store.GetRace(1)
	if err != nil || r == nil {
		t.Fatal("missing saved race", err)
	}
	star, factory := scrapStar(t, f), landingShip(t, f, f.factory)
	want := make(map[string]string, len(before)+2)
	for k, v := range before {
		want[k] = v
	}
	legacy := &State{cfg: f.cfg}
	for i, id := range []uint32{55, 40} {
		var sh model.Ship
		legacy.getfactshipDefaults(&sh, factory)
		sh.Number, sh.Tech, sh.Class = id, r.Tech, "Standard"
		sh.NextShip, planet.Ships = planet.Ships, id
		sh.WhatOrbits, sh.WhatDest, sh.Docked = model.LevelPlan, model.LevelPlan, true
		sh.StOrbits, sh.DestStar, sh.PNumOrbits, sh.DestPNum = f.star, f.star, f.planet, f.planet
		sh.XPos, sh.YPos, sh.LandX, sh.LandY = star.XPos+planet.XPos, star.YPos+planet.YPos, factory.LandX, factory.LandY
		var crew int
		var fuel float64
		autoloadAtPlanet(1, &sh, planet, planet.SectorAt(int(sh.LandX), int(sh.LandY)), &crew, &fuel)
		planet.Info[0].Resource -= sh.BuildCost
		legacy.initializeNewShip(1, 0, r, &sh, fuel, crew)
		want[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(id))] = factoryBuildJSON(t, &sh)
		delete(want, fmt.Sprintf("%x/%016x", db.BucketShipFree, 2-i))
	}
	populationTotals(planet)
	want[fmt.Sprintf("%x/%x", db.BucketPlanets, db.PlanetKey(f.star, f.planet))] = factoryBuildJSON(t, planet)
	return want
}

func TestLandedFactoryBuildShuttleRealProcessCrash(t *testing.T) {
	for _, stage := range []string{"write:1", "write:2", "write:3", "write:4", "write:5", "before-commit", "after-commit", "preinstall", "installed"} {
		t.Run(stage, func(t *testing.T) {
			f := configuredLandedFactory(t, "s")
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				r, planet, factory := s.races[0], s.planets[f.star][f.planet], s.ships[f.factory]
				r.Governor[0].Toggle.AutoLoad = true
				planet.Info[0].Fuel, planet.Info[0].Resource = 29, 2*factory.BuildCost
				planet.SectorAt(int(factory.LandX), int(factory.LandY)).Popn = 27
				populationTotals(planet)
				for _, err := range []error{f.store.PutRace(r), f.store.PutPlanet(planet), f.store.DeleteShip(40), f.store.DeleteShip(55)} {
					if err != nil {
						t.Error(err)
					}
				}
			})
			if err := f.state.Stop(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal(err)
			}
			schedule, err := f.store.GetSchedule()
			if err != nil || schedule == nil {
				t.Fatal("missing stopped schedule", err)
			}
			want := factoryBuildRecords(t, f)
			if stage == "after-commit" || stage == "preinstall" || stage == "installed" {
				want = expectedFactoryShuttleRecords(t, f, want)
			}
			killConstructionAt(t, f, "factory-shuttle-build."+stage, schedule.SavedAt)
			if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatal("cold store contained a partial hull, debit, root or allocator change after SIGKILL")
			}
			f.open(t)
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
		})
	}
}
