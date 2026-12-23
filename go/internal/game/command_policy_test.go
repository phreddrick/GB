package game

import (
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

// A missing target or wrong scope would also prevent a write. Check the
// authority refusal itself, plus the store and registry, to isolate admission.
func TestCommandRoleBeforeArguments(t *testing.T) {
	s, store, cfg := newTestEngine(t, true)
	registry := &fakeRegistry{}
	onActor(t, s, func() {
		s.SetRegistry(registry)
		cfg.Market = true
		activateFixtureGovernor(s.races[0], 1)
		s.races[0].Guest = true
	})
	before := digest(t, store)
	for _, tc := range []struct{ command, want string }{
		{"capi", "leader"}, {"decl war Absent", "leader"}, {"dump", "Guest races"},
		{"sell", "Guest races"}, {"bid 1 30", "Guest races"}, {"bid f", "Commodities Market"},
		{"dismount", "Mount which ship"}, {"technology", "scope must be a planet"},
	} {
		if got := runAdmissionCommand(t, s, 1, 1, tc.command); !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.command, got, tc.want)
		}
	}
	onActor(t, s, func() { s.races[0].Guest = false })
	if got := runAdmissionCommand(t, s, 1, 1, "dum"); !strings.Contains(got, "leader") {
		t.Errorf("dump before argument parsing: %q", got)
	}
	if digest(t, store) != before || registry.count() != 0 || s.Mode() != ModeServing {
		t.Fatal("unexpected durable, audience or mode effect")
	}
}

func TestCommandWhoGovernorVisibility(t *testing.T) {
	s, _, _ := newTestEngine(t, true)
	registry := &fakeRegistry{online: []net.SessionInfo{
		{PlayerNum: 1}, {PlayerNum: 2, Governor: 1}, {PlayerNum: 3, God: true}, {PlayerNum: 4},
	}}
	onActor(t, s, func() {
		s.SetRegistry(registry)
		other := fixtureRace(t, 2, "HiddenGovernor", "pw")
		activateFixtureGovernor(other, 1)
		other.Governor[1].Toggle.Invisible = true
		god := fixtureRace(t, 3, "Steward", "pw")
		god.God = true
		gone := fixtureRace(t, 4, "Inactive", "pw")
		gone.Governor[0].Active = false
		s.races = append(s.races[:1], other, god, gone)
	})
	for _, tc := range []struct {
		player    int
		seeHidden bool
	}{{1, false}, {2, true}, {3, true}} {
		out := runAdmissionCommand(t, s, tc.player, 0, "wh")
		if !strings.Contains(out, "Testers") || strings.Contains(out, "HiddenGovernor") != tc.seeHidden || strings.Contains(out, "Inactive") {
			t.Errorf("player %d roster: %q", tc.player, out)
		}
	}
}

func TestCommandAnnounceRejectsMismatchedScopeRecords(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	registry := &fakeRegistry{online: []net.SessionInfo{{PlayerNum: 1}, {PlayerNum: 2}}}
	onActor(t, s, func() {
		s.SetRegistry(registry)
		s.races[1] = fixtureRace(t, 2, "Neighbor", "pw")
		s.stars[0].SetInhabited(1)
		s.stars[0].SetInhabited(2)
		s.dirs[0][0] = model.Directory{Level: model.LevelShip, ShipNo: 5}
		s.dirs[1][0] = model.Directory{Level: model.LevelStar}
		s.ships[5] = &model.Ship{Number: 6, Alive: true, Owner: 1, WhatOrbits: model.LevelStar}
	})
	before := digest(t, store)
	if got := runAdmissionCommand(t, s, 1, 0, "announce fixture"); !strings.Contains(got, "star scope") {
		t.Errorf("stale sender: %q", got)
	}
	runAdmissionCommand(t, s, 2, 0, "announce fixture")
	if registry.count() != 0 || digest(t, store) != before {
		t.Fatal("mismatched ship record supplied an audience")
	}
}

