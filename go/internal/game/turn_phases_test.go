package game

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

type turnPhaseFixture struct {
	star         *model.Star
	planet       *model.Planet
	otherPlanets []*model.Planet
}

func newTurnPhaseFixture(name string) turnPhaseFixture {
	star := &model.Star{Name: name, NumPlanets: 1, Gravity: 1, Stability: 10}
	star.PlanetNames[0] = "Target"
	planet := &model.Planet{
		Type: model.PlanetEarth, MaxX: 1, MaxY: 1, XPos: 1000, ExplTimer: 5, Popn: 20, TotalResources: 1,
		Sectors: []model.Sector{{Owner: 1, Race: 1, Popn: 20, Eff: 100, Fert: 100,
			Condition: model.SectorLand, Type: model.SectorLand, Resource: 1}},
	}
	planet.Conditions[model.AtmosRTemp], planet.Conditions[model.AtmosTemp] = 10, 10
	planet.Info[0] = model.PlInfo{NumSectsOwned: 1, Popn: 20, AutoRep: 2, Explored: true}
	return turnPhaseFixture{star: star, planet: planet}
}

func phaseCargo(n uint32) *model.Ship {
	return &model.Ship{Number: n, Type: model.StypeCargo, Owner: 1, Race: 1, Alive: true, Active: true,
		WhatOrbits: model.LevelPlan, XPos: 1000, Fuel: 25, MaxFuel: 100, Popn: 1, MaxCrew: 10, Mass: 10, BaseMass: 1}
}

func seedTurnPhases(t *testing.T, fixtures []turnPhaseFixture, ships []*model.Ship, recycle uint32) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "phases.db")
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if len(fixtures) > model.NumStars {
		t.Fatal("fixture has too many stars")
	}
	data := &model.StarData{}
	var stars []*model.Star
	var planets []*model.Planet
	minPlanets, maxPlanets := model.MaxPlanets, 0
	for i, f := range fixtures {
		data.NumStars++
		f.star.Number = uint8(i)
		stars = append(stars, f.star)
		local := append([]*model.Planet{f.planet}, f.otherPlanets...)
		if len(local) > model.MaxPlanets {
			t.Fatal("fixture has too many planets in a star")
		}
		minPlanets = min(minPlanets, len(local))
		maxPlanets = max(maxPlanets, len(local))
		f.star.NumPlanets = 0
		for _, planet := range local {
			planet.StarNum = f.star.Number
			planet.PlanetNum = f.star.NumPlanets
			f.star.NumPlanets++
			planets = append(planets, planet)
		}
	}
	cfg := testConfig(t, path)
	record := &db.UniverseRecord{Seed: 27, Stars: len(stars), Planets: len(planets), MinPlanets: minPlanets,
		MaxPlanets: maxPlanets, Generator: "turn-phases-fixture", InitializedAt: mirrorTurnClock, Tool: "test"}
	schedule := &db.ScheduleRecord{NextUpdate: mirrorTurnClock.Add(time.Hour),
		NextSegment: mirrorTurnClock.Add(30 * time.Minute), SavedAt: mirrorTurnClock,
		UpdateMinutes: cfg.DefaultUpdateMinutes, MovesPerUpdate: cfg.MovesPerUpdate}
	var blocks [model.MaxPlayers]model.Block
	blocks[0].Invite, blocks[0].Pledge = 1, 1
	requirePhaseSave(t, store.PutUniverse(data, stars, planets, record))
	for i, name := range []string{"First", "Second"} {
		race := &model.Race{PlayerNum: i + 1, Name: name, Metabolism: 1, NumberSexes: 2}
		for _, ship := range ships {
			if ship.Type == model.OtypeGov && int(ship.Owner) == race.PlayerNum {
				race.GovShip = ship.Number
			}
		}
		race.Conditions[model.AtmosTemp] = 10
		race.Likes[model.SectorLand], race.Likes[model.SectorPlated] = 1, 1
		requirePhaseSave(t, store.PutRace(race))
	}
	for _, ship := range ships {
		requirePhaseSave(t, store.PutShip(ship))
	}
	if recycle != 0 {
		requirePhaseSave(t, store.PutShip(phaseCargo(recycle)))
		requirePhaseSave(t, store.DeleteShip(recycle))
	}
	requirePhaseSave(t, store.PutBlocks(blocks))
	requirePhaseSave(t, store.PutSchedule(schedule))
	return path
}

