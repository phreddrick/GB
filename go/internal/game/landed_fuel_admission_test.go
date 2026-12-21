package game

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/phreddrick/GB/go/internal/model"
)

func newSurfaceConstructionFixture(t *testing.T) *factoryFixture {
	t.Helper()
	f, place := newCommandEnrollmentActor(t)
	fx := &factoryFixture{actorEnrollmentFixture: f, star: place.Star, planet: place.Planet, factory: 7}
	onEnrollmentActor(t, f, func() {
		r := f.state.races[0]
		r.God = false
		r.Tech = 200
		r.Governor[0].Toggle.AutoLoad = false

		// Widen the fixture planet so the exact reported build sector exists.
		p := f.state.planets[fx.star][fx.planet]
		const width, height = 8, 4
		sectors := make([]model.Sector, width*height)
		for i := range sectors {
			sectors[i] = model.Sector{Condition: model.SectorLand, Type: model.SectorLand, Fert: 47, Eff: 2}
		}
		for y := 0; y < int(p.MaxY); y++ {
			copy(sectors[y*width:], p.Sectors[y*int(p.MaxX):(y+1)*int(p.MaxX)])
		}
		p.MaxX, p.MaxY, p.Sectors = width, height, sectors
		sector := p.SectorAt(6, 2)
		sector.Owner, sector.Popn = 1, 30
		populationTotals(p)
		p.Info[0].Resource, p.Info[0].Fuel = 10000, 30

		star := f.state.stars[fx.star]
		star.AP[0] = 12
		for _, err := range []error{f.store.PutPlanet(p), f.store.PutStar(star), f.store.PutRace(r)} {
			if err != nil {
				t.Error(err)
			}
		}
	})
	if t.Failed() {
		t.FailNow()
	}
	repointTransferScope(t, fx)
	// The government ship already occupies #1. Real checked factory builds
	// reserve the preceding IDs so the probe uses the reported ship number.
	for i := 0; i < 5; i++ {
		if reply := fx.command(t, "build F 6,2"); reply != "" {
			t.Fatal(reply)
		}
	}
	return fx
}

func buildPendingSurfaceHull(t *testing.T, f *factoryFixture, kind model.ShipType) {
	t.Helper()
	// The legacy type-prefix form still creates the partial save these tests
	// cover. The exact colon form now uses the bounded transaction.
	if reply := f.command(t, fmt.Sprintf("build %clegacy 6,2", model.ShipLetters[kind])); reply != "" {
		t.Fatal(reply)
	}
	x := f.snapshot(t)
	hull := x.StoredShip
	if hull.Number != 7 || hull.Type != kind || !hull.Docked || hull.WhatOrbits != model.LevelPlan ||
		hull.LandX != 6 || hull.LandY != 2 || x.ActorPlanet.Ships != 7 ||
		x.StoredPlanet.Ships == 7 || hull.NextShip != x.StoredPlanet.Ships || !reflect.DeepEqual(hull, x.ActorShip) {
		t.Fatal("fixture must save the landed hull ahead of the planet head")
	}
}

func expectPendingSurfaceAction(t *testing.T, f *factoryFixture, command, writer, want string) {
	t.Helper()
	before := factoryBuildRecords(t, f)
	actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
	writerEntered := false
	f.store.SetMetaFault(func(op string) error {
		if op == writer {
			writerEntered = true
		}
		return nil
	})
	reply := f.command(t, command)
	f.store.SetMetaFault(nil)
	if !strings.Contains(reply, want) || !strings.Contains(reply, "retry after the next persisted turn.") || f.state.Mode() != ModeServing || writerEntered ||
		!reflect.DeepEqual(before, factoryBuildRecords(t, f)) || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
		t.Fatalf("%s must defer before writing, got %q", command, reply)
	}
}

