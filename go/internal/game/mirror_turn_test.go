package game

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

const mirrorTurnSeed = 27

var mirrorTurnClock = time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC)

func seedMirrorTurn(t *testing.T, aimed bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mirror.db")
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	star := &model.Star{Name: "Sol", NumPlanets: 1, Gravity: 1}
	star.PlanetNames[0] = "Mirror"
	star.AP[0] = 5
	planet := &model.Planet{
		Type: model.PlanetEarth, MaxX: 1, MaxY: 1, Ships: 1,
		ExplTimer: 5, Popn: 20, TotalResources: 1,
		Sectors: []model.Sector{{Owner: 1, Race: 1, Popn: 20, Eff: 100, Fert: 100,
			Condition: model.SectorLand, Type: model.SectorLand, Resource: 1}},
	}
	planet.Conditions[model.AtmosRTemp], planet.Conditions[model.AtmosTemp] = 10, 10
	planet.Info[0] = model.PlInfo{NumSectsOwned: 1, Popn: 20, AutoRep: 2}
	race := &model.Race{PlayerNum: 1, Name: "Race", Metabolism: 1, NumberSexes: 2}
	race.Conditions[model.AtmosTemp] = 10
	race.Likes[model.SectorLand], race.Likes[model.SectorPlated] = 1, 1
	ship := &model.Ship{Number: 1, Type: model.StypeMirror, Owner: 1, Race: 1,
		WhatOrbits: model.LevelPlan, Alive: true, Active: true, Mass: 1, BaseMass: 1}
	if aimed {
		ship.Special.AimedAt = &model.AimedAtSpecial{Level: model.LevelPlan, Intensity: 37}
	}
	cfg := testConfig(t, path)
	record := &db.UniverseRecord{Seed: mirrorTurnSeed, Stars: 1, Planets: 1, MinPlanets: 1,
		MaxPlanets: 1, Generator: "mirror-fixture", InitializedAt: mirrorTurnClock, Tool: "test"}
	schedule := &db.ScheduleRecord{NextUpdate: mirrorTurnClock.Add(time.Hour),
		NextSegment: mirrorTurnClock.Add(30 * time.Minute), SavedAt: mirrorTurnClock,
		UpdateMinutes: cfg.DefaultUpdateMinutes, MovesPerUpdate: cfg.MovesPerUpdate}
	for _, err := range []error{
		store.PutUniverse(&model.StarData{NumStars: 1}, []*model.Star{star}, []*model.Planet{planet}, record),
		store.PutRace(race), store.PutShip(ship), store.PutSchedule(schedule),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return path
}

type mirrorSave struct {
	records map[string]string
	planet  *model.Planet
	commit  *db.CommitRecord
	timing  *db.ScheduleRecord
	reports []string
}

func readMirrorSave(t *testing.T, path string) mirrorSave {
	t.Helper()
	records := commandFixtureRecords(t, stringMustReadFactoryBuild(t, path))
	// PowerBlocks also uses real wall time, independently of the actor clock.
	key := fmt.Sprintf("%x/%x", db.BucketBlocks, []byte("power_blocks"))
	if row, ok := records[key]; ok {
		var power model.PowerBlocks
		if err := json.Unmarshal([]byte(row), &power); err != nil {
			t.Fatal(err)
		}
		power.Time = ""
		records[key] = factoryBuildJSON(t, &power)
	}
	// Telegrams have a real wall-clock prefix even with Options.Now. Keep
	// their exact keys, sequence, order and body in deterministic comparisons.
	var keys []string
	prefix := fmt.Sprintf("%x/", db.BucketTelegrams)
	for key := range records {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var reports []string
	for _, key := range keys {
		msg := records[key]
		line := strings.IndexByte(msg, '\n')
		if line < 0 {
			t.Fatalf("missing fixture telegram body: %q", msg)
		}
		records[key] = msg[line:]
		reports = append(reports, msg[line:])
	}
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	planet, a := store.GetPlanet(0, 0)
	timing, b := store.GetSchedule()
	if a != nil || b != nil || planet == nil || timing == nil {
		t.Fatal("missing durable Mirror fixture state", a, b)
	}
	return mirrorSave{records, planet, commitRecord(t, store), timing, reports}
}

func TestCR10MirrorTurnOrder(t *testing.T) {
	t.Parallel()
	for _, aimed := range []bool{true, false} {
		t.Run(fmt.Sprintf("aimed=%t", aimed), func(t *testing.T) {
			path := seedMirrorTurn(t, aimed)
			prior := readMirrorSave(t, path)
			runMirrorTurnChild(t, path, "update", false)
			got := readMirrorSave(t, path)
			p := got.planet
			report := strings.Join(got.reports, "\n")
			t.Logf("first update temp=%d production=%dr %df %dd capacity=%d report=%q",
				p.Conditions[model.AtmosTemp], p.Info[0].ProdRes, p.Info[0].ProdFuel, p.Info[0].ProdDest, p.MaxPopn, report)
			wantTemp, wantReport := int16(10), "\nFrom /Sol/Mirror\nTotal      Prod: 1r 1f 0d\n"
			if aimed {
				wantTemp, wantReport = 50, "\nFrom /Sol/Mirror\nTemp: 10 to 50\nTotal      Prod: 1r 1f 0d\n"
			}
			if p.Conditions[model.AtmosTemp] != wantTemp || report != wantReport ||
				p.Conditions[model.AtmosRTemp] != 10 || p.Info[0].ProdRes != 1 || p.Info[0].ProdFuel != 1 ||
				p.Info[0].ProdDest != 0 || p.Info[0].Resource != 1 || p.Info[0].Fuel != 1 ||
				p.Popn != 20 || p.MaxPopn != 10100 || p.Sectors[0].Resource != 0 ||
				got.commit.CommitSeq != prior.commit.CommitSeq+1 || got.commit.Kind != db.CommitKindUpdate ||
				got.commit.Turn != 1 || got.commit.Segment != 0 || got.timing.NumUpdates != 1 || got.timing.NumSegments != 0 {
				t.Fatalf("first update did not commit the expected Mirror and production report, wanted temp=%d and report=%q", wantTemp, wantReport)
			}
		})
	}
}

func TestCR10MirrorTurnAtomicity(t *testing.T) {
	t.Parallel()
	reference := seedMirrorTurn(t, true)
	runMirrorTurnChild(t, reference, "update", false)
	warm := readMirrorSave(t, reference)
	if warm.planet.Conditions[model.AtmosTemp] != 50 || len(warm.reports) != 1 {
		t.Fatal("reference update must persist the warmed planet and its report")
	}
	for _, tc := range []struct {
		mode string
		kill bool
	}{
		{"segment", false},
		{"abort", false},
		{"kill-inside", true},
		{"kill-after", true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			path := seedMirrorTurn(t, true)
			old := readMirrorSave(t, path)
			runMirrorTurnChild(t, path, tc.mode, tc.kill)
			// This is the first cold read, before starting a replacement game.
			got := readMirrorSave(t, path)
			switch tc.mode {
			case "segment":
				if !reflect.DeepEqual(got.planet, old.planet) || len(got.reports) != 0 ||
					got.commit.CommitSeq != old.commit.CommitSeq+1 || got.commit.Kind != db.CommitKindSegment ||
					got.commit.Turn != 0 || got.commit.Segment != 1 || got.timing.NumUpdates != 0 || got.timing.NumSegments != 1 {
					t.Fatalf("movement segment ran part of the planet update: %+v", got)
				}
			case "abort", "kill-inside":
				if !reflect.DeepEqual(old, got) {
					t.Fatal("failed update changed durable world, schedule, record or mailbox")
				}
				runMirrorTurnChild(t, path, "update", false)
				if recovered := readMirrorSave(t, path); !reflect.DeepEqual(warm, recovered) {
					t.Fatal("retry after cold reopen did not produce the complete first update")
				}
			case "kill-after":
				if !reflect.DeepEqual(warm, got) {
					t.Fatal("process death after commit did not preserve the complete update")
				}
			}
		})
	}
}

func TestCR10MirrorTurnRestart(t *testing.T) {
	t.Parallel()
	// Compare the uninterrupted PRNG stream against an engine reopen in
	// the same test process. This exercises world restoration without
	// pretending that a process-global stream lives in the database.
	continuous := seedMirrorTurn(t, true)
	reopened := seedMirrorTurn(t, true)
	runMirrorTurnChild(t, continuous, "pair", false)
	runMirrorTurnChild(t, reopened, "pair-reopen", false)
	if a, b := readMirrorSave(t, continuous), readMirrorSave(t, reopened); !reflect.DeepEqual(a, b) ||
		a.commit.CommitSeq != 3 || a.commit.Turn != 2 || a.timing.NumUpdates != 2 {
		t.Fatal("same seed yielded different worlds after engine reopen")
	}

	// A fresh process requires an explicit new seed. Test the same cold
	// checkpoint with the same explicit seed in a process that stayed live
	// and in a separate replacement process.
	reseeded := seedMirrorTurn(t, true)
	restarted := seedMirrorTurn(t, true)
	runMirrorTurnChild(t, reseeded, "pair-reseed", false)
	runMirrorTurnChild(t, restarted, "update", false)
	runMirrorTurnChild(t, restarted, "update", false)
	if a, b := readMirrorSave(t, reseeded), readMirrorSave(t, restarted); !reflect.DeepEqual(a, b) ||
		b.commit.CommitSeq != 3 || b.commit.Turn != 2 || b.timing.NumUpdates != 2 {
		t.Fatal("explicitly seeded process restart changed the continuation")
	}
}

func runMirrorTurnChild(t *testing.T, path, mode string, kill bool) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestCR10MirrorTurnChild$") //nolint:gosec // own test executable
	cmd.Env = append(os.Environ(), "GB_CR10_MIRROR_PATH="+path, "GB_CR10_MIRROR_MODE="+mode)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	var log strings.Builder
	sawBoundary := false
	scan := bufio.NewScanner(stdout)
	for scan.Scan() {
		line := scan.Text()
		log.WriteString(line + "\n")
		if line == "GB_CR10_MIRROR_BOUNDARY" && kill && !sawBoundary {
			sawBoundary = true
			if err = cmd.Process.Signal(syscall.SIGKILL); err != nil {
				t.Error(err)
			}
		}
	}
	waitErr := cmd.Wait()
	if kill {
		if cmd.ProcessState == nil {
			t.Fatalf("child wait returned no process state: %v", waitErr)
		}
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !sawBoundary || !ok ||
			!status.Signaled() || status.Signal() != syscall.SIGKILL || ctx.Err() != nil {
			t.Errorf("missing intended process kill in mode %s: %v\n%s", mode, waitErr, log.String())
		}
	} else if waitErr != nil {
		t.Errorf("child mode %s failed: %v\n%s\n%s", mode, waitErr, log.String(), stderr.String())
	}
	if err := scan.Err(); err != nil || strings.Contains(stderr.String(), "DATA RACE") {
		t.Fatalf("child output error or race in %s: %v\n%s", mode, err, stderr.String())
	}
}