func requirePhaseSave(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func runTurnPhases(t *testing.T, path, mode string, seed int64) *db.Store {
	t.Helper()
	exe, err := os.Executable()
	requirePhaseSave(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCR10TurnPhasesChild$") //nolint:gosec // own test binary
	cmd.Env = append(os.Environ(), "GB_CR10_PHASES_PATH="+path, "GB_CR10_PHASES_MODE="+mode,
		fmt.Sprintf("GB_CR10_PHASES_SEED=%d", seed))
	output, runErr := cmd.CombinedOutput()
	if strings.HasPrefix(mode, "kill-") {
		var exit *exec.ExitError
		if !errors.As(runErr, &exit) || ctx.Err() != nil ||
			!strings.Contains(string(output), "GB_CR10_PHASES_BOUNDARY "+mode+"\n") {
			t.Fatalf("missing intended process kill in %s: %v\n%s", mode, runErr, output)
		}
		status, ok := exit.Sys().(syscall.WaitStatus)
		if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Fatalf("child did not die by SIGKILL in %s: %v\n%s", mode, runErr, output)
		}
	} else if runErr != nil {
		t.Fatalf("turn phases child %s: %v\n%s", mode, runErr, output)
	}
	if strings.Contains(string(output), "DATA RACE") {
		t.Fatalf("child detected race in %s:\n%s", mode, output)
	}
	// First cold reopen, without an actor, a shutdown flush or another turn.
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func legacyFixtureRNG(seed int64) *rand.Rand {
	return rand.New(rand.NewSource(seed)) //nolint:gosec // deterministic historical fixture
}

func TestCR10TurnPhasesChild(t *testing.T) {
	path, mode := os.Getenv("GB_CR10_PHASES_PATH"), os.Getenv("GB_CR10_PHASES_MODE")
	if path == "" {
		return
	}
	var seed int64
	_, err := fmt.Sscan(os.Getenv("GB_CR10_PHASES_SEED"), &seed)
	requirePhaseSave(t, err)
	if mode == "point-weights" {
		checkCR12PointWeightOracle(t, seed)
		return
	}
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	s, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	onActor(t, s, func() {
		s.testRandom = legacyFixtureRNG(seed)
		if strings.HasPrefix(mode, "mine-") {
			s.groundAssaults[1][0][0] = 1
			s.groundAssaults[0][1][1] = 1
		}
	})
	kill := func() {
		fmt.Println("GB_CR10_PHASES_BOUNDARY", mode)
		if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
			panic(err)
		}
		select {}
	}
	switch mode {
	case "kill-after":
		s.testHooks = &testHooks{afterCommit: func(string) { kill() }}
	case "abort", "kill-before", "kill-inside":
		store.SetCommitFault(func(stage string) error {
			if mode == "kill-before" && stage == "before-write" {
				kill()
			}
			if stage == "after-write" {
				if mode == "kill-inside" {
					kill()
				}
				return errors.New("rollback phased update")
			}
			return nil
		})
	}
	if strings.HasSuffix(mode, "segment") {
		requirePhaseSave(t, s.TriggerSegment(ctxT(t, 10*time.Second)))
		if mode == "rng-neutral-segment" {
			onActor(t, s, func() {
				reference := rand.New(rand.NewSource(seed)) //nolint:gosec // deterministic fixture
				if got, want := s.testRandom.(*rand.Rand).Int63(), reference.Int63(); got != want {
					t.Errorf("quiet segment consumed a random draw: next=%d want=%d", got, want)
				}
			})
		}
	} else {
		err := s.TriggerUpdate(ctxT(t, 10*time.Second))
		if mode == "abort" {
			reason, _ := s.HaltDetails()
			if !errors.Is(err, ErrHalted) || s.Mode() != ModeHalted || !strings.Contains(reason, "rollback phased update") {
				t.Fatalf("expected phased update rollback and HALTED, got %v, %s", err, reason)
			}
		} else {
			requirePhaseSave(t, err)
		}
	}
	if mode == "update-pair" {
		requirePhaseSave(t, s.TriggerUpdate(ctxT(t, 10*time.Second)))
	}
	if s.Mode() == ModeServing {
		onActor(t, s, func() { s.halt("fixture exits without a shutdown flush", "") })
	}
	if err := s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
		t.Fatal(err)
	}
}

