package game

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func TestPlanetGunsWideInputs(t *testing.T) {
	for _, points := range []uint64{256_000, 1 << 63, math.MaxUint64} {
		if got := planetGuns(points); got != 20 {
			t.Errorf("wide planetary gun input %d: got %d, want 20", points, got)
		}
	}
}

// The defender occupies a contiguous set of sectors, each with a settled
// mobilization of 100. Ship #1 belongs to the other race and is in orbit.
func seedPlanetGuns(t *testing.T, sectors, destruct uint16) string {
	t.Helper()
	f := newTurnPhaseFixture("Battery")
	f.star.AP[0], f.star.AP[1] = 10, 10
	p := f.planet
	p.MaxX, p.MaxY, p.Ships = 3, 4, 1
	p.Sectors = make([]model.Sector, 12)
	for i := range p.Sectors {
		p.Sectors[i] = model.Sector{Type: model.SectorLand, Condition: model.SectorLand, Fert: 100}
		if i < int(sectors) {
			sec := &p.Sectors[i]
			sec.Owner, sec.Race, sec.Popn, sec.Mobilization = 1, 1, 20, 100
		}
	}
	populationTotals(p)
	p.Info[0].MobSet, p.Info[0].Guns, p.Info[0].Destruct = 100, 7, destruct
	ship := phaseCargo(1)
	ship.Owner, ship.Race = 2, 2
	ship.Guns, ship.Primary, ship.PrimType = model.GunPrimary, 1, caliberHeavy
	ship.Destruct, ship.Retaliate = 1, 1
	path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{ship}, 0)
	// This fixture submits a real player-directed bombardment. Give the
	// attacking race an active leader, as an enrolled commander would have.
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { requirePhaseSave(t, store.Close()) }()
	attacker, err := store.GetRace(2)
	requirePhaseSave(t, err)
	if attacker == nil {
		t.Fatal("missing bombardment race")
	}
	attacker.Governor[0].Active = true
	requirePhaseSave(t, store.PutRace(attacker))
	return path
}

func openPlanetGunsActor(t *testing.T, path string, bombardment bool) (*State, *db.Store, func()) {
	t.Helper()
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	cfg := testConfig(t, path)
	if bombardment {
		// A one-strength shot has radius 0.4. Raise only the fixture's
		// damage rate so it destroys the center without hitting neighbors.
		cfg.SectorDamage = 100
	}
	s, err := New(cfg, store, Options{Now: func() time.Time { return mirrorTurnClock }})
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	onActor(t, s, func() { s.testRandom = legacyFixtureRNG(27) })
	closeWithoutFlush := func() {
		t.Helper()
		if s.Mode() == ModeStopped {
			return
		}
		onActor(t, s, func() { s.setMode(ModeHalted) })
		if err := s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
			t.Fatalf("close without shutdown flush: %v", err)
		}
		requirePhaseSave(t, store.Close())
	}
	t.Cleanup(closeWithoutFlush)
	return s, store, closeWithoutFlush
}

func readPlanetGuns(t *testing.T, store *db.Store) *model.Planet {
	t.Helper()
	p, err := store.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	if p == nil {
		t.Fatal("battery planet is missing")
	}
	return p
}

func dispatchPlanetGuns(t *testing.T, s *State, player int, command string) string {
	t.Helper()
	responder := &recordingResponder{}
	requirePhaseSave(t, s.HandleCommand(ctxT(t, 10*time.Second), player, 0, command, responder))
	if s.Mode() != ModeServing {
		t.Fatalf("%s left engine %s: %s", command, s.Mode(), responder.text())
	}
	return responder.text()
}

func checkPlanetGuns(t *testing.T, stage string, p *model.Planet, sectors uint16, guns uint8) {
	t.Helper()
	info := p.Info[0]
	if info.NumSectsOwned != sectors || info.MobPoints != uint64(sectors)*100 || info.Guns != guns {
		t.Fatalf("%s: sectors=%d mob=%d guns=%d; want %d/%d/%d",
			stage, info.NumSectsOwned, info.MobPoints, info.Guns, sectors, sectors*100, guns)
	}
}

