package game

import (
	"strings"
	"testing"

	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func TestCommandAuthorityInactiveGovernorCannotToggle(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	before := digest(t, store)
	if got := runAdmissionCommand(t, s, 1, 1, "toggle autoload"); !strings.Contains(got, "Invalid command authority") {
		t.Errorf("inactive governor reached toggle: %q", got)
	}
	onActor(t, s, func() {
		if s.races[0].Governor[1].Toggle.AutoLoad {
			t.Error("inactive governor changed actor-owned toggle")
		}
	})
	if digest(t, store) != before {
		t.Error("inactive governor changed persisted records")
	}
}

func TestCommandAuthoritySelectedOrdersRespectAssignment(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	onActor(t, s, func() {
		s.races[0].Governor[1].Active = true
		ship := &model.Ship{Number: 1, Owner: 1, Governor: 0, Type: model.StypeShuttle, Alive: true, Active: true, Popn: 1, Speed: 1, Fuel: 4, WhatOrbits: model.LevelStar}
		s.ships[1] = ship
		s.stars[0].AP[0] = 5
		if err := store.PutShip(ship); err != nil {
			t.Error(err)
		}
	})
	before := digest(t, store)
	runAdmissionCommand(t, s, 1, 1, "order #1 speed 0")
	for _, text := range []string{"jettison #1 f 1", "load #1 f 1", "unload #1 f 1", "mount #1", "unmount #1"} {
		if got := runAdmissionCommand(t, s, 1, 1, text); got != "" {
			t.Errorf("unassigned command reached selected ship: %s returned %q", text, got)
		}
	}
	onActor(t, s, func() {
		if s.ships[1].Speed != 1 {
			t.Error("subordinate changed an unassigned ship")
		}
	})
	if digest(t, store) != before {
		t.Error("subordinate changed durable ship records")
	}
	runAdmissionCommand(t, s, 1, 0, "order #1 speed 0")
	onActor(t, s, func() {
		if s.ships[1].Speed != 0 {
			t.Error("leader could not order own ship")
		}
	})
}

func TestCommandAuthorityMessageScopes(t *testing.T) {
	s, _, _ := newTestEngine(t, true)
	registry := &fakeRegistry{online: []net.SessionInfo{
		{PlayerNum: 1}, {PlayerNum: 1, Governor: 1}, {PlayerNum: 1, Governor: 1},
		{PlayerNum: 2}, {PlayerNum: 2, Governor: 1}, {PlayerNum: 3},
	}}
	other := fixtureRace(t, 2, "Other", "fixture-password")
	onActor(t, s, func() {
		s.SetRegistry(registry)
		s.races[0].Governor[1].Active = true
		s.races[1] = other
		s.stars[0].SetInhabited(1)
		s.stars[0].SetInhabited(2)
		s.dirs[0][0] = model.Directory{Level: model.LevelPlan}
		s.dirs[0][1] = model.Directory{Level: model.LevelShip, StarNum: 255, ShipNo: 1}
		s.ships[1] = &model.Ship{Number: 1, Alive: true, Owner: 1, WhatOrbits: model.LevelStar}
		s.dirs[1][0] = model.Directory{Level: model.LevelStar}
	})
	runAdmissionCommand(t, s, 1, 0, "announce from planet")
	if got := registry.all(); got != "gov:1/1:[Testers announces]: from planet\n\ngov:2/0:[Testers announces]: from planet\n" {
		t.Fatalf("planet/ship scope audience: %q", got)
	}
	onActor(t, s, func() {
		s.ships[1].Alive = false
		other.Governor[0].Toggle.Gag = true
	})
	if got := runAdmissionCommand(t, s, 1, 1, "announce stale ship"); !strings.Contains(got, "Choose a star scope") {
		t.Errorf("stale ship scope: %q", got)
	}
	runAdmissionCommand(t, s, 1, 0, "broadcast explicit global")
	if got := registry.all(); !strings.HasSuffix(got, "gov:1/1:[Testers broadcasts]: explicit global\n") || registry.count() != 3 {
		t.Errorf("global audience: %q", got)
	}
}

func TestCommandAuthorityHistoricalAmbiguities(t *testing.T) {
	for _, word := range strings.Fields("a an b bl ca cap ce d de di dis e ex f fi l la ma mo or p po pr pro r re s sc se sh t te tec to tr u un v w") {
		if got := resolvePlayerCommand(word + " arguments"); got.label != "ambiguous" || got.spec != nil {
			t.Errorf("%q selected %q", word, got.label)
		}
	}
}

func TestCommandAuthorityPlanetRenameRequiresGod(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	onActor(t, s, func() {
		s.dirs[0][0] = model.Directory{Level: model.LevelPlan}
		s.stars[0].AP[0] = 3
	})
	before := digest(t, store)
	if got := runAdmissionCommand(t, s, 1, 0, "name planet Fixture"); !strings.Contains(got, "God privilege") {
		t.Errorf("ordinary race reached planet rename: %q", got)
	}
	if digest(t, store) != before {
		t.Error("ordinary race changed durable planet name")
	}
	onActor(t, s, func() {
		if s.stars[0].AP[0] != 3 {
			t.Error("refusal spent AP")
		}
		s.races[0].God = true
	})
	if got := runAdmissionCommand(t, s, 1, 0, "name race Fixture"); !strings.Contains(got, "Usage:") || digest(t, store) != before {
		t.Fatalf("unsupported target changed the planet or its AP: %q", got)
	}
	if got := runAdmissionCommand(t, s, 1, 0, "name planet Fixture"); !strings.Contains(got, "renamed to Fixture") {
		t.Errorf("God could not rename a planet: %q", got)
	}
}