func TestCR10MinePrepass(t *testing.T) {
	for _, mode := range []string{"mine-update", "mine-segment"} {
		t.Run(mode, func(t *testing.T) {
			f := newTurnPhaseFixture("Sun")
			f.star.SetInhabited(2)
			f.planet.Ships, f.planet.MaxX, f.planet.MaxY = 1, 2, 2
			neutral := model.Sector{Type: model.SectorLand, Condition: model.SectorLand}
			f.planet.Sectors = append(f.planet.Sectors, neutral, neutral, neutral)
			mine, enemy := phaseCargo(1), phaseCargo(2)
			mine.Type, mine.NextShip, mine.On = model.StypeMine, enemy.Number, true
			mine.Special.Trigger = &model.TriggerSpecial{Radius: 5}
			enemy.Owner, enemy.Race, enemy.XPos = 2, 2, 1001
			path := seedTurnPhases(t, []turnPhaseFixture{f, newTurnPhaseFixture("Other")}, []*model.Ship{mine, enemy}, 0)
			store := runTurnPhases(t, path, mode, 6)
			news, _, err := store.ReadNewsFrom(model.NewsCombat, 0)
			requirePhaseSave(t, err)
			savedMine, err := store.GetShip(1)
			requirePhaseSave(t, err)
			star, err := store.GetStar(0)
			requirePhaseSave(t, err)
			msgs := strings.Join(news, "\n")
			mineAt := strings.Index(msgs, "detonated")
			firstAt, secondAt := strings.Index(msgs, "Sun: Second"), strings.Index(msgs, "Other: First")
			reports, err := store.ReadAndClearTelegrams(2, 0)
			requirePhaseSave(t, err)
			spotted := strings.Contains(strings.Join(reports, "\n"), "detonated at /Sun/Target\n")
			t.Logf("mine reclaimed=%t stability=%d previous inhabitant notified=%t combat=%q", savedMine == nil, star.Stability, spotted, msgs)
			if savedMine != nil || mineAt < 0 || firstAt <= mineAt || secondAt <= firstAt {
				t.Fatal("mine must detonate before reporting earlier ground assaults in star order")
			}
			if !spotted {
				t.Fatal("mine must notify the prior inhabitant before orbital motion clears the star flag")
			}
			wantStability := uint8(10)
			if mode == "mine-update" {
				wantStability = 11
			}
			if star.Stability != wantStability {
				t.Fatal("mine impact draws must precede the stellar stability draw on a full update")
			}
		})
	}
}

func TestCR10TerritoryBeforePlanetWork(t *testing.T) {
	f := newTurnPhaseFixture("Sun")
	f.star.NovaStage = 13 // this full update reaches the colony-clearing stage
	path := seedTurnPhases(t, []turnPhaseFixture{f}, nil, 0)
	store := runTurnPhases(t, path, "update", 27)
	planet, err := store.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	star, err := store.GetStar(0)
	requirePhaseSave(t, err)
	blocks, err := store.GetBlocks()
	requirePhaseSave(t, err)
	t.Logf("nova=%d current sectors=%d inhabited=%t bloc systems=%d",
		star.NovaStage, planet.Info[0].NumSectsOwned, star.IsInhabited(1), blocks[0].SystemsOwned)
	if star.NovaStage != 14 || planet.Info[0].NumSectsOwned != 0 || star.IsInhabited(1) ||
		blocks[0].SystemsOwned != 1 {
		t.Fatal("bloc territory must sample the old colony while AP presence uses the new census")
	}
}