func TestLandedFuelNewProbeDefersBeforeSegment(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	buildPendingSurfaceHull(t, f, model.OtypeProbe)
	expectPendingSurfaceAction(t, f, "load #7 f", "cargo.before", "Fuel transfer deferred")

	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	x := f.snapshot(t)
	if x.ActorPlanet.Ships == f.factory || x.ActorPlanet.Ships != x.StoredPlanet.Ships {
		t.Fatal("cold actor must load the saved head without the new probe")
	}
	expectPendingSurfaceAction(t, f, "load #7 f", "cargo.before", "Fuel transfer deferred")

	waitTransferSegment(t, f.actorEnrollmentFixture)
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	before := f.snapshot(t)
	if reply := f.command(t, "load #7 f"); !strings.Contains(reply, "20 fuel transferred.") || f.state.Mode() != ModeServing {
		t.Fatal("settled fuel transfer failed", reply)
	}
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	after := f.snapshot(t)
	if after.StoredShip.Fuel-before.StoredShip.Fuel != 20 ||
		int(before.StoredPlanet.Info[0].Fuel)-int(after.StoredPlanet.Info[0].Fuel) != 20 ||
		math.Abs(after.StoredShip.Mass-before.StoredShip.Mass-20*f.cfg.MassFuel) > 1e-9 ||
		int(before.Star.AP[0])-int(after.Star.AP[0]) != 1 || f.state.Mode() != ModeServing {
		t.Fatal("expected a durable 20-unit fuel transfer at one stellar AP")
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
}

func TestLandedFuelMissingProbeRejectsRecycledID(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	buildPendingSurfaceHull(t, f, model.OtypeProbe)
	// This is an explicitly malformed allocator fixture. The otherwise valid
	// saved orphan cannot simultaneously be a reusable ship number.
	hull, err := f.store.GetShip(f.factory)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteShip(f.factory); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutShip(hull); err != nil {
		t.Fatal(err)
	}
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	disk := factoryBuildRecords(t, f)
	writerEntered := false
	f.store.SetMetaFault(func(op string) error {
		if op == "cargo.before" {
			writerEntered = true
		}
		return nil
	})
	reply := f.command(t, "load #7 f")
	f.store.SetMetaFault(nil)
	if f.state.Mode() != ModeHalted || !strings.Contains(reply, "inconsistent world") ||
		writerEntered || !reflect.DeepEqual(disk, factoryBuildRecords(t, f)) {
		t.Fatalf("expected malformed membership to halt before the writer, got %q", reply)
	}
}

func TestSurfaceConstructionDefersFactoryActivation(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	if reply := f.command(t, "load 6 c"); !strings.Contains(reply, "is now 20.") {
		t.Fatal("load the settled factory before the sibling build", reply)
	}
	buildPendingSurfaceHull(t, f, model.OtypeProbe)
	expectPendingSurfaceAction(t, f, "order #6 on", "factory.before", "Factory activation deferred")

	waitTransferSegment(t, f.actorEnrollmentFixture)
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	f.factory = 6
	before := f.snapshot(t)
	if reply := f.command(t, "order #6 on"); !strings.Contains(reply, "Factory activated") || f.state.Mode() != ModeServing {
		t.Fatal("settled factory did not activate", reply)
	}
	after := f.snapshot(t)
	if !after.StoredShip.On || int(before.StoredPlanet.Info[0].Resource)-int(after.StoredPlanet.Info[0].Resource) != int(before.StoredShip.BuildCost)*2 ||
		after.Star.AP != before.Star.AP {
		t.Fatal("incorrect durable activation cost or AP")
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
}

func TestSurfaceConstructionDefersProbeLaunch(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	enableSurfaceConstructionAutoload(t, f)
	buildPendingSurfaceHull(t, f, model.OtypeProbe)
	expectPendingSurfaceAction(t, f, "launch #7", "surface-launch.before", "Launch deferred")

	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	expectPendingSurfaceAction(t, f, "launch #7", "surface-launch.before", "Launch deferred")

	waitTransferSegment(t, f.actorEnrollmentFixture)
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	before := f.snapshot(t)
	if reply := f.command(t, "launch #7"); !strings.Contains(reply, "launched from planet") || f.state.Mode() != ModeServing {
		t.Fatal("settled probe did not launch", reply)
	}
	after := f.snapshot(t)
	if after.StoredShip.Docked || after.StoredShip.Fuel >= before.StoredShip.Fuel ||
		int(before.Star.AP[0])-int(after.Star.AP[0]) != 1 {
		t.Fatal("settled Probe launch did not preserve its fuel and AP behavior")
	}
	disk, err := f.store.GetStar(f.star)
	if err != nil || disk.AP != after.Star.AP {
		t.Fatal("checked launch did not save the AP debit", err)
	}
}

func TestSurfaceConstructionDefersTelescopeAim(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	enableSurfaceConstructionAutoload(t, f)
	buildPendingSurfaceHull(t, f, model.OtypeGtele)
	expectPendingSurfaceAction(t, f, "order #7 aim .", "telescope.before", "Telescope aiming deferred")

	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	expectPendingSurfaceAction(t, f, "order #7 aim .", "telescope.before", "Telescope aiming deferred")

	waitTransferSegment(t, f.actorEnrollmentFixture)
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	if reply := f.command(t, "order #7 aim ."); !strings.Contains(reply, "Aimed at") || f.state.Mode() != ModeServing {
		t.Fatal("settled ground telescope did not aim", reply)
	}
	aim := f.snapshot(t).StoredShip.Special.AimedAt
	if aim == nil || aim.Level != model.LevelPlan || aim.StarNum != f.star || aim.PlanetNum != f.planet {
		t.Fatal("settled aim was not saved at the chosen target")
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
}

func enableSurfaceConstructionAutoload(t *testing.T, f *factoryFixture) {
	t.Helper()
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		race := f.state.races[0]
		race.Governor[0].Toggle.AutoLoad = true
		if err := f.store.PutRace(race); err != nil {
			t.Error(err)
		}
	})
	if t.Failed() {
		t.FailNow()
	}
}

func TestSurfaceConstructionCannotMaskAnotherMissingHull(t *testing.T) {
	for _, tc := range []struct {
		kind    model.ShipType
		command string
		writer  string
	}{
		{model.OtypeProbe, "load #6 f", "cargo.before"},
		{model.OtypeProbe, "launch #6", "surface-launch.before"},
		{model.OtypeFactory, "order #6 on", "factory.before"},
		{model.OtypeAFV, "walk #6 6", "walk.before"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			f := newSurfaceConstructionFixture(t)
			buildPendingSurfaceHull(t, f, model.OtypeProbe)
			// Keep #7 as a valid pending prepend. Deliberately remove the
			// unrelated #6 from both lists without retiring its record.
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				pending := f.state.ships[7]
				orphan := f.state.ships[6]
				saved, err := f.store.GetPlanet(f.star, f.planet)
				if err != nil || saved.Ships != orphan.Number || pending.NextShip != orphan.Number {
					t.Error("unexpected fixture chain", err)
					return
				}
				saved.Ships = orphan.NextShip
				pending.NextShip = saved.Ships
				orphan.Type, orphan.Popn, orphan.MaxSpeed = tc.kind, 1, 1
				orphan.Mass = f.state.getMass(orphan)
				for _, err := range []error{f.store.PutPlanet(saved), f.store.PutShip(pending), f.store.PutShip(orphan)} {
					if err != nil {
						t.Error(err)
					}
				}
				proven, err := f.state.pendingSurfaceBuild(pending, true)
				if err != nil || !proven {
					t.Error("fixture must independently prove #7 as a valid pending prepend", err)
				}
			})
			if t.Failed() {
				t.FailNow()
			}
			disk := factoryBuildRecords(t, f)
			actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			writerEntered := false
			f.store.SetMetaFault(func(op string) error {
				if op == tc.writer {
					writerEntered = true
				}
				return nil
			})
			reply := f.command(t, tc.command)
			f.store.SetMetaFault(nil)
			if f.state.Mode() != ModeHalted || !strings.Contains(reply, "halted") || writerEntered ||
				!reflect.DeepEqual(disk, factoryBuildRecords(t, f)) || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
				t.Fatalf("a valid pending head masked the unrelated orphan: %q", reply)
			}
		})
	}
}

