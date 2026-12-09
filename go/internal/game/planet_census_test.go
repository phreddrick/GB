package game

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func TestCR12CensusAtTurnBoundary(t *testing.T) {
	for _, mode := range []string{"update", "segment"} {
		t.Run(mode, func(t *testing.T) {
			f := newTurnPhaseFixture("Primary")
			f.planet.Ships = 1
			asteroidStar := newTurnPhaseFixture("Second")
			asteroidStar.planet.Type = model.PlanetAsteroid
			capital := phaseCargo(1)
			capital.Type, capital.Docked, capital.WhatDest = model.OtypeGov, true, model.LevelPlan
			path := seedTurnPhases(t, []turnPhaseFixture{f, asteroidStar}, []*model.Ship{capital}, 0)
			store := runTurnPhases(t, path, mode, 27)
			race, err := store.GetRace(1)
			requirePhaseSave(t, err)
			data, err := store.GetStarData()
			requirePhaseSave(t, err)
			t.Logf("controlled=%d points=%d AP=%d victory=%d", race.ControlledPlanets, race.PlanetPoints, data.AP[0], race.VictoryTurns)
			points := uint64(7) // seed 27: two stability draws, Earth weight six, asteroid one
			if mode == "segment" {
				points = 8 // no stability draw in a segment
			}
			if race.ControlledPlanets != 1 || race.PlanetPoints != points {
				t.Fatal("the census owes an Earth majority and points from Earth plus the occupied asteroid")
			}
			if mode == "update" && (uint64(data.AP[0]) != race.PlanetPoints || race.VictoryTurns != 1) {
				t.Fatal("a full update must pay the governed race's census and advance its streak")
			}
			if mode == "segment" && (data.AP[0] != 0 || race.VictoryTurns != 0) {
				t.Fatal("a segment must not pay universe AP or advance victory")
			}
		})
	}
}

func TestCR12PointWeightOracle(t *testing.T) {
	path := seedTurnPhases(t, []turnPhaseFixture{newTurnPhaseFixture("Weights")}, nil, 0)
	runTurnPhases(t, path, "point-weights", 27)
}

// Runs in the isolated phase test process. The intervals come from
// executed original C endpoint checks, with Go's own seeded stream.
func checkCR12PointWeightOracle(t *testing.T, seed int64) {
	t.Helper()
	stream := legacyFixtureRNG(seed)
	s := &State{testRandom: stream}
	ref := rand.New(rand.NewSource(seed)) //nolint:gosec // fixture RNG reference
	for _, w := range []struct {
		kind      uint8
		low, high int
	}{
		{model.PlanetEarth, 5, 8}, {model.PlanetGasGiant, 8, 20}, {model.PlanetMars, 2, 3},
		{model.PlanetWater, 2, 3}, {model.PlanetIceball, 2, 3}, {model.PlanetForest, 2, 3},
		{model.PlanetDesert, 2, 3}, {model.PlanetAsteroid, 1, 1}, {model.PlanetDesert + 1, 0, 0},
	} {
		gotMin, gotMax := w.high, w.low
		for range 256 {
			want := w.low
			if w.low != w.high {
				want += ref.Intn(w.high - w.low + 1)
			}
			got := s.planetPoints(w.kind)
			if got != want {
				t.Fatalf("planet kind %d: weight %d, want %d", w.kind, got, want)
			}
			gotMin, gotMax = min(gotMin, got), max(gotMax, got)
		}
		if gotMin != w.low || gotMax != w.high {
			t.Fatalf("planet kind %d: saw endpoints [%d,%d], want [%d,%d]", w.kind, gotMin, gotMax, w.low, w.high)
		}
	}
	gotNext := stream.Int63() //nolint:gosec // compare the intentionally seeded game stream
	if gotNext != ref.Int63() {
		t.Fatal("unexpected RNG draw after planet weights")
	}
}