func TestCR10CumulativeStarOccupation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		firstOwner  uint8
		wantSystems uint16
	}{
		{"both-members", 1, 1},
		{"nonmember-on-first-planet", 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTurnPhaseFixture("Sun")
			second := newTurnPhaseFixture("Other").planet
			second.XPos = 2000
			f.star.PlanetNames[1] = "Outer"
			f.otherPlanets = []*model.Planet{second}
			first := f.planet
			first.Sectors[0].Owner, first.Sectors[0].Race = tc.firstOwner, tc.firstOwner
			if tc.firstOwner == 2 {
				first.Info[1], first.Info[0] = first.Info[0], model.PlInfo{}
			}

			path := seedTurnPhases(t, []turnPhaseFixture{f}, nil, 0)
			store := runTurnPhases(t, path, "update", 27)
			inner, err := store.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			outer, err := store.GetPlanet(0, 1)
			requirePhaseSave(t, err)
			blocks, err := store.GetBlocks()
			requirePhaseSave(t, err)
			if inner.Sectors[0].Owner != tc.firstOwner || inner.Info[tc.firstOwner-1].NumSectsOwned != 1 ||
				outer.Sectors[0].Owner != 1 || outer.Info[0].NumSectsOwned != 1 {
				t.Fatal("both planets must retain their fixture owners")
			}
			t.Logf("owners=%d,%d bloc systems=%d", inner.Sectors[0].Owner, outer.Sectors[0].Owner, blocks[0].SystemsOwned)
			if blocks[0].SystemsOwned != tc.wantSystems {
				t.Fatalf("bloc census lost cumulative planet occupation: systems=%d want=%d", blocks[0].SystemsOwned, tc.wantSystems)
			}
		})
	}
}

func TestCR10SegmentOccupationWithoutProduction(t *testing.T) {
	f := newTurnPhaseFixture("Sun")
	// A two-sector map would consume a shuffle draw if planet interiors ran.
	// An asteroid has a fixed census weight, so this quiet segment needs no draws.
	f.planet.Type = model.PlanetAsteroid
	f.planet.MaxX = 2
	f.planet.Sectors = append(f.planet.Sectors, model.Sector{Condition: model.SectorLand, Type: model.SectorLand})
	path := seedTurnPhases(t, []turnPhaseFixture{f}, nil, 0)
	store := runTurnPhases(t, path, "rng-neutral-segment", 27)
	star, err := store.GetStar(0)
	requirePhaseSave(t, err)
	planet, err := store.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	blocks, err := store.GetBlocks()
	requirePhaseSave(t, err)
	if commitRecord(t, store).Kind != db.CommitKindSegment || !star.IsInhabited(1) ||
		star.AP[0] != 0 || blocks[0].SystemsOwned != 0 || planet.Info[0].NumSectsOwned != 1 || planet.Info[0].ProdRes != 0 ||
		planet.Conditions[model.AtmosTemp] != 10 || planet.ExplTimer != 5 {
		t.Fatal("segment must mark occupation without running production or full-update accounting")
	}
}

func TestCR10StarAccountingBeforeNextPlanet(t *testing.T) {
	f, g := newTurnPhaseFixture("First"), newTurnPhaseFixture("Second")
	path := seedTurnPhases(t, []turnPhaseFixture{f, g}, nil, 0)
	store := runTurnPhases(t, path, "update", 27)
	for i := uint8(0); i < 2; i++ {
		planet, err := store.GetPlanet(i, 0)
		requirePhaseSave(t, err)
		star, err := store.GetStar(i)
		requirePhaseSave(t, err)
		t.Logf("star=%d temp=%d AP=%d population=%d", i, planet.Conditions[model.AtmosTemp], star.AP[0], planet.Popn)
		if planet.Conditions[model.AtmosTemp] != [2]int16{13, 13}[i] || star.AP[0] != [2]uint8{0, 1}[i] || planet.Popn != 20 {
			t.Error("the first star's AP draws must precede the next star's weather")
		}
	}
}

