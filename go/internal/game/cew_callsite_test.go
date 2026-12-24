package game

import (
	"fmt"
	"strings"
	"testing"

	"github.com/phreddrick/GB/go/internal/model"
)

// Use the specified first percentile for the CEW accuracy roll. Subsequent
// high draws avoid random critical hits and make armour rejection observable.
type cewRoll struct{ first int }

func (r *cewRoll) Intn(n int) int {
	if r.first != 0 {
		if n != 100 {
			panic("expected CEW accuracy roll")
		}
		v := r.first - 1
		r.first = 0
		return v
	}
	return n - 1
}

func (*cewRoll) Float64() float64 { return 0.999999999 }

func cewShips() (*model.Ship, *model.Ship) {
	from := &model.Ship{Number: 1, Owner: 1, Race: 1, Type: model.StypeCruiser,
		Alive: true, Active: true, On: true, Mounted: true, Mode: true,
		WhatOrbits: model.LevelStar, Tech: 98, CEW: 40, CEWRange: 300, Fuel: 500,
		Primary: 1, Guns: model.GunPrimary, PrimType: caliberMedium, Size: 40, Mass: 100}
	to := &model.Ship{Number: 2, Owner: 2, Race: 2, Type: model.StypeCruiser,
		Alive: true, Active: true, WhatOrbits: model.LevelStar, XPos: 300, Tech: 1, Size: 40}
	return from, to
}

// CR-27. Reference results from shoot_ship_to_ship in source/shootblast.c.
// At tech 98 the outer gun range is 2000. Raw hits and the capped radiation
// dose are deliberately checked separately, including beyond 100 hits.
func TestCEWCallSite(t *testing.T) {
	for _, tc := range []struct {
		name             string
		strength         int
		distance         float64
		tuning           uint16
		roll, hits, dose int
	}{
		{"zero strength", 0, 300, 300, 0, 0, -1},
		{"unit strength", 1, 300, 300, 0, 1, 1},
		{"two", 2, 300, 300, 0, 2, 2},
		{"five", 5, 300, 300, 0, 5, 5},
		{"twenty", 20, 300, 300, 0, 20, 20},
		{"max command strength", 127, 300, 300, 0, 127, 100},
		{"zero tuning point blank", 20, 0, 0, 0, 20, 20},
		{"zero tuning miss", 20, 1, 0, 0, 0, 0},
		{"boundary roll hits", 20, 330, 300, 60, 20, 20},
		{"boundary roll misses", 20, 330, 300, 61, 0, 0},
		{"outer range miss", 20, 2000, 300, 0, 0, 0},
		{"outer range inclusive", 20, 2000, 2000, 0, 20, 20},
		{"beyond outer range", 20, 2001, 2001, 0, 0, -1},
		{"max stored tuning", 20, 300, 65535, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := goldenState()
			s.testRandom = &cewRoll{first: tc.roll}
			s.stars = []*model.Star{{Name: "Sol"}}
			from, to := cewShips()
			from.CEWRange, to.XPos = tc.tuning, tc.distance
			var long, short string
			got := s.shootShipToShip(from, to, tc.strength, 1, 0, &long, &short)
			if got != tc.dose || int(to.Rad) != max(0, tc.dose) {
				t.Fatalf("dose %d, stored rad %d; want %d: %s", got, to.Rad, tc.dose, long)
			}
			if tc.dose < 0 {
				if long != "" || short != "" {
					t.Fatal("illegal attack reported as fired")
				}
			} else if !strings.Contains(long, fmt.Sprintf("Hits: %d\n", tc.hits)) {
				t.Fatalf("expected %d raw hits: %s", tc.hits, long)
			}
		})
	}
}

func TestCEWHullAndArmor(t *testing.T) {
	for _, tc := range []struct {
		radiation bool
		armor     uint8
		want      int
	}{
		{false, 0, 40}, {false, 10, 0}, {true, 10, 0},
	} {
		s := goldenState()
		s.testRandom = &cewRoll{}
		s.stars = []*model.Star{{Name: "Sol"}}
		from, to := cewShips()
		from.Mode, to.Armor = tc.radiation, tc.armor
		var long, short string
		got := s.shootShipToShip(from, to, 20, 1, 0, &long, &short)
		if got != tc.want || int(to.Damage) != tc.want || to.Rad != 0 {
			t.Fatalf("radiation %v armor %d: result %d damage %d rad %d: %s", tc.radiation, tc.armor, got, to.Damage, to.Rad, long)
		}
	}
}