func TestCommandGovernorGroundForces(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	reg := &fakeRegistry{}
	onActor(t, s, func() {
		s.SetRegistry(reg)
		activateFixtureGovernor(s.races[0], 1)
		s.stars[0].AP[0] = 4
		s.dirs[0][1] = model.Directory{Level: model.LevelPlan}
		s.races[1] = fixtureRace(t, 2, "Neighbor", "fixture")
		s.planet(0, 0).SectorAt(0, 0).Owner = 2
		s.ships[9] = &model.Ship{Number: 9, Owner: 2, Alive: true, Docked: true, WhatOrbits: model.LevelPlan}
		s.ships[10] = &model.Ship{Number: 10, Owner: 1, Alive: true, Docked: true, WhatOrbits: model.LevelPlan, Troops: 3}
	})
	before := digest(t, store)
	if got := runAdmissionCommand(t, s, 1, 1, "capture #9"); !strings.Contains(got, "govern this star") {
		t.Fatalf("wrong system: %q", got)
	}
	onActor(t, s, func() { s.stars[0].Governor[0] = 1 })
	if got := runAdmissionCommand(t, s, 1, 1, "capture #9"); !strings.Contains(got, "need a crewed ship") {
		t.Fatalf("unassigned boarding party: %q", got)
	}
	if got := runAdmissionCommand(t, s, 1, 1, "enslave 0,0"); !strings.Contains(got, "need troops") {
		t.Fatalf("unassigned troops: %q", got)
	}
	onActor(t, s, func() {
		if s.stars[0].AP[0] != 4 || s.planet(0, 0).SectorAt(0, 0).Owner != 2 || s.ships[9].Owner != 2 {
			t.Error("denial changed actor state")
		}
	})
	if digest(t, store) != before || reg.count() != 0 {
		t.Fatal("refusal wrote records or notified another player")
	}
	onActor(t, s, func() { s.ships[10].Governor = 1 })
	if got := runAdmissionCommand(t, s, 1, 1, "enslave 0,0"); !strings.Contains(got, "Enslaved") {
		t.Fatalf("assigned troops: %q", got)
	}
}

func TestCommandTelegramAudience(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	reg := &fakeRegistry{online: []net.SessionInfo{{PlayerNum: 2}}}
	onActor(t, s, func() {
		s.SetRegistry(reg)
		s.dirs[0][0] = model.Directory{Level: model.LevelStar}
		r := fixtureRace(t, 2, "Neighbors", "fixture")
		activateFixtureGovernor(r, 1)
		s.races[1] = r
		s.races[2] = fixtureRace(t, 3, "Elsewhere", "fixture")
		s.races[3] = fixtureRace(t, 4, "Former", "fixture")
		s.races[3].Dissolved = true
		s.stars[0].Name = "Fixture"
		s.stars[0].SetInhabited(2)
	})
	before := digest(t, store)
	for _, text := range []string{"send 2 2 Private", "send 2 -1 Private", "send 2 99999999999999999999999 Private", "send 4 Private"} {
		if got := runAdmissionCommand(t, s, 1, 0, text); !strings.Contains(got, "No such") {
			t.Fatalf("%s: %q", text, got)
		}
	}
	if reg.count() != 0 || digest(t, store) != before {
		t.Fatal("refused telegram changed inboxes, translation or live audience")
	}
	for _, tc := range []struct {
		cmd, reply string
		stores     [][2]int
		online     bool
	}{
		{"send 2 1 DirectMarker", "Message sent", [][2]int{{2, 1}}, false},
		{"send star Fixture StarMarker", "Stargram sent", [][2]int{{2, 1}}, true},
		{"telegram * GlobalMarker", "Broadcast sent", [][2]int{{2, 1}, {3, 0}}, true},
	} {
		marker := strings.Fields(tc.cmd)[len(strings.Fields(tc.cmd))-1]
		if got := runAdmissionCommand(t, s, 1, 0, tc.cmd); !strings.Contains(got, tc.reply) {
			t.Fatalf("%s: %q", tc.cmd, got)
		}
		if strings.Contains(reg.all(), marker) != tc.online {
			t.Fatalf("%s live audience: %q", marker, reg.all())
		}
		for p := 1; p <= 4; p++ {
			for g := 0; g <= 2; g++ {
				var want bool
				for _, pair := range tc.stores {
					if pair == [2]int{p, g} {
						want = true
					}
				}
				mail, err := store.ReadAndClearTelegrams(p, g)
				if err != nil || len(mail) > 1 || (len(mail) == 1) != want || want && !strings.Contains(mail[0], marker) {
					t.Fatalf("%s: incorrect inbox %d/%d (%v)", marker, p, g, err)
				}
			}
		}
	}
}