func TestCR10OAPRevolt(t *testing.T) {
	for _, tc := range []struct {
		name        string
		seed        int64
		oap         bool
		wasted      bool
		temperature int16
	}{
		{"oap-set-draw", 2, true, true, 11},
		{"ordinary-hull", 2, false, false, 11},
		{"oap-clear-draw", 3, true, false, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTurnPhaseFixture("Sun")
			f.planet.Ships, f.planet.SlavedTo, f.planet.MaxX = 1, 1, 3
			f.planet.Sectors[0].Owner, f.planet.Sectors[0].Race = 2, 2
			f.planet.Sectors = append(f.planet.Sectors,
				model.Sector{Type: model.SectorLand, Condition: model.SectorLand},
				model.Sector{Owner: 1, Race: 1, Troops: 1, Type: model.SectorLand, Condition: model.SectorLand})
			f.planet.Info[1], f.planet.Info[0] = f.planet.Info[0], model.PlInfo{NumSectsOwned: 1, Troops: 1}
			ship := phaseCargo(1)
			if tc.oap {
				ship.Type = model.StypeOAP
			}
			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{ship}, 0)
			store := runTurnPhases(t, path, "update", tc.seed)
			p, err := store.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			t.Logf("slave=%d sector owners=%d,%d,%d former master=%+v", p.SlavedTo,
				p.Sectors[0].Owner, p.Sectors[1].Owner, p.Sectors[2].Owner, p.Sectors[2])
			reports, err := store.ReadAndClearTelegrams(2, 0)
			requirePhaseSave(t, err)
			if p.SlavedTo != 0 || p.Sectors[0].Owner != 2 || p.Info[1].Resource != 1 ||
				!strings.Contains(strings.Join(reports, "\n"), "SLAVE REVOLT") {
				t.Fatal("the planet must revolt and the surviving race must keep its production regardless of intimidation")
			}
			wantOwner, wantTroops, wantCondition := uint8(1), uint16(1), uint8(model.SectorLand)
			if tc.wasted {
				wantOwner, wantTroops, wantCondition = 0, 0, model.SectorWasted
			}
			master := p.Sectors[2]
			if master.Owner != wantOwner || master.Troops != wantTroops || master.Popn != 0 || master.Condition != wantCondition {
				t.Fatal("OAP intimidation must devastate only the former master's sector on a set draw")
			}
			if p.Conditions[model.AtmosTemp] != tc.temperature {
				t.Fatal("the sector-order draw must precede this planet's weather")
			}
		})
	}
}

// Retain the referenced row long enough to inspect its historical fields
// after the turn. These dead holders do not draw randomness or move.
func phaseWreckWitness(number uint32, target uint16) *model.Ship {
	return &model.Ship{Number: number, Target: target}
}