// The C harness in the CR-12 review evidence executes planet_points for
// both endpoints of every range. A ship-free segment isolates the exact
// number and ordering of those draws in Go, including independent draws
// for co-occupants, no draw for an asteroid or empty planet, and no payout.
func TestCR12CensusSegmentWeights(t *testing.T) {
	f := newTurnPhaseFixture("Inner")
	g := newTurnPhaseFixture("Outer")
	earth := f.planet
	setCensusOwners(earth, 1, 2, 1, 2) // two sectors each, neither has a majority
	f.otherPlanets = []*model.Planet{
		censusPlanet(model.PlanetAsteroid, 1),
		censusPlanet(model.PlanetMars, 0),       // empty planet must not draw
		censusPlanet(model.PlanetMars, 0, 2, 0), // one of three is below majority
		censusPlanet(model.PlanetWater, 1),
	}
	g.planet = censusPlanet(model.PlanetGasGiant, 1, 2, 1) // two of three is a majority
	g.otherPlanets = []*model.Planet{
		censusPlanet(model.PlanetIceball, 2),
		censusPlanet(model.PlanetForest, 1),
		censusPlanet(model.PlanetDesert, 2),
		censusPlanet(model.PlanetDesert+1, 2), // unknown weight is zero; still non-asteroid
	}
	path := seedTurnPhases(t, []turnPhaseFixture{f, g}, nil, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	seedCensusRecords(t, store, [2]uint16{4, 2}, [2]uint64{9, 7}, [2]uint8{249, 7}, 4)
	requirePhaseSave(t, store.Close())

	const seed = 27
	// Independent stream calculation from the C traversal and weight table.
	ref := rand.New(rand.NewSource(seed)) //nolint:gosec // fixture RNG reference
	firstEarth, secondEarth := 5+ref.Intn(4), 5+ref.Intn(4)
	secondMars := 2 + ref.Intn(2)
	firstWater := 2 + ref.Intn(2)
	firstGas, secondGas := 8+ref.Intn(13), 8+ref.Intn(13)
	secondIce, firstForest, secondDesert := 2+ref.Intn(2), 2+ref.Intn(2), 2+ref.Intn(2)
	if firstEarth == secondEarth || firstGas == secondGas {
		t.Fatal("seed must distinguish per-race draws")
	}
	perRound := [2]int{firstEarth + 1 + firstWater + firstGas + firstForest,
		secondEarth + secondMars + secondGas + secondIce + secondDesert}
	for segments := range 2 {
		store := runTurnPhases(t, path, "segment", seed)
		want := [2]censusRow{
			{4 + uint16(segments+1)*3, 9 + uint64((segments+1)*perRound[0]), 249, 4}, //nolint:gosec // bounded positive fixture weights
			{2 + uint16(segments+1)*3, 7 + uint64((segments+1)*perRound[1]), 7, 4},   //nolint:gosec // bounded positive fixture weights
		}
		assertCensus(t, store, want)
		record := commitRecord(t, store)
		if record.Kind != db.CommitKindSegment || int(record.Segment) != segments+1 || record.Turn != 0 {
			t.Fatalf("unexpected segment commit %+v", record)
		}
		requirePhaseSave(t, store.Close())
	}

	// The full update must reset the previous segment totals. Compare against
	// a fresh world with identical authoritative pre-planet ownership.
	fresh := seedTurnPhases(t, []turnPhaseFixture{f, g}, nil, 0)
	direct := runTurnPhases(t, fresh, "update", seed)
	settled := runTurnPhases(t, path, "update", seed)
	for i := 1; i <= 2; i++ {
		want, err := direct.GetRace(i)
		requirePhaseSave(t, err)
		got, err := settled.GetRace(i)
		requirePhaseSave(t, err)
		if got.ControlledPlanets != 3 || got.ControlledPlanets != want.ControlledPlanets || got.PlanetPoints != want.PlanetPoints {
			t.Fatalf("full update did not replace prior segment totals for race %d: control=%d points=%d, fresh=%d,%d",
				i, got.ControlledPlanets, got.PlanetPoints, want.ControlledPlanets, want.PlanetPoints)
		}
	}
}

func setCensusOwners(p *model.Planet, owners ...uint8) {
	if len(owners) == 0 || len(owners) > 4 {
		panic("census fixture requires one to four sectors")
	}
	p.MaxX, p.MaxY = uint8(len(owners)), 1 //nolint:gosec // fixture width is checked above
	p.Sectors = make([]model.Sector, len(owners))
	p.Info = [model.MaxPlayers]model.PlInfo{}
	p.Popn, p.TotalResources = 0, 0
	for i, owner := range owners {
		p.Sectors[i] = model.Sector{Condition: model.SectorLand, Type: model.SectorLand}
		if owner == 0 {
			continue
		}
		p.Sectors[i].Owner, p.Sectors[i].Race, p.Sectors[i].Popn = owner, owner, 20
		p.Sectors[i].Eff, p.Sectors[i].Fert = 100, 100
		p.Info[owner-1].NumSectsOwned++
		p.Info[owner-1].Popn += 20
		p.Popn += 20
	}
}

func censusPlanet(kind uint8, owners ...uint8) *model.Planet {
	planet := newTurnPhaseFixture("Fixture").planet
	planet.Type = kind
	setCensusOwners(planet, owners...)
	return planet
}

type censusRow struct {
	control uint16
	points  uint64
	ap      uint8
	streak  uint16
}

func seedCensusRecords(t *testing.T, store *db.Store, control [2]uint16, points [2]uint64, ap [2]uint8, streak uint16) {
	t.Helper()
	data, err := store.GetStarData()
	requirePhaseSave(t, err)
	for i := range control {
		r, err := store.GetRace(i + 1)
		requirePhaseSave(t, err)
		r.ControlledPlanets, r.PlanetPoints, r.VictoryTurns = control[i], points[i], streak
		requirePhaseSave(t, store.PutRace(r))
		data.AP[i] = ap[i]
	}
	requirePhaseSave(t, store.PutStarData(data))
}

func assertCensus(t *testing.T, store *db.Store, want [2]censusRow) {
	t.Helper()
	data, err := store.GetStarData()
	requirePhaseSave(t, err)
	for i, expected := range want {
		r, err := store.GetRace(i + 1)
		requirePhaseSave(t, err)
		got := censusRow{r.ControlledPlanets, r.PlanetPoints, data.AP[i], r.VictoryTurns}
		if got != expected {
			t.Errorf("race %d durable census/AP/streak got %+v want %+v", i+1, got, expected)
		}
	}
}

func TestCR12CensusCommitAndColdReopen(t *testing.T) {
	// At nova stage 14 the original colony is removed during planet work.
	// Its pre-work Earth occupation earns both control and the last payout.
	for _, mode := range []string{"update", "abort", "kill-inside", "kill-after"} {
		t.Run(mode, func(t *testing.T) {
			f := newTurnPhaseFixture("Nova")
			f.star.NovaStage = 13
			g := newTurnPhaseFixture("Capital")
			g.planet = censusPlanet(model.PlanetAsteroid, 0)
			g.planet.Ships = 1
			capital := phaseCargo(1)
			capital.Type, capital.Docked, capital.WhatDest = model.OtypeGov, true, model.LevelPlan
			capital.StOrbits, capital.DestStar = 1, 1
			path := seedTurnPhases(t, []turnPhaseFixture{f, g}, []*model.Ship{capital}, 0)
			before, err := db.Open(path)
			requirePhaseSave(t, err)
			seedCensusRecords(t, before, [2]uint16{19, 21}, [2]uint64{11, 22}, [2]uint8{249, 3}, 4)
			old := digest(t, before)
			requirePhaseSave(t, before.Close())
			store := runTurnPhases(t, path, mode, 27)
			if mode == "abort" || mode == "kill-inside" {
				if digest(t, store) != old {
					t.Fatal("aborted transaction changed the census, payout, victory, or another world record")
				}
				return
			}
			planet, err := store.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			if planet.Info[0].NumSectsOwned != 0 {
				t.Fatal("nova must clear the census witness during planet work")
			}
			assertCensus(t, store, [2]censusRow{{1, 8, 255, 5}, {0, 0, 3, 5}})
			record := commitRecord(t, store)
			schedule, err := store.GetSchedule()
			requirePhaseSave(t, err)
			if record.CommitSeq != 2 || record.Kind != db.CommitKindUpdate || record.Turn != 1 ||
				schedule.NumUpdates != 1 || schedule.NumSegments != 0 {
				t.Fatalf("census and cap must share the committed update and schedule: %+v %+v", record, schedule)
			}

			// Reopen in another process. Once the colony was lost, it earns
			// neither points nor control on the next real update.
			requirePhaseSave(t, store.Close())
			next := runTurnPhases(t, path, "update", 27)
			assertCensus(t, next, [2]censusRow{{0, 0, 255, 6}, {0, 0, 3, 6}})
		})
	}
}

func TestCR12RoadmapSixOfEleven(t *testing.T) {
	stars := []turnPhaseFixture{newTurnPhaseFixture("Inner"), newTurnPhaseFixture("Outer")}
	for i := range stars {
		for j := range 6 - i {
			owners := []uint8{1, 2, 1}
			if i == 1 {
				owners = []uint8{1, 2, 2}
			}
			p := censusPlanet(model.PlanetEarth, owners...)
			stars[i].star.PlanetNames[j] = fmt.Sprintf("Planet%d", j)
			if j == 0 {
				stars[i].planet = p
			} else {
				stars[i].otherPlanets = append(stars[i].otherPlanets, p)
			}
		}
	}
	path := seedTurnPhases(t, stars, nil, 0)
	store := runTurnPhases(t, path, "update", 27)
	for i, want := range [2]uint16{6, 5} {
		race, err := store.GetRace(i + 1)
		requirePhaseSave(t, err)
		if race.ControlledPlanets != want || race.PlanetPoints < 55 || race.PlanetPoints > 88 {
			t.Errorf("race %d: control=%d want=%d, points=%d must include all eleven planets", i+1, race.ControlledPlanets, want, race.PlanetPoints)
		}
	}
}

func TestCR12VictoryAndReports(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			// Twenty non-asteroids set the victory and translation thresholds
			// at two and one. Ten asteroids must not raise those thresholds.
			stars := make([]turnPhaseFixture, 3)
			for i := range stars {
				stars[i] = newTurnPhaseFixture(fmt.Sprintf("Star%d", i))
				for j := range 10 {
					var owner, kind uint8
					if i == 0 {
						switch j {
						case 0, 1:
							owner = 1
						case 2, 3:
							owner = 2
						case 4:
							owner = 3
						}
					}
					if i == 2 {
						kind = model.PlanetAsteroid
					}
					p := censusPlanet(kind, owner)
					stars[i].star.PlanetNames[j] = fmt.Sprintf("Planet%d", j)
					if j == 0 {
						stars[i].planet = p
					} else {
						stars[i].otherPlanets = append(stars[i].otherPlanets, p)
					}
				}
			}
			path := seedTurnPhases(t, stars, nil, 0)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			defer func() { _ = store.Close() }()
			seedCensusRecords(t, store, [2]uint16{}, [2]uint64{}, [2]uint8{19, 17}, 4)
			issuer, err := store.GetRace(1)
			requirePhaseSave(t, err)
			activateFixtureGovernor(issuer, 0)
			requirePhaseSave(t, store.PutRace(issuer))
			second, err := store.GetRace(2)
			requirePhaseSave(t, err)
			second.VictoryTurns = 0
			requirePhaseSave(t, store.PutRace(second))
			requirePhaseSave(t, store.PutRace(&model.Race{PlayerNum: 3, Name: "Third", VictoryTurns: 4}))
			requirePhaseSave(t, store.PutRace(&model.Race{PlayerNum: 4, Name: "Fourth", VictoryTurns: 4}))
			cfg := testConfig(t, path)
			cfg.Victory = enabled
			reg := &fakeRegistry{}
			s, err := New(cfg, store, Options{Now: func() time.Time { return mirrorTurnClock }})
			requirePhaseSave(t, err)
			s.SetRegistry(reg)
			defer func() { _ = s.Stop(ctxT(t, 10*time.Second)) }()
			requirePhaseSave(t, s.TriggerSegment(ctxT(t, 10*time.Second)))
			first, err := store.GetRace(1)
			requirePhaseSave(t, err)
			if first.ControlledPlanets != 2 || first.VictoryTurns != 4 || strings.Contains(reg.all(), "*over*") {
				t.Fatal("a segment must accrue control without progressing or announcing victory")
			}
			s.testHooks = &testHooks{afterCommit: func(kind string) {
				if kind == db.CommitKindUpdate && strings.Contains(reg.all(), "now *over*") {
					t.Error("victory announced before the transaction outcome was installed")
				}
			}}
			requirePhaseSave(t, s.TriggerUpdate(ctxT(t, 10*time.Second)))
			data, err := store.GetStarData()
			requirePhaseSave(t, err)
			if data.AP[0] != 19 || data.AP[1] != 17 {
				t.Fatal("ungoverned races may earn points but must not receive universe AP")
			}
			for i, want := range []struct{ control, streak uint16 }{{2, 5}, {2, 1}, {1, 0}, {0, 0}} {
				r, err := store.GetRace(i + 1)
				requirePhaseSave(t, err)
				if r.ControlledPlanets != want.control || r.VictoryTurns != want.streak ||
					r.Translate[0] != 100 || r.Translate[1] != 100 || r.Translate[2] != 100 || r.Translate[3] != 0 {
					t.Errorf("unexpected persisted control, streak, or translation for race %d: control=%d streak=%d translation=%v",
						i+1, r.ControlledPlanets, r.VictoryTurns, r.Translate[:4])
				}
			}
			if got := strings.Contains(reg.all(), "This game of Galactic Bloodshed is now *over*"); got != enabled {
				t.Fatalf("unexpected victory announcement, enabled=%t: %s", enabled, reg.all())
			}
			if enabled && (!strings.Contains(reg.all(), "*** [ 1] First") || !strings.Contains(reg.all(), "+++ [ 2] Second") ||
				strings.Contains(reg.all(), "+++ [ 3] Third")) {
				t.Fatal("incorrect big or lesser winner announcement", reg.all())
			}
			for _, cmd := range []string{"profile", "rst", "victory"} {
				response := &recordingResponder{}
				requirePhaseSave(t, s.HandleCommand(ctxT(t, 5*time.Second), 1, 0, cmd, response))
				want := "Controlled planets: 2"
				if cmd == "victory" {
					want = "Victory conditions are not enabled"
					if enabled {
						want = "planets=2"
					}
				}
				if !strings.Contains(response.text(), want) {
					t.Errorf("%s did not show the census/gate: %s", cmd, response.text())
				}
			}
		})
	}
}

