package game

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/model"
)

// Exercise the same build and order dispatcher used by a player. Give an
// ordinary builder full crew/fuel and a repeatable sector with room to improve.
func specialSurfaceFixture(t *testing.T) *factoryFixture {
	t.Helper()
	f := newFactoryBuildFixture(t, false)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		r := f.state.races[0]
		r.Pods = true
		r.Governor[0].Toggle.AutoLoad = true
		r.LikesBest = model.SectorLand
		r.Likes[model.SectorForest] = 1
		p := f.state.planets[f.star][f.planet]
		sec := p.SectorAt(0, 0)
		sec.Type, sec.Condition, sec.Popn, sec.Owner, sec.Fert, sec.Eff = model.SectorForest, model.SectorForest, 100, 1, 30, 0
		p.Info[0].Fuel = 1000
		populationTotals(p)
		for _, err := range []error{f.store.PutRace(r), f.store.PutPlanet(p)} {
			if err != nil {
				t.Error(err)
			}
		}
	})
	return f
}

func TestCR28SurfaceDevices(t *testing.T) {
	for _, kind := range []model.ShipType{model.OtypeTerra, model.OtypePlow} {
		t.Run(model.ShipNames[kind], func(t *testing.T) {
			f := specialSurfaceFixture(t)
			if text := f.command(t, fmt.Sprintf("build %c 0,0", model.ShipLetters[kind])); text != "" {
				t.Fatal(text)
			}
			sh := landingShip(t, f, 78)
			if sh.On || sh.Class != "5" || sh.Popn != sh.MaxCrew || sh.Damage != 0 {
				t.Fatalf("unexpected starting orders or crew: %+v", sh)
			}
			if err := f.state.TriggerSegment(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal(err)
			}
			before := f.snapshot(t).StoredPlanet.SectorAt(0, 0)
			f.command(t, "order #78 on")
			if !landingShip(t, f, 78).On {
				t.Fatal("switch did not take effect")
			}
			if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal(err)
			}
			after := f.snapshot(t).StoredPlanet.SectorAt(0, 0)
			got := landingShip(t, f, 78)
			if after.Type != before.Type || got.LandX != 0 || got.LandY != 0 {
				t.Fatal("base terrain or stationary path changed")
			}
			switch kind {
			case model.OtypeTerra:
				if after.Condition != model.SectorLand || got.Fuel != sh.Fuel-float64(f.cfg.FuelCostTerra) {
					t.Fatalf("terraform condition %d -> %d, fuel %v -> %v", before.Condition, after.Condition, sh.Fuel, got.Fuel)
				}
			case model.OtypePlow:
				if after.Fert < before.Fert+10 || after.Condition != before.Condition || got.Fuel != sh.Fuel-float64(f.cfg.FuelCostPlow) {
					t.Fatalf("plow fertility %d -> %d, fuel %v -> %v", before.Fert, after.Fert, sh.Fuel, got.Fuel)
				}
			}
			f.restart(t)
			if !reflect.DeepEqual(landingShip(t, f, 78).Special, model.ShipSpecial{Terraform: &model.TerraformSpecial{}}) || !reflect.DeepEqual(after, f.snapshot(t).StoredPlanet.SectorAt(0, 0)) {
				t.Fatal("device or sector lost at cold reopen")
			}
		})
	}
}

func TestCR28BuiltPodDecay(t *testing.T) {
	f := specialSurfaceFixture(t)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() { f.state.cfg.MovesPerUpdate = 1; f.state.cfg.PodDecay = 1 })
	f.command(t, "build p 0,0 2")
	if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{78, 79} {
		sh := landingShip(t, f, id)
		if !sh.Alive || sh.Special.Pod == nil || *sh.Special.Pod != (model.PodSpecial{Decay: 1}) {
			t.Fatalf("pod #%d after first tick: %+v", id, sh.Special.Pod)
		}
	}
	f.restart(t)
	if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{78, 79} {
		sh, err := f.store.GetShip(id)
		if err != nil || (sh != nil && sh.Alive) {
			t.Fatalf("pod #%d survived decay across restart: %v", id, err)
		}
	}
}