func TestCR10AtmosphericDeviceLifecycle(t *testing.T) {
	for _, device := range []struct {
		name string
		hull model.ShipType
		temp int16
	}{
		{"greenhouse", model.OtypeGreen, 20},
		{"dust", model.OtypeCanist, 0},
	} {
		t.Run(device.name, func(t *testing.T) {
			for _, mode := range []string{"active", "expiring", "segment", "update-pair"} {
				t.Run(mode, func(t *testing.T) {
					f := newTurnPhaseFixture("Sun")
					f.planet.Ships = 1
					emitter := phaseCargo(1)
					emitter.Type = device.hull
					const expiry = 80
					if testConfig(t, "").Dissipate != expiry {
						t.Fatal("fixture expects the default atmospheric lifetime")
					}
					emitter.Special.Timer = &model.TimerSpecial{Count: expiry - 2}
					if mode == "expiring" {
						emitter.Special.Timer.Count++
					}
					ships := []*model.Ship{emitter}
					if mode == "expiring" || mode == "update-pair" {
						ships = append(ships, phaseWreckWitness(2, 1), phaseWreckWitness(3, 2))
					}
					path := seedTurnPhases(t, []turnPhaseFixture{f}, ships, 0)
					store := runTurnPhases(t, path, mode, 27)
					ship, err := store.GetShip(1)
					requirePhaseSave(t, err)
					p, err := store.GetPlanet(0, 0)
					requirePhaseSave(t, err)
					reports, err := store.ReadAndClearTelegrams(1, 0)
					requirePhaseSave(t, err)
					wantTemp, wantCount, wantProd := device.temp, expiry-1, uint16(1)
					wantHead, wantAlive := uint32(1), true
					wantExpiry := mode == "expiring" || mode == "update-pair"
					switch mode {
					case "expiring":
						wantTemp, wantCount, wantHead, wantAlive = 10, expiry, 0, false
					case "segment":
						wantTemp, wantCount, wantProd = 10, expiry-2, 0
					case "update-pair":
						wantTemp, wantCount, wantProd, wantHead, wantAlive = 13, expiry, 0, 0, false
					}
					dissipated := strings.Contains(strings.Join(reports, "\n"), "dissipated.")
					t.Logf("temperature=%d count=%d alive=%t head=%d production=%d dissipated=%t",
						p.Conditions[model.AtmosTemp], ship.Special.Timer.Count, ship.Alive, p.Ships, p.Info[0].ProdRes, dissipated)
					if p.Conditions[model.AtmosTemp] != wantTemp || p.Conditions[model.AtmosRTemp] != 10 ||
						p.Info[0].ProdRes != wantProd || p.Ships != wantHead || ship.Alive != wantAlive ||
						int(ship.Special.Timer.Count) != wantCount || dissipated != wantExpiry {
						t.Fatal("planet must consume this update's atmospheric effect only while the emitter is active")
					}
				})
			}
		})
	}
}

func TestCR10StarAPSamplesShipBeforeSpecial(t *testing.T) {
	for _, tc := range []struct {
		name  string
		timer uint8
		alive bool
		head  uint32
	}{
		{"still-active", 78, true, 1},
		{"expires-during-ship-pass", 79, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTurnPhaseFixture("Sun")
			f.planet.Ships = 1
			gov := phaseCargo(2)
			gov.Type, gov.Docked, gov.WhatDest = model.OtypeGov, true, model.LevelPlan
			dust := phaseCargo(1)
			// Crew makes the loss of this ship from the AP sample observable.
			dust.Type, dust.NextShip, dust.Popn, dust.MaxCrew = model.OtypeCanist, gov.Number, 500, 1000
			dust.Special.Timer = &model.TimerSpecial{Count: tc.timer}

			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{dust, gov, phaseWreckWitness(3, 1)}, 0)
			store := runTurnPhases(t, path, "update", 5)
			star, err := store.GetStar(0)
			requirePhaseSave(t, err)
			planet, err := store.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			saved, err := store.GetShip(dust.Number)
			requirePhaseSave(t, err)
			t.Logf("alive=%t timer=%d planet head=%d AP=%d", saved.Alive, saved.Special.Timer.Count, planet.Ships, star.AP[0])
			if saved.Alive != tc.alive || saved.Special.Timer.Count != tc.timer+1 || planet.Ships != tc.head ||
				commitRecord(t, store).Kind != db.CommitKindUpdate {
				t.Fatal("expected durable canister lifecycle and rebuilt planet list")
			}
			if star.AP[0] != 14 {
				t.Fatalf("ship must contribute AP before its special can kill it: AP=%d want=14", star.AP[0])
			}
		})
	}
}