func TestPlanetGunsFullUpdateAndDefend(t *testing.T) {
	for _, tc := range []struct {
		sectors uint16
		guns    uint8
	}{{9, 0}, {10, 1}} {
		t.Run(fmt.Sprint(tc.sectors), func(t *testing.T) {
			path := seedPlanetGuns(t, tc.sectors, 30)
			seed, err := db.Open(path)
			requirePhaseSave(t, err)
			issuer, err := seed.GetRace(1)
			requirePhaseSave(t, err)
			activateFixtureGovernor(issuer, 0)
			requirePhaseSave(t, seed.PutRace(issuer))
			requirePhaseSave(t, seed.Close())
			s, store, stop := openPlanetGunsActor(t, path, false)
			initial := commitRecord(t, store)
			requirePhaseSave(t, s.TriggerUpdate(ctxT(t, 10*time.Second)))
			committed := commitRecord(t, store)
			if committed.Kind != "update" || committed.CommitSeq != initial.CommitSeq+1 {
				t.Fatalf("no full-update commit: %+v", committed)
			}
			checkPlanetGuns(t, "full update", readPlanetGuns(t, store), tc.sectors, tc.guns)
			stop()

			// Open the store first. Startup or a shutdown flush cannot
			// repair or recalculate the derived count being asserted.
			cold, err := db.Open(path)
			requirePhaseSave(t, err)
			checkPlanetGuns(t, "cold full update", readPlanetGuns(t, cold), tc.sectors, tc.guns)
			requirePhaseSave(t, cold.Close())

			s, store, _ = openPlanetGunsActor(t, path, false)
			onActor(t, s, func() { s.dirs[0][0].Level = model.LevelPlan })
			before := readPlanetGuns(t, store).Info[0].Destruct
			if before <= 20 {
				t.Fatalf("defend fixture has insufficient ammunition to distinguish the gun cap: %d", before)
			}
			out := dispatchPlanetGuns(t, s, 1, "defend #1 0,0 99")
			after := readPlanetGuns(t, store).Info[0].Destruct
			if tc.guns == 0 {
				if after != before || !strings.Contains(out, "No attack - 0 guns") {
					t.Fatalf("zero-gun defend: ammunition %d -> %d, output %q", before, after, out)
				}
			} else if after != before-1 || !strings.Contains(out, "attacked") && !strings.Contains(out, "DESTROYED") {
				t.Fatalf("one-gun defend: ammunition %d -> %d, output %q", before, after, out)
			}
		})
	}
}

func TestPlanetGunsAfterBombardment(t *testing.T) {
	for _, tc := range []struct {
		sectors uint16
		guns    uint8
	}{{10, 0}, {11, 1}} {
		t.Run(fmt.Sprint(tc.sectors), func(t *testing.T) {
			path := seedPlanetGuns(t, tc.sectors, 0) // no defending ammunition
			s, store, stop := openPlanetGunsActor(t, path, true)
			out := dispatchPlanetGuns(t, s, 2, "bombard #1 1,0 1")
			check := func(stage string, store *db.Store) {
				t.Helper()
				p := readPlanetGuns(t, store)
				if sec := p.SectorAt(1, 0); sec.Owner != 0 || sec.Mobilization != 0 || sec.Condition != model.SectorWasted {
					t.Fatalf("%s did not destroy the targeted battery sector: %+v, output %q", stage, sec, out)
				}
				// Bombardment recalculates mobilization/readiness and guns.
				// It leaves the owned-sector census to the next full update.
				info := p.Info[0]
				if info.MobPoints != uint64(tc.sectors-1)*100 || info.Guns != tc.guns {
					t.Fatalf("%s: mob=%d guns=%d; want %d/%d", stage, info.MobPoints, info.Guns, (tc.sectors-1)*100, tc.guns)
				}
			}
			check("bombardment command", store)
			stop()
			cold, err := db.Open(path)
			requirePhaseSave(t, err)
			defer func() { requirePhaseSave(t, cold.Close()) }()
			check("cold bombardment", cold)
		})
	}
}