func TestCommandAssignedShipOperations(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	reg := &fakeRegistry{}
	onActor(t, s, func() {
		s.SetRegistry(reg)
		activateFixtureGovernor(s.races[0], 1)
		s.ships[5] = &model.Ship{Number: 5, Owner: 1, Alive: true, Active: true, Type: model.OtypeFactory, Name: "Original"}
		s.dirs[0][1] = model.Directory{Level: model.LevelShip, ShipNo: 5}
	})
	before := digest(t, store)
	for _, text := range []string{"name #5 Changed", "upgrade armor 10", "make p", "modify speed 2"} {
		if got := runAdmissionCommand(t, s, 1, 1, text); !strings.Contains(got, "not authorized to change this ship") {
			t.Errorf("%s: %q", text, got)
		}
	}
	if digest(t, store) != before || reg.count() != 0 {
		t.Fatal("unassigned ship selection wrote or broadcast")
	}
	onActor(t, s, func() {
		if s.ships[5].Name != "Original" {
			t.Error("unassigned rename changed actor ship")
		}
		s.ships[5].Governor = 1
	})
	if got := runAdmissionCommand(t, s, 1, 1, "name #5 MiXeD"); !strings.Contains(got, "renamed to 'MiXeD'") {
		t.Fatalf("assigned rename: %q", got)
	}
}

// Represent two successive legitimate logins of the same governor. The older
// credential alone cannot consume the live delivery or suppress the inbox.
type commandSessionRegistry struct {
	fakeRegistry
	identity net.Identity
}

func (r *commandSessionRegistry) DeliverPlayerMessage(text string, accept func(net.Identity) bool) bool {
	if !accept(r.identity) {
		return false
	}
	r.record(text)
	return true
}
func TestCommandTelegramValidatesCurrentSession(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	r := fixtureRace(t, 2, "Recipient", "fixture")
	reg := &commandSessionRegistry{}
	onActor(t, s, func() {
		s.races[1] = r
		s.dirs[0][0] = model.Directory{Level: model.LevelStar}
		s.SetRegistry(reg)
		reg.identity = net.Identity{PlayerNum: 2, Revision: authRevision(r, 0, false), ExpiresAt: s.now().Add(time.Hour).Unix()}
	})
	runAdmissionCommand(t, s, 1, 0, "send Recipient 0 BeforeRotation")
	if !strings.Contains(reg.all(), "BeforeRotation") {
		t.Fatal("current session did not receive its mail")
	}
	onActor(t, s, func() { r.Password = fixtureRace(t, 2, "Recipient", "replacement").Password })
	runAdmissionCommand(t, s, 1, 0, "send Recipient 0 AfterRotation")
	mail, err := store.ReadAndClearTelegrams(2, 0)
	if err != nil || len(mail) != 1 || !strings.Contains(mail[0], "AfterRotation") || strings.Contains(reg.all(), "AfterRotation") {
		t.Fatal("stale session received mail or suppressed its offline copy")
	}
}