func TestLegacySurfaceLaunchAllowsLinkedWreck(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	enableSurfaceConstructionAutoload(t, f)
	buildPendingSurfaceHull(t, f, model.OtypeProbe)
	waitTransferSegment(t, f.actorEnrollmentFixture)

	const victim = 6
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		// Model the linked actor-only wreck left by legacy fire. Leave
		// location, identity, and the persisted live row as they were.
		hull := f.state.ships[victim]
		hull.Alive, hull.Notified, hull.Damage, hull.WhoKilled = false, false, 100, 1
	})
	saved, err := f.store.GetShip(victim)
	if err != nil || saved == nil || !saved.Alive {
		t.Fatal("expected a linked actor-only wreck", err)
	}
	expectPendingSurfaceAction(t, f, "launch #7", "surface-launch.before", "Launch deferred")
	before := f.snapshot(t)
	if reply := f.command(t, "launch #7 ignored"); !strings.Contains(reply, "launched from planet") || f.state.Mode() != ModeServing {
		t.Fatal("legacy launch did not tolerate the linked wreck", reply)
	}
	after := f.snapshot(t)
	unchanged, err := f.store.GetShip(victim)
	if err != nil || !reflect.DeepEqual(unchanged, saved) || after.StoredShip.Docked ||
		after.StoredShip.Fuel >= before.StoredShip.Fuel || int(before.Star.AP[0])-int(after.Star.AP[0]) != 1 {
		t.Fatal("launch did not preserve the wreck and normal fuel/AP behavior", err)
	}
}