func TestCR10OverlappingAtmosphericDevices(t *testing.T) {
	f := newTurnPhaseFixture("Sun")
	f.planet.Ships = 1
	dust, greenhouse := phaseCargo(1), phaseCargo(2)
	dust.Type, dust.NextShip = model.OtypeCanist, 2
	greenhouse.Type = model.OtypeGreen
	path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{dust, greenhouse}, 0)
	store := runTurnPhases(t, path, "update", 27)
	planet, err := store.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	// These effects cancel below the caps, in either ship visitation order.
	for n := uint32(1); n <= 2; n++ {
		ship, err := store.GetShip(n)
		requirePhaseSave(t, err)
		if !ship.Alive || ship.Special.Timer == nil || ship.Special.Timer.Count != 1 {
			t.Fatal("both emitters must run in the first update")
		}
	}
	if planet.Conditions[model.AtmosTemp] != 10 || planet.Info[0].ProdRes != 1 {
		t.Fatal("both ship effects must reach the same weather and production pass")
	}
}

func TestCR10PlanetConsumerSeesArrivalAndDeparture(t *testing.T) {
	for _, mode := range []string{"update", "segment"} {
		t.Run(mode, func(t *testing.T) {
			f := newTurnPhaseFixture("Sun")
			f.planet.Type = model.PlanetGasGiant
			arrival, departure := phaseCargo(1), phaseCargo(2)
			arrival.Size, departure.Size = 2, 2
			f.star.Ships, f.planet.Ships = arrival.Number, departure.Number
			arrival.XPos, arrival.Speed, arrival.MaxSpeed = 1060, 1, 1
			arrival.WhatOrbits, arrival.WhatDest = model.LevelStar, model.LevelPlan
			departure.XPos, departure.Speed, departure.MaxSpeed = 1045, 2, 2
			departure.Navigate = model.NavigateState{On: true, Bearing: 90, Turns: 1}
			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{arrival, departure}, 0)
			store := runTurnPhases(t, path, mode, 27)
			star, err := store.GetStar(0)
			requirePhaseSave(t, err)
			p, err := store.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			in, err := store.GetShip(1)
			requirePhaseSave(t, err)
			out, err := store.GetShip(2)
			requirePhaseSave(t, err)
			cfg := testConfig(t, path)
			// The C prepass counts structural size and loaded fuel before
			// movement. The fixture race has zero crew mass.
			mass := 1 + 2*cfg.MassSize + arrival.Fuel*cfg.MassFuel
			inFuel, outFuel := arrival.Fuel-0.5*mass*cfg.FuelUse/float64(cfg.MovesPerUpdate),
				departure.Fuel-mass*cfg.FuelUse/float64(cfg.MovesPerUpdate)
			if mode == "update" {
				inFuel += cfg.FuelGasAdd
			}
			t.Logf("star=%d planet=%d arrival level=%d fuel=%.8f departure level=%d fuel=%.8f",
				star.Ships, p.Ships, in.WhatOrbits, in.Fuel, out.WhatOrbits, out.Fuel)
			if star.Ships != 2 || p.Ships != 1 || !in.Alive || !out.Alive || in.NextShip != 0 || out.NextShip != 0 ||
				in.WhatOrbits != model.LevelPlan || out.WhatOrbits != model.LevelStar ||
				in.Fuel != inFuel || out.Fuel != outFuel {
				t.Fatal("gas collection must use the rebuilt planet chain and be skipped on segments")
			}
		})
	}
}