func TestCR10MirrorTurnChild(t *testing.T) {
	path, mode := os.Getenv("GB_CR10_MIRROR_PATH"), os.Getenv("GB_CR10_MIRROR_MODE")
	if path == "" {
		return
	}
	t.Setenv("GODEBUG", "randseednop=0") // isolated process; production RNG is unmodified
	open := func() (*State, *db.Store) {
		store, err := db.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		s, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
		if err != nil || s.Mode() != ModeServing {
			t.Fatalf("fixture did not reopen SERVING: %v", err)
		}
		return s, store
	}
	closeWithoutFlush := func(s *State, store *db.Store) {
		if s.Mode() != ModeHalted {
			onActor(t, s, func() { s.halt("test process exits without a shutdown commit", "") })
		}
		if err := s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s, store := open()
	seed := func() { onActor(t, s, func() { rand.Seed(mirrorTurnSeed) }) } //nolint:staticcheck // test-only global stream, in its own process
	seed()
	boundary := func() { fmt.Println("GB_CR10_MIRROR_BOUNDARY"); <-make(chan struct{}) }
	switch mode {
	case "kill-after":
		s.testHooks = &testHooks{afterCommit: func(string) { boundary() }}
	case "kill-inside", "abort":
		s.testHooks = &testHooks{midTurn: func(update bool) {
			p, err := store.GetPlanet(0, 0)
			world := s.planets[0][0]
			if !update || err != nil || p == nil || p.Conditions[model.AtmosTemp] != 10 ||
				world.Conditions[model.AtmosTemp] != 50 || world.Info[0].Resource != 1 ||
				len(s.effects.telegrams) != 1 {
				panic("fault must follow warmed in-memory planet and staged telegram, with unchanged store")
			}
		}}
		store.SetCommitFault(func(stage string) error {
			if stage == "after-write" {
				if mode == "kill-inside" {
					boundary()
				}
				return errors.New("rollback Mirror update in transaction")
			}
			return nil
		})
	}
	if mode == "segment" {
		if err := s.TriggerSegment(ctxT(t, 10*time.Second)); err != nil {
			t.Fatal(err)
		}
	} else {
		err := s.TriggerUpdate(ctxT(t, 10*time.Second))
		if mode == "abort" {
			reason, _ := s.HaltDetails()
			if !errors.Is(err, ErrHalted) || s.Mode() != ModeHalted || !strings.Contains(reason, "rollback Mirror update in transaction") {
				t.Fatalf("expected transaction rollback and HALTED, got %v, %s", err, reason)
			}
			onActor(t, s, func() {
				p := s.planets[0][0]
				if p.Conditions[model.AtmosTemp] != 10 || p.Info[0].Resource != 0 ||
					s.sched.numUpdates != 0 || s.effects.active || len(s.effects.telegrams) != 0 {
					t.Error("rollback did not restore the original planet, counters and effects")
				}
			})
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if strings.HasPrefix(mode, "pair") {
		if mode == "pair-reopen" {
			closeWithoutFlush(s, store)
			s, store = open()
		}
		if mode == "pair-reseed" {
			seed()
		}
		if err := s.TriggerUpdate(ctxT(t, 10*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	closeWithoutFlush(s, store)
}