func TestCR12EnrolledEmpireAndDurableAP(t *testing.T) {
	f := newWalkFixture(t)
	f.command(t, "walk #77 6") // CR-17A checked debit in this enrolled colony
	before, err := f.store.GetStarData()
	requirePhaseSave(t, err)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		f.state.testHooks.orderPlanetSectors = func(p *model.Planet, _ []sectorCoord) {
			if p.StarNum == f.star && p.PlanetNum == f.planet && f.state.stars[f.star].AP[0] != 49 {
				t.Error("durable star debit was lost before legitimate update income")
			}
		}
	})
	requirePhaseSave(t, f.state.Quiesce(ctxT(t, 10*time.Second)))
	beforeRace, err := f.store.GetRace(1)
	requirePhaseSave(t, err)
	if err := f.state.TriggerUpdate(ctxT(t, 10*time.Second)); !errors.Is(err, ErrNotServing) {
		t.Fatalf("quiesced census should refuse update: %v", err)
	}
	frozen, err := f.store.GetRace(1)
	requirePhaseSave(t, err)
	if frozen.PlanetPoints != beforeRace.PlanetPoints || frozen.ControlledPlanets != beforeRace.ControlledPlanets {
		t.Fatal("quiesced update changed census")
	}
	requirePhaseSave(t, f.state.Resume(ctxT(t, 10*time.Second)))
	requirePhaseSave(t, f.state.TriggerUpdate(ctxT(t, 10*time.Second)))
	r, err := f.store.GetRace(1)
	requirePhaseSave(t, err)
	data, err := f.store.GetStarData()
	requirePhaseSave(t, err)
	if r.PlanetPoints < 5 || r.PlanetPoints > 8 || r.ControlledPlanets != 0 ||
		uint64(data.AP[0])-uint64(before.AP[0]) != r.PlanetPoints {
		t.Fatalf("enrolled homeworld minority must pay once: control=%d points=%d universe AP=%d→%d",
			r.ControlledPlanets, r.PlanetPoints, before.AP[0], data.AP[0])
	}
	f.restart(t)
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
	restored, err := f.store.GetRace(1)
	requirePhaseSave(t, err)
	if restored.ControlledPlanets != r.ControlledPlanets || restored.PlanetPoints != r.PlanetPoints {
		t.Fatal("enrolled empire's census was not restored")
	}
}