// Direct builds can be authorized by a God even for restricted types. This
// checks construction, independent of whether an ordinary race can build each
// type on a planet. C Getship/Getfactship zero the entire union first.
func TestCR28PersistedConstructionDefaults(t *testing.T) {
	f := newFactoryBuildFixture(t, false)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		f.state.races[0].God = true
		p := f.state.planets[f.star][f.planet]
		p.Conditions[model.AtmosToxic] = 7
	})
	aim := model.ShipSpecial{AimedAt: &model.AimedAtSpecial{}}
	timer := model.ShipSpecial{Timer: &model.TimerSpecial{}}
	cursor := model.ShipSpecial{Terraform: &model.TerraformSpecial{}}
	expected := map[model.ShipType]model.ShipSpecial{
		model.StypePod: {Pod: &model.PodSpecial{}}, model.OtypeTerra: cursor, model.OtypePlow: cursor,
		model.StypeMirror: aim, model.OtypeStele: aim, model.OtypeGtele: aim, model.OtypeTract: aim,
		model.OtypeCanist: timer, model.OtypeGreen: timer, model.StypeMissile: {Impact: &model.ImpactSpecial{}},
		model.StypeMine: {Trigger: &model.TriggerSpecial{Radius: 100}}, model.OtypeTransDev: {Transport: &model.TransportSpecial{}},
		model.OtypeVN: {Mind: &model.MindSpecial{Progenitor: 1, Generation: 1, Busy: true}}, model.OtypeBers: {Mind: &model.MindSpecial{Progenitor: 1}},
		model.OtypeToxWC: {Waste: &model.WasteSpecial{Toxic: 7}},
	}
	for kind := model.ShipType(0); kind < model.NumShipTypes; kind++ {
		cmd := fmt.Sprintf("build %c 0,0", model.ShipLetters[kind])
		if reply := f.command(t, cmd); reply != "" {
			t.Fatalf("%s: %q", cmd, reply)
		}
		sh := landingShip(t, f, 78+uint32(kind))
		if sh.Type != kind || !reflect.DeepEqual(sh.Special, expected[kind]) {
			t.Errorf("%s special: %s, want %s", cmd, factoryBuildJSON(t, sh.Special), factoryBuildJSON(t, expected[kind]))
		}
	}
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		for kind := model.ShipType(0); kind < model.NumShipTypes; kind++ {
			sh := f.state.ships[78+uint32(kind)]
			if sh == nil || sh.Type != kind || !reflect.DeepEqual(sh.Special, expected[kind]) {
				t.Errorf("cold open lost %s defaults", model.ShipNames[kind])
			}
		}
	})
}

func TestCR28AtomicCargoMirrors(t *testing.T) {
	f := starCargoFixture(t, 3000, true, 41)
	f.command(t, "build M 2")
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		first, second := f.state.ships[41], f.state.ships[78]
		if first == nil || second == nil || first.Special.AimedAt == nil || second.Special.AimedAt == nil || first.Special.AimedAt == second.Special.AimedAt {
			t.Error("expected independent aim state on reused and appended hulls")
		}
	})
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	for _, id := range []uint32{41, 78} {
		sh := landingShip(t, f, id)
		if sh.Type != model.StypeMirror || !reflect.DeepEqual(sh.Special, model.ShipSpecial{AimedAt: &model.AimedAtSpecial{}}) {
			t.Fatalf("mirror %d has no durable default aim", id)
		}
	}
	star := scrapStar(t, f)
	if star.Ships != 78 || landingShip(t, f, 78).NextShip != 41 || landingShip(t, f, 41).NextShip != 77 {
		t.Fatal("atomic batch chain lost")
	}
}

func TestCR28FactoryBuildBerserkers(t *testing.T) {
	f := newFactoryBuildFixture(t, false)
	f.command(t, "cs #77")
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		r := f.state.races[0]
		r.God = true
		b := f.state.ships[77]
		b.BuildType = uint16(model.OtypeBers)
		b.On = true
		if err := f.store.PutShip(b); err != nil {
			t.Error(err)
		}
	})
	f.command(t, "build 2")
	for _, id := range []uint32{78, 79} {
		sh := landingShip(t, f, id)
		if sh.Type != model.OtypeBers || !reflect.DeepEqual(sh.Special, model.ShipSpecial{Mind: &model.MindSpecial{}}) {
			t.Fatalf("factory product %d must start with a zero mind", id)
		}
	}
}