func TestCEWDispatch(t *testing.T) {
	s, _, _ := newTestEngine(t, true)
	from, to := cewShips()
	from.Governor = 1
	// Maximum uint8 rating: C integer division leaves an odd unit of fuel.
	from.CEW, from.Tech = 255, 600
	onActor(t, s, func() {
		activateFixtureGovernor(s.races[0], 1)
		activateFixtureGovernor(s.races[0], 2)
		s.races[1] = fixtureRace(t, 2, "Other", "fixture")
		s.ships[from.Number], s.ships[to.Number] = from, to
		s.stars[0].AP[0] = 2
	})
	const cmd = "cew #1 #2"
	for _, actor := range [][2]int{{1, 2}, {2, 0}} {
		if msg := runAdmissionCommand(t, s, actor[0], actor[1], cmd); strings.Contains(msg, "Attack:") {
			t.Fatal(msg)
		}
	}
	onActor(t, s, func() { from.Mounted = false })
	if msg := runAdmissionCommand(t, s, 1, 1, cmd); !strings.Contains(msg, "crystal mounted") {
		t.Fatal(msg)
	}
	onActor(t, s, func() { from.Mounted = true; from.Fuel = 254 })
	if msg := runAdmissionCommand(t, s, 1, 1, cmd); !strings.Contains(msg, "need 255 fuel") {
		t.Fatal(msg)
	}
	onActor(t, s, func() {
		from.Fuel = 255
		to.Docked = true
		to.WhatOrbits, to.WhatDest = model.LevelPlan, model.LevelPlan
	})
	if msg := runAdmissionCommand(t, s, 1, 1, cmd); !strings.Contains(msg, "landed on planets") {
		t.Fatal(msg)
	}
	onActor(t, s, func() {
		if from.Fuel != 255 || to.Rad != 0 || s.stars[0].AP[0] != 2 {
			t.Error("refused attack had effects")
		}
		to.Docked = false
		to.WhatOrbits, to.WhatDest = model.LevelStar, model.LevelUniv
		s.testRandom = &cewRoll{}
	})
	if msg := runAdmissionCommand(t, s, 1, 1, cmd); !strings.Contains(msg, "Hits: 127\n") {
		t.Fatal(msg)
	}
	onActor(t, s, func() {
		if from.Fuel != 1 || to.Rad != 100 || s.stars[0].AP[0] != 1 {
			t.Errorf("fuel %v rad %d AP %d", from.Fuel, to.Rad, s.stars[0].AP[0])
		}
	})
}

// The CEW shot is a player command. Exercise its downstream turn boundary;
// an inbox entry and a committed segment do not establish ship-row durability.
func TestCEWReportAfterSegmentAndReopen(t *testing.T) {
	s, store, cfg := newTestEngine(t, true)
	from, to := cewShips()
	from.NextShip = to.Number
	if err := store.PutShip(from); err != nil {
		t.Fatal(err)
	}
	if err := store.PutShip(to); err != nil {
		t.Fatal(err)
	}
	onActor(t, s, func() {
		s.ships[from.Number], s.ships[to.Number] = from, to
		s.stars[0].Ships, s.stars[0].AP[0] = from.Number, 2
		s.races[1] = fixtureRace(t, 2, "Neighbors", "fixture")
	})
	before := commitRecord(t, store).CommitSeq
	reply := runAdmissionCommand(t, s, 1, 0, "cew #1 #2")
	if !strings.Contains(reply, "Hits: 20\n") {
		t.Error(reply)
	}
	onActor(t, s, func() {
		t.Logf("after dispatch: actor fuel=%g radiation=%d star AP=%d", from.Fuel, to.Rad, s.stars[0].AP[0])
	})
	if err := s.TriggerSegment(t.Context()); err != nil {
		t.Fatal(err)
	}
	rec := commitRecord(t, store)
	if rec.Kind != "segment" || rec.CommitSeq != before+1 || rec.Segment != 1 {
		t.Fatal(rec)
	}
	s2, reopened := reopen(t, s, store, cfg.DBPath)
	if s2.Mode() != ModeServing || s2.Status().LastCommitSeq != rec.CommitSeq+1 {
		t.Fatal(s2.Status())
	}
	star, err := reopened.GetStar(0)
	if err != nil || star.AP[0] != 1 {
		t.Fatalf("star after reopen: %v, %v", star, err)
	}
	mail, err := reopened.ReadAndClearTelegrams(2, 0)
	if err != nil || !strings.Contains(strings.Join(mail, ""), "Hits: 20\n") {
		t.Fatalf("defender report %q: %v", mail, err)
	}
	a, err := reopened.GetShip(from.Number)
	if err != nil {
		t.Fatal(err)
	}
	b, err := reopened.GetShip(to.Number)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("after segment and cold reopen: ship fuel=%g radiation=%d star AP=%d", a.Fuel, b.Rad, star.AP[0])
}