func TestCR12NewNormalEmpireCensus(t *testing.T) {
	f := newEnrollmentActor(t)
	enrollActor(t, f, actorEnrollmentRequest("operator"))
	enrollActor(t, f, actorEnrollmentRequest("account-2"))
	before, err := f.store.GetStarData()
	requirePhaseSave(t, err)
	requirePhaseSave(t, f.state.TriggerSegment(ctxT(t, 10*time.Second)))
	segmented, err := f.store.GetRace(2)
	requirePhaseSave(t, err)
	segmentData, err := f.store.GetStarData()
	requirePhaseSave(t, err)
	if segmented.PlanetPoints < 5 || segmented.PlanetPoints > 8 || segmented.ControlledPlanets != 0 || segmentData.AP[1] != before.AP[1] {
		t.Fatal("the new race's first segment must count its homeworld minority without paying")
	}
	requirePhaseSave(t, f.state.TriggerUpdate(ctxT(t, 10*time.Second)))
	f.restart(t)
	updated, err := f.store.GetRace(2)
	requirePhaseSave(t, err)
	data, err := f.store.GetStarData()
	requirePhaseSave(t, err)
	if updated.PlanetPoints < 5 || updated.PlanetPoints > 8 || updated.ControlledPlanets != 0 ||
		uint64(data.AP[1]) != uint64(before.AP[1])+updated.PlanetPoints {
		t.Fatalf("normal CR-07 homeworld census or payout after restart: control=%d points=%d universe AP=%d→%d",
			updated.ControlledPlanets, updated.PlanetPoints, before.AP[1], data.AP[1])
	}
}

