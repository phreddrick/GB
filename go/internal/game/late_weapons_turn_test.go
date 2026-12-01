package game

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

const (
	lateWeaponsSeed    = 27
	incomingMissile    = 1
	landedABM          = 2
	lateWeaponsAmmo    = 80
	lateWeaponsStartX  = 1060
	lateWeaponsPlanetX = 1000
)

var lateWeaponsClock = time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC)

func seedLateWeaponsTurn(t *testing.T, armed bool) (path, before string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "late-weapons.db")
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	star := &model.Star{Name: "Sol", NumPlanets: 1, Gravity: 1, Ships: incomingMissile}
	star.PlanetNames[0] = "Target"
	star.SetExplored(1)
	star.SetExplored(2)
	planet := &model.Planet{
		Type: model.PlanetEarth, MaxX: 1, MaxY: 1, XPos: lateWeaponsPlanetX, Ships: landedABM,
		ExplTimer: 5, Popn: 20, TotalResources: 1,
		Sectors: []model.Sector{{Owner: 1, Race: 1, Popn: 20, Eff: 100, Fert: 100,
			Condition: model.SectorLand, Type: model.SectorLand, Resource: 1}},
	}
	planet.Conditions[model.AtmosRTemp], planet.Conditions[model.AtmosTemp] = 10, 10
	planet.Info[0] = model.PlInfo{NumSectsOwned: 1, Popn: 20, AutoRep: 2, Explored: true}
	defender := &model.Race{PlayerNum: 1, Name: "Defender", Metabolism: 1, NumberSexes: 2}
	defender.Conditions[model.AtmosTemp] = 10
	defender.Likes[model.SectorLand], defender.Likes[model.SectorPlated] = 1, 1
	attacker := &model.Race{PlayerNum: 2, Name: "Attacker", Metabolism: 1, NumberSexes: 2}
	missile := &model.Ship{Number: incomingMissile, Type: model.StypeMissile, Owner: 2, Race: 2,
		Alive: true, Active: true, On: true, WhatOrbits: model.LevelStar, WhatDest: model.LevelPlan,
		XPos: lateWeaponsStartX, Speed: 1, MaxSpeed: 1, Fuel: 10, MaxFuel: 10, Mass: 10, BaseMass: 1,
		Destruct: 100, MaxDestruct: 100, Special: model.ShipSpecial{Impact: &model.ImpactSpecial{}}}
	abm := &model.Ship{Number: landedABM, Type: model.OtypeABM, Owner: 1, Race: 1,
		Alive: true, Active: true, On: true, Docked: true, WhatOrbits: model.LevelPlan, WhatDest: model.LevelPlan,
		XPos: lateWeaponsPlanetX, Destruct: lateWeaponsAmmo, MaxDestruct: lateWeaponsAmmo, Tech: 200,
		Guns: model.GunPrimary, Primary: lateWeaponsAmmo, PrimType: caliberHeavy,
		Popn: 80, MaxCrew: 80, Mass: 100, BaseMass: 1}
	// Hold the hull, crew and stockpile fixed. Only retaliation is disabled
	// in the unarmed control.
	if armed {
		abm.Retaliate = lateWeaponsAmmo
	}
	cfg := testConfig(t, path)
	record := &db.UniverseRecord{Seed: lateWeaponsSeed, Stars: 1, Planets: 1, MinPlanets: 1,
		MaxPlanets: 1, Generator: "late-weapons-fixture", InitializedAt: lateWeaponsClock, Tool: "test"}
	schedule := &db.ScheduleRecord{NextUpdate: lateWeaponsClock.Add(time.Hour),
		NextSegment: lateWeaponsClock.Add(30 * time.Minute), SavedAt: lateWeaponsClock,
		UpdateMinutes: cfg.DefaultUpdateMinutes, MovesPerUpdate: cfg.MovesPerUpdate}
	for _, err := range []error{
		store.PutUniverse(&model.StarData{NumStars: 1}, []*model.Star{star}, []*model.Planet{planet}, record),
		store.PutRace(defender), store.PutRace(attacker), store.PutShip(missile), store.PutShip(abm), store.PutSchedule(schedule),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return path, digest(t, store)
}