func TestSurfaceConstructionBatchProbeFuelAndLaunch(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	if reply := f.command(t, "build :legacy 6,2 2"); reply != "" {
		t.Fatal(reply)
	}
	f.factory = 8
	before := f.snapshot(t)
	if before.ActorPlanet.Ships != 8 || before.StoredShip.NextShip != 7 || before.StoredPlanet.Ships != 6 {
		t.Fatal("expected two new probes ahead of the saved planet head")
	}
	for _, phase := range []string{"running actor", "cold open"} {
		t.Log(phase)
		expectPendingSurfaceAction(t, f, "load #8 f", "cargo.before", "Fuel transfer deferred")
		expectPendingSurfaceAction(t, f, "load #7 f", "cargo.before", "Fuel transfer deferred")
		expectPendingSurfaceAction(t, f, "launch #8", "surface-launch.before", "Launch deferred")
		if phase == "running actor" {
			reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
			repointTransferScope(t, f)
		}
	}
	waitTransferSegment(t, f.actorEnrollmentFixture)
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	before = f.snapshot(t)
	if reply := f.command(t, "load #8 f"); !strings.Contains(reply, "20 fuel transferred.") {
		t.Fatal(reply)
	}
	after := f.snapshot(t)
	if after.StoredShip.Fuel != 20 || int(before.Star.AP[0])-int(after.Star.AP[0]) != 1 ||
		int(before.StoredPlanet.Info[0].Fuel)-int(after.StoredPlanet.Info[0].Fuel) != 20 {
		t.Fatal("incorrect fuel, stock, or AP after the batch persisted")
	}
	if reply := f.command(t, "launch #8"); !strings.Contains(reply, "launched from planet") || f.state.Mode() != ModeServing {
		t.Fatal(reply)
	}
}

func TestSurfaceConstructionSequentialBuildsDeferActions(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	if reply := f.command(t, "load 6 c"); !strings.Contains(reply, "is now 20.") {
		t.Fatal(reply)
	}
	for _, kind := range []model.ShipType{model.OtypeProbe, model.OtypePlow} {
		if reply := f.command(t, fmt.Sprintf("build %clegacy 6,2", model.ShipLetters[kind])); reply != "" {
			t.Fatal(reply)
		}
	}
	enableSurfaceConstructionAutoload(t, f)
	if reply := f.command(t, fmt.Sprintf("build %c 6,2", model.ShipLetters[model.OtypeGtele])); reply != "" {
		t.Fatal(reply)
	}
	expectPendingSurfaceAction(t, f, "order #6 on", "factory.before", "Factory activation deferred")
	expectPendingSurfaceAction(t, f, "load #6 r", "cargo.before", "Cargo transfer deferred")
	for _, phase := range []string{"running actor", "cold open"} {
		t.Log(phase)
		expectPendingSurfaceAction(t, f, "load 8 c", "population.before", "Population transfer deferred")
		expectPendingSurfaceAction(t, f, "order #9 aim .", "telescope.before", "Telescope aiming deferred")
		if phase == "running actor" {
			reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
			repointTransferScope(t, f)
		}
	}
	waitTransferSegment(t, f.actorEnrollmentFixture)
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	if reply := f.command(t, "order #9 aim ."); !strings.Contains(reply, "Aimed at") {
		t.Fatal(reply)
	}
	if reply := f.command(t, "order #6 on"); !strings.Contains(reply, "Factory activated") {
		t.Fatal(reply)
	}
	if reply := f.command(t, "load #6 r"); !strings.Contains(reply, "50 resources transferred.") {
		t.Fatal(reply)
	}
	f.factory = 8
	before := f.snapshot(t)
	want := min(int(before.StoredPlanet.SectorAt(6, 2).Popn), int(before.StoredShip.MaxCrew))
	if reply := f.command(t, "load 8 c"); want <= 0 || !strings.Contains(reply, fmt.Sprintf("is now %d.", want)) || f.state.Mode() != ModeServing {
		t.Fatal("settled crew transfer failed", reply)
	}
	after := f.snapshot(t)
	if int(after.StoredShip.Popn) != want || int(before.StoredPlanet.SectorAt(6, 2).Popn)-int(after.StoredPlanet.SectorAt(6, 2).Popn) != want ||
		after.Star.AP != before.Star.AP {
		t.Fatal("sequential build did not settle to an AP-free, conservative crew transfer")
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
}

func TestLandedFuelBatchRejectsCompetingPredecessor(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	if reply := f.command(t, "build :legacy 6,2 2"); reply != "" {
		t.Fatal(reply)
	}
	// An otherwise detached hull also claims the batch's second link.
	// No alternate root is needed for this fork to fail proof.
	peer, err := f.store.GetShip(8)
	if err != nil {
		t.Fatal(err)
	}
	peer.Number = 9
	if err := f.store.PutShip(peer); err != nil {
		t.Fatal(err)
	}
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	repointTransferScope(t, f)
	disk := factoryBuildRecords(t, f)
	if reply := f.command(t, "load #8 f"); f.state.Mode() != ModeHalted ||
		!strings.Contains(reply, "inconsistent world") || !reflect.DeepEqual(disk, factoryBuildRecords(t, f)) {
		t.Fatalf("expected the malformed batch to halt without writing, got %q", reply)
	}
}