func TestCR28PodWarming(t *testing.T) {
	f := newCargoBuildFixture(t, false, model.LevelStar)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		// A Cargo ship may only build a pod here via the God build permission.
		f.state.races[0].God = true
		f.state.cfg.MovesPerUpdate = 2
		f.state.cfg.PodThreshold = 5
		f.state.stars[f.star].Temperature = 10
		f.state.cfg.SporeSuccessRate = 100
	})
	f.command(t, "build p")
	if err := f.state.TriggerSegment(ctxT(t, 10*time.Second)); err != nil {
		t.Fatal(err)
	}
	sh := landingShip(t, f, 78)
	if !sh.Alive || sh.Special.Pod == nil || *sh.Special.Pod != (model.PodSpecial{Temperature: 5}) {
		t.Fatalf("star pod did not warm: %+v", sh.Special.Pod)
	}
	f.restart(t)
	if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
		t.Fatal(err)
	}
	sh, err := f.store.GetShip(78)
	if err != nil || (sh != nil && sh.Alive) {
		t.Fatal("star pod survived threshold", err)
	}
	reports, err := f.store.ReadAndClearTelegrams(1, 0)
	if err != nil || !strings.Contains(strings.Join(reports, "\n"), "meta-colony established") {
		t.Fatalf("missing infection report for guaranteed fixture roll: %v %v", reports, err)
	}
}

func TestCR28TerraformMoveAndStop(t *testing.T) {
	f := specialSurfaceFixture(t)
	f.command(t, "build T 0,0")
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		p := f.state.planets[f.star][f.planet]
		target := p.SectorAt(1, 0)
		target.Condition, target.Type = model.SectorForest, model.SectorForest
		if err := f.store.PutPlanet(p); err != nil {
			t.Error(err)
		}
	})
	f.command(t, "order #78 move 6s")
	f.command(t, "order #78 on")
	if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
		t.Fatal(err)
	}
	sh := landingShip(t, f, 78)
	p := f.snapshot(t).StoredPlanet
	if sh.LandX != 1 || sh.LandY != 0 || sh.Special.Terraform == nil || sh.Special.Terraform.Index != 1 ||
		p.SectorAt(0, 0).Condition != model.SectorForest || p.SectorAt(1, 0).Condition != model.SectorLand || p.SectorAt(1, 0).Type != model.SectorForest {
		t.Fatal("program did not move east before changing the destination condition")
	}
	f.restart(t)
	if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
		t.Fatal(err)
	}
	after := landingShip(t, f, 78)
	if after.On || after.LandX != 1 || after.Fuel != sh.Fuel {
		t.Fatal("stop instruction did not survive restart")
	}
}

func TestCR28BuiltAtmosphereTimers(t *testing.T) {
	for _, letter := range []string{"g", "h"} {
		t.Run(letter, func(t *testing.T) {
			f := newCargoBuildFixture(t, false, model.LevelPlan)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() { f.state.races[0].God = true; f.state.cfg.Dissipate = 2 })
			f.command(t, "build "+letter)
			sh := landingShip(t, f, 78)
			if sh.Docked || sh.Special.Timer == nil || sh.Special.Timer.Count != 0 {
				t.Fatal("expected fresh orbiting device with zero timer")
			}
			if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal(err)
			}
			if sh = landingShip(t, f, 78); sh.Special.Timer == nil || sh.Special.Timer.Count != 1 {
				t.Fatal("timer did not tick")
			}
			f.restart(t)
			if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal(err)
			}
			sh, err := f.store.GetShip(78)
			if err != nil || (sh != nil && sh.Alive) {
				t.Fatal("timer did not expire", err)
			}
		})
	}
}

func TestCR28HeldBuildSpecial(t *testing.T) {
	f := newProbeFixture(t, false)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		f.state.races[0].God = true // allow the restricted designs in a Carrier for this fixture
		b := f.state.ships[77]
		b.MaxHanger = 2000
		if err := f.store.PutShip(b); err != nil {
			t.Error(err)
		}
	})
	f.command(t, "build w")
	f.command(t, "build V 2")
	waste := landingShip(t, f, 78)
	if waste.WhatOrbits != model.LevelShip || waste.DestShipNo != 77 || !reflect.DeepEqual(waste.Special, model.ShipSpecial{Waste: &model.WasteSpecial{}}) {
		t.Fatal("a held container must start empty")
	}
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		a, b := f.state.ships[79], f.state.ships[80]
		if a == nil || b == nil || a.Special.Mind == nil || b.Special.Mind == nil || a.Special.Mind == b.Special.Mind ||
			*a.Special.Mind != (model.MindSpecial{Progenitor: 1}) || *a.Special.Mind != *b.Special.Mind {
			t.Error("direct Berserker builds must have independent racial minds")
		}
	})
}