func TestCR10LateWeaponsOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, mode string
		armed      bool
	}{
		{"update_armed", "update", true},
		{"update_unarmed", "update", false},
		{"segment_armed", "segment", true},
		{"segment_unarmed", "segment", false},
		{"update_abort", "abort", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, before := seedLateWeaponsTurn(t, tc.armed)
			runLateWeaponsTurn(t, path, tc.mode)
			// The first reopen uses the store directly, with no replacement
			// actor, shutdown flush, or subsequent turn to repair the lists.
			store, err := db.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = store.Close() }()
			if tc.mode == "abort" {
				if got := digest(t, store); got != before {
					t.Fatalf("aborted interception changed the cold world, schedule or effects: %s != %s", got, before)
				}
				t.Log("cold reopen after injected transaction failure matched the complete old world, schedule and effects")
				return
			}
			assertLateWeaponsSave(t, path, store, tc.armed, tc.mode == "segment")
		})
	}
}

func assertLateWeaponsSave(t *testing.T, path string, store *db.Store, armed, segment bool) {
	t.Helper()
	missile, mErr := store.GetShip(incomingMissile)
	abm, aErr := store.GetShip(landedABM)
	star, sErr := store.GetStar(0)
	planet, pErr := store.GetPlanet(0, 0)
	timing, tErr := store.GetSchedule()
	if mErr != nil || aErr != nil || sErr != nil || pErr != nil || tErr != nil ||
		missile == nil || abm == nil || star == nil || planet == nil || timing == nil || len(planet.Sectors) != 1 {
		t.Fatalf("missing fixture state: missile=%v abm=%v star=%v planet=%v schedule=%v", mErr, aErr, sErr, pErr, tErr)
	}
	rec := commitRecord(t, store)
	sec, info := planet.Sectors[0], planet.Info[0]
	t.Logf("cold reopen: missile alive=%t killedBy=%d orbit=%d dest=%d fuel=%.3f, heads star=%d planet=%d next=%d; ABM ammo=%d; sector owner=%d pop=%d condition=%d resource=%d; stock=%dr %df %dd production=%dr %df %dd",
		missile.Alive, missile.WhoKilled, missile.WhatOrbits, missile.WhatDest, missile.Fuel,
		star.Ships, planet.Ships, missile.NextShip, abm.Destruct, sec.Owner, sec.Popn, sec.Condition, sec.Resource,
		info.Resource, info.Fuel, info.Destruct, info.ProdRes, info.ProdFuel, info.ProdDest)

	cfg := testConfig(t, path)
	dist := math.Hypot(missile.XPos-star.XPos-planet.XPos, missile.YPos-star.YPos-planet.YPos)
	t.Logf("arrival distance %.3f (landing limit %g, orbit limit %g)", dist, cfg.DistToLand, cfg.PLOrbitSize)
	if missile.WhatOrbits != model.LevelPlan || missile.PNumOrbits != 0 || missile.WhatDest != model.LevelPlan ||
		missile.DestStar != 0 || missile.DestPNum != 0 || missile.Docked || missile.XPos >= lateWeaponsStartX ||
		missile.Fuel >= 10 || dist > cfg.PLOrbitSize || dist <= cfg.DistToLand {
		t.Fatalf("missile did not fly into the target orbit while retaining its destination: position=(%g,%g) distance=%g fuel=%g orbit=%d dest=%d",
			missile.XPos, missile.YPos, dist, missile.Fuel, missile.WhatOrbits, missile.WhatDest)
	}
	if star.Ships != 0 || planet.Ships != incomingMissile || missile.NextShip != landedABM || abm.NextShip != 0 || !abm.Alive || !landed(abm) {
		t.Fatal("rebuilt planet chain must include the arrival followed by the surviving landed ABM")
	}

	wantCondition := uint8(model.SectorPlated)
	if segment {
		wantCondition = model.SectorLand
	}
	if armed {
		if abm.Destruct != 0 || missile.Alive || missile.WhoKilled != 1 || missile.Damage != 100 {
			t.Fatalf("armed ABM must intercept the newly rebuilt arrival before it can impact: ammo=%d alive=%t killer=%d damage=%d",
				abm.Destruct, missile.Alive, missile.WhoKilled, missile.Damage)
		}
		if sec.Owner != 1 || sec.Popn != 20 || sec.Condition != wantCondition {
			t.Fatalf("interception must preserve the producing sector: %+v", sec)
		}
	} else {
		if abm.Destruct != lateWeaponsAmmo || missile.Alive || missile.WhoKilled != 2 || missile.Damage != 0 ||
			sec.Owner != 0 || sec.Popn != 0 || sec.Condition != model.SectorWasted || sec.Resource != 0 {
			t.Fatalf("unarmed control must allow a sector strike: ammo=%d alive=%t killer=%d damage=%d sector=%+v",
				abm.Destruct, missile.Alive, missile.WhoKilled, missile.Damage, sec)
		}
	}

	wantStock, wantReport, wantOre := uint16(0), uint8(1), uint16(0)
	kind, updates, segments := db.CommitKindUpdate, 1, 0
	if segment {
		kind, updates, segments = db.CommitKindSegment, 0, 1
		wantReport = 2
		if armed {
			wantOre = 1
		}
	} else if armed {
		wantStock = 1
	}
	if sec.Resource != wantOre || info.Resource != wantStock || info.Fuel != wantStock || info.Destruct != 0 ||
		info.ProdRes != wantStock || info.ProdFuel != wantStock || info.ProdDest != 0 || info.AutoRep != wantReport {
		t.Fatalf("production must follow the late weapons on an update and stay skipped on a segment: ore=%d stock=%dr %df %dd autoreport=%d",
			sec.Resource, info.Resource, info.Fuel, info.Destruct, info.AutoRep)
	}
	if rec == nil || rec.CommitSeq != 2 || rec.Kind != kind || int(rec.Turn) != updates ||
		int(rec.Segment) != segments || int(timing.NumUpdates) != updates || int(timing.NumSegments) != segments {
		t.Fatalf("first turn did not commit with its schedule: record=%+v schedule=%+v", rec, timing)
	}

	news, _, err := store.ReadNewsFrom(model.NewsCombat, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Read both offline inboxes after all cold-world assertions. The normal
	// inbox reader clears them, and this disposable database is now finished.
	defender, err := store.ReadAndClearTelegrams(1, 0)
	if err != nil {
		t.Fatal(err)
	}
	attacker, err := store.ReadAndClearTelegrams(2, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantNews := "^1 dropped on /Sol/Target."
	wantDefender := "1 sectors destroyed."
	wantAttacker := "1 sectors destroyed"
	wantProduction := "0r 0f 0d"
	if armed {
		wantNews = "&2 DESTROYED ^1"
		wantDefender, wantAttacker = wantNews, wantNews
		wantProduction = "1r 1f 0d"
	}
	defenderText, attackerText := strings.Join(defender, "\n"), strings.Join(attacker, "\n")
	if len(news) != 1 || !strings.Contains(news[0], wantNews) ||
		!strings.Contains(defenderText, wantDefender) || !strings.Contains(attackerText, wantAttacker) ||
		!strings.Contains(attackerText, "^1 arriving at /Sol/Target.") {
		t.Fatalf("missing durable arrival or late-weapon evidence: news=%q defender=%q attacker=%q", news, defender, attacker)
	}
	const productionHeading = "Total      Prod:"
	if segment && strings.Contains(defenderText, productionHeading) ||
		!segment && !strings.Contains(defenderText, productionHeading+" "+wantProduction) {
		t.Fatalf("unexpected durable production report: %q", defender)
	}
	t.Logf("durable reports: news=%q defender=%q attacker=%q", news, defender, attacker)
}

func runLateWeaponsTurn(t *testing.T, path, mode string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCR10LateWeaponsChild$") //nolint:gosec // own test binary
	cmd.Env = append(os.Environ(), "GB_CR10_LATE_WEAPONS_PATH="+path, "GB_CR10_LATE_WEAPONS_MODE="+mode)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("late-weapons child %s: %v\n%s", mode, err, output)
	}
}

func TestCR10LateWeaponsChild(t *testing.T) {
	path := os.Getenv("GB_CR10_LATE_WEAPONS_PATH")
	if path == "" {
		return
	}
	t.Setenv("GODEBUG", "randseednop=0")
	mode := os.Getenv("GB_CR10_LATE_WEAPONS_MODE")
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	cfg := testConfig(t, path)
	s, err := New(cfg, store, Options{Now: func() time.Time { return lateWeaponsClock }})
	if err != nil || s.Mode() != ModeServing {
		t.Fatalf("fixture engine not SERVING: %v", err)
	}
	onActor(t, s, func() {
		rand.Seed(lateWeaponsSeed) //nolint:staticcheck // isolated test process
		missile, abm := s.ships[incomingMissile], s.ships[landedABM]
		planet := s.planets[0][0]
		if missile == nil || abm == nil || planet == nil || !missile.Alive || missile.WhatOrbits != model.LevelStar ||
			missile.WhatDest != model.LevelPlan || missile.XPos-planet.XPos <= cfg.PLOrbitSize ||
			s.stars[0].Ships != incomingMissile || missile.NextShip != 0 ||
			planet.Ships != landedABM || abm.NextShip != 0 {
			t.Error("fixture must start with a live missile outside planet orbit and outside the target chain")
		}
	})
	if t.Failed() {
		t.Fatal("invalid initial topology")
	}
	if mode == "abort" {
		store.SetCommitFault(func(stage string) error {
			if stage != "after-write" {
				return nil
			}
			if s.ships[incomingMissile].Alive || s.ships[landedABM].Destruct != 0 ||
				s.planets[0][0].Info[0].Resource != 1 || len(s.effects.news) != 1 || len(s.effects.telegrams) < 3 {
				return errors.New("fixture did not witness interception, production and buffered effects")
			}
			return errors.New("injected late-weapons rollback after writes")
		})
	}
	if mode == "segment" {
		err = s.TriggerSegment(ctxT(t, 10*time.Second))
	} else {
		err = s.TriggerUpdate(ctxT(t, 10*time.Second))
	}
	if mode == "abort" {
		reason, _ := s.HaltDetails()
		if !errors.Is(err, ErrHalted) || s.Mode() != ModeHalted ||
			!strings.Contains(reason, "injected late-weapons rollback after writes") ||
			!strings.Contains(reason, "reloaded from the last commit") {
			t.Fatalf("rollback must halt after restoring the previous commit: %v, %s", err, reason)
		}
		onActor(t, s, func() {
			if !s.ships[incomingMissile].Alive || s.ships[incomingMissile].WhatOrbits != model.LevelStar ||
				s.ships[landedABM].Destruct != lateWeaponsAmmo || s.planets[0][0].Info[0].Resource != 0 ||
				s.sched.numUpdates != 0 || s.effects.active || len(s.effects.news)+len(s.effects.telegrams) != 0 {
				t.Error("rollback did not restore original ships, planet, schedule and effects")
			}
		})
	} else if err != nil || s.Mode() != ModeServing {
		t.Fatalf("normal turn failed: %v, mode=%s", err, s.Mode())
	}
	if s.Mode() != ModeHalted {
		onActor(t, s, func() { s.halt("test closes before shutdown flush", "") })
	}
	if err := s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
		t.Fatal(err)
	}
}