func TestCR12UniverseIncomeSettlesVolatileDebit(t *testing.T) {
	f := newTurnPhaseFixture("Home")
	f.planet.Type, f.planet.Ships = model.PlanetAsteroid, 1
	capital := phaseCargo(1)
	capital.Type, capital.Docked, capital.WhatDest = model.OtypeGov, true, model.LevelPlan
	path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{capital}, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	data, err := store.GetStarData()
	requirePhaseSave(t, err)
	data.AP[0] = 10
	requirePhaseSave(t, store.PutStarData(data))
	cfg := testConfig(t, path)
	s, err := New(cfg, store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	defer func() { _ = s.Stop(ctxT(t, 10*time.Second)) }()
	// Isolate the volatile universe AP debit used by legacy commands. The
	// adjacent durable AP regression covers the real dispatcher separately.
	onActor(t, s, func() {
		s.deductAPs(1, 0, 1, 0, true)
		if s.sdata.AP[0] != 9 {
			t.Error("legacy universe debit must spend one AP in actor memory")
		}
	})
	assertCensus(t, store, [2]censusRow{{0, 0, 10, 0}, {0, 0, 0, 0}})

	// Tested separately from the segment flush so a last-minute store
	// reload could not hide the existing volatile debit before payout.
	requirePhaseSave(t, s.TriggerUpdate(ctxT(t, 10*time.Second)))
	assertCensus(t, store, [2]censusRow{{0, 1, 10, 1}, {0, 0, 0, 1}})
}

func TestCR12SporeColonyCountsOnItsFirstUpdate(t *testing.T) {
	f := newTurnPhaseFixture("Pod")
	f.planet = censusPlanet(model.PlanetEarth, 0)
	pod := &model.Ship{
		Number: 1, Type: model.StypePod, Owner: 1, Race: 1, Alive: true, Active: true,
		WhatOrbits: model.LevelStar, WhatDest: model.LevelUniv,
		Special: model.ShipSpecial{Pod: &model.PodSpecial{Temperature: 100}},
	}
	f.star.Ships = pod.Number
	path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{pod}, 0)
	before, err := db.Open(path)
	requirePhaseSave(t, err)
	planet, err := before.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	if planet.Sectors[0].Owner != 0 || planet.Info[0].NumSectsOwned != 0 {
		t.Fatal("spore target must start vacant")
	}
	requirePhaseSave(t, before.Close())

	// With one planet and one sector, seed 16 succeeds at the default
	// spore probability and then draws seven points for the new Earth colony.
	store := runTurnPhases(t, path, "update", 16)
	record := commitRecord(t, store)
	if record.Kind != db.CommitKindUpdate || record.Turn != 1 || record.Segment != 0 {
		t.Fatalf("cold state must be the first full update: %+v", record)
	}
	planet, err = store.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	spentPod, err := store.GetShip(pod.Number)
	requirePhaseSave(t, err)
	reports, err := store.ReadAndClearTelegrams(1, 0)
	requirePhaseSave(t, err)
	if spentPod != nil || planet.Sectors[0].Owner != 1 ||
		planet.Sectors[0].Popn == 0 || planet.Info[0].NumSectsOwned != 1 ||
		!strings.Contains(strings.Join(reports, "\n"), "meta-colony established on Target.") {
		t.Fatalf("the spore pod must leave a durable colony and report on the first update: pod=%+v sector=%+v reports=%q",
			spentPod, planet.Sectors[0], reports)
	}
	race, err := store.GetRace(1)
	requirePhaseSave(t, err)
	if race.ControlledPlanets != 1 || race.PlanetPoints != 7 {
		t.Fatalf("same-update spore colony must earn control=1 points=7: got control=%d points=%d",
			race.ControlledPlanets, race.PlanetPoints)
	}
	t.Logf("cold turn %d: pod spent, sector owner=%d, control=%d points=%d",
		record.Turn, planet.Sectors[0].Owner, race.ControlledPlanets, race.PlanetPoints)
}

func TestCR12ZeroTranslationThreshold(t *testing.T) {
	f := newTurnPhaseFixture("Tiny")
	f.planet = censusPlanet(model.PlanetEarth, 0)
	path := seedTurnPhases(t, []turnPhaseFixture{f}, nil, 0)
	for _, mode := range []string{"segment", "update"} {
		t.Run(mode, func(t *testing.T) {
			store := runTurnPhases(t, path, mode, 27)
			defer func() { _ = store.Close() }()
			// Original C uses 1*10/200 = 0. Translation is full-update-only.
			var want [2]int8
			if mode == "update" {
				want = [2]int8{100, 100}
			}
			for player := 1; player <= 2; player++ {
				race, err := store.GetRace(player)
				requirePhaseSave(t, err)
				if race.ControlledPlanets != 0 || race.PlanetPoints != 0 {
					t.Fatalf("race %d must have zero control and points in an empty universe", player)
				}
				if got := [2]int8(race.Translate[:2]); got != want {
					t.Errorf("zero-threshold translation on %s for race %d: got %v want %v", mode, player, got, want)
				}
			}
		})
	}
}