func TestCR10PlanetCreatesShipAfterShipPass(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    string
		recycle uint32
	}{
		{"fresh", "update", 0},
		{"reuse-low-id", "update", 1},
		{"segment", "segment", 1},
		{"rollback", "abort", 1},
		{"killed-in-transaction", "kill-inside", 1},
		{"killed-after-commit", "kill-after", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTurnPhaseFixture("Sun")
			oldShip := phaseCargo(2)
			oldShip.Type, oldShip.Docked, oldShip.WhatDest = model.OtypeGov, true, model.LevelPlan
			f.planet.Ships = oldShip.Number
			f.planet.Info[0].ToxThresh, f.planet.Info[0].Resource = 10, 1000
			f.planet.Conditions[model.AtmosToxic] = 50
			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{oldShip}, tc.recycle)
			before, err := db.Open(path)
			requirePhaseSave(t, err)
			original, preDigest := commitRecord(t, before), digest(t, before)
			requirePhaseSave(t, before.Close())
			store := runTurnPhases(t, path, tc.mode, 10)
			if tc.mode == "abort" || tc.mode == "kill-inside" {
				if digest(t, store) != preDigest {
					t.Fatal("rollback changed a world with a newly allocated waste container")
				}
				return
			}
			p, err := store.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			free, err := store.FreeShipNums()
			requirePhaseSave(t, err)
			savedCargo, err := store.GetShip(oldShip.Number)
			requirePhaseSave(t, err)
			power, err := store.GetPower()
			requirePhaseSave(t, err)
			star, err := store.GetStar(0)
			requirePhaseSave(t, err)
			gotCommit := commitRecord(t, store)
			if gotCommit.CommitSeq != original.CommitSeq+1 || savedCargo.Size == 0 {
				t.Fatal("the existing ship and turn counters must advance")
			}
			if tc.mode == "segment" {
				if gotCommit.Kind != db.CommitKindSegment || p.Ships != 2 || p.Conditions[model.AtmosToxic] != 50 ||
					p.Info[0].Resource != 1000 || star.AP[0] != 0 || len(free) != 1 || free[0] != 1 {
					t.Fatal("a movement segment must not build a container or allocate a ship number")
				}
				return
			}
			wantID := tc.recycle
			if wantID == 0 {
				wantID = 3
			}
			newShip, err := store.GetShip(wantID)
			requirePhaseSave(t, err)
			t.Logf("head=%d next=%d size=%d toxic=%d stock=%d ships counted=%d AP=%d free=%v",
				p.Ships, newShip.NextShip, newShip.Size, p.Conditions[model.AtmosToxic], p.Info[0].Resource, power[0].ShipsOwned, star.AP[0], free)
			if star.AP[0] != 6 {
				t.Fatal("the container must not contribute a ship to AP before its first ship pass")
			}
			if gotCommit.Kind != db.CommitKindUpdate || p.Ships != wantID || newShip.NextShip != oldShip.Number ||
				!newShip.Alive || newShip.Type != model.OtypeToxWC || newShip.Size != 0 || newShip.Special.Waste.Toxic != 20 ||
				p.Conditions[model.AtmosToxic] != 30 || p.Info[0].Resource != 991 || power[0].ShipsOwned != 1 || len(free) != 0 {
				t.Fatal("new container must debit stock, prepend once, and skip this update's ship pass")
			}
			if tc.name == "fresh" {
				requirePhaseSave(t, store.Close())
				next := runTurnPhases(t, path, "segment", 10)
				planet, err := next.GetPlanet(0, 0)
				requirePhaseSave(t, err)
				gov, err := next.GetShip(2)
				requirePhaseSave(t, err)
				container, err := next.GetShip(wantID)
				requirePhaseSave(t, err)
				star, err := next.GetStar(0)
				requirePhaseSave(t, err)
				t.Logf("next cold segment: head=%d link=%d container size=%d AP=%d stock=%d",
					planet.Ships, gov.NextShip, container.Size, star.AP[0], planet.Info[0].Resource)
				if commitRecord(t, next).Kind != db.CommitKindSegment || planet.Ships != 2 ||
					gov.NextShip != wantID || container.NextShip != 0 || container.Size == 0 || !container.Alive ||
					star.AP[0] != 6 || planet.Info[0].Resource != 991 {
					t.Fatal("reopen and next segment must process the container and rebuild both existing ships without income")
				}
			}
		})
	}
}
