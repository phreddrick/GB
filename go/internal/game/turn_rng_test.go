package game

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func useCR15LegacyRecord(t *testing.T, store *db.Store) {
	t.Helper()
	rec := commitRecord(t, store)
	rec.SchemaVersion, rec.TurnRNG = 1, ""
	requirePhaseSave(t, store.DeleteMeta(db.KeyTurnRNGRequired))
	writeCR15CommitRecord(t, store, rec)
}

func writeCR15CommitRecord(t *testing.T, store *db.Store, rec *db.CommitRecord) {
	t.Helper()
	raw, err := json.Marshal(rec)
	requirePhaseSave(t, err)
	requirePhaseSave(t, store.PutMeta(db.KeyCommit, raw))
}

func seedCR15Fleet(t *testing.T) string {
	t.Helper()
	f := newTurnPhaseFixture("Determinism")
	f.planet.Ships = 2
	slowFirst, slowSecond, fast := phaseCargo(2), phaseCargo(80), phaseCargo(1)
	slowFirst.NextShip, slowSecond.NextShip = slowSecond.Number, fast.Number
	fast.Speed, fast.MaxSpeed = 1, 1
	for _, ship := range []*model.Ship{slowFirst, slowSecond, fast} {
		ship.Rad, ship.Popn = 35, 7
	}
	return seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{fast, slowSecond, slowFirst}, 0)
}

type rngTurnSnapshot struct {
	digest, rng string
	seq         uint64
	turn, seg   int
	ships       [3]string
}

func readCR15(t *testing.T, path string) rngTurnSnapshot {
	t.Helper()
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	rec := commitRecord(t, store)
	out := rngTurnSnapshot{digest: digest(t, store), rng: rec.TurnRNG, seq: rec.CommitSeq, turn: rec.Turn, seg: rec.Segment}
	for i, n := range []uint32{1, 2, 80} {
		ship, err := store.GetShip(n)
		requirePhaseSave(t, err)
		out.ships[i] = fmt.Sprintf("%d:%t/%d/%d", n, ship.Active, ship.Rad, ship.Popn)
	}
	return out
}

func runCR15(t *testing.T, path, mode string, reversedLoad bool) {
	t.Helper()
	exe, err := os.Executable()
	requirePhaseSave(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, exe, "-test.run=^TestCR15Child$") //nolint:gosec // own test binary
	child.Env = append(os.Environ(), "GB_CR15_PATH="+path, "GB_CR15_MODE="+mode, fmt.Sprintf("GB_CR15_REVERSE=%t", reversedLoad))
	output, err := child.CombinedOutput()
	if strings.HasPrefix(mode, "kill-") {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) || !strings.Contains(string(output), "CR15 BOUNDARY "+mode+"\n") {
			t.Fatalf("did not reach %s: %v\n%s", mode, err, output)
		}
		status, ok := exit.Sys().(syscall.WaitStatus)
		if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Fatalf("child did not die by SIGKILL: %v\n%s", err, output)
		}
	} else if err != nil {
		t.Fatalf("actor child %s: %v\n%s", mode, err, output)
	}
	if strings.Contains(string(output), "DATA RACE") {
		t.Fatalf("reported race in %s: %s", mode, output)
	}
}

func TestCR15Child(t *testing.T) {
	path, mode := os.Getenv("GB_CR15_PATH"), os.Getenv("GB_CR15_MODE")
	if path == "" {
		return
	}
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	s, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	if s.Mode() != ModeServing || s.testRandom != nil {
		t.Fatalf("fixture requires a SERVING actor using its real checkpoint, got %s", s.Mode())
	}
	onActor(t, s, func() {
		s.testHooks = &testHooks{afterTurnShipLoad: func() {
			ids := s.orderedShipIDs()
			if os.Getenv("GB_CR15_REVERSE") == "true" {
				slices.Reverse(ids)
			}
			reloaded := make(map[uint32]*model.Ship, len(ids))
			for _, id := range ids {
				reloaded[id] = s.ships[id]
			}
			s.ships = reloaded
		}}
	})
	old := commitRecord(t, store).TurnRNG
	assertDrawn := func() {
		drawn, e := db.EncodeTurnRNG(s.turnRandom.source)
		requirePhaseSave(t, e)
		if drawn == old {
			panic("CR15 crash control requires a consumed RNG checkpoint")
		}
	}
	kill := func() {
		assertDrawn()
		fmt.Println("CR15 BOUNDARY " + mode)
		if e := syscall.Kill(os.Getpid(), syscall.SIGKILL); e != nil {
			panic(e)
		}
		select {}
	}
	switch mode {
	case "kill-after":
		onActor(t, s, func() { s.testHooks.afterCommit = func(string) { kill() } })
	case "kill-body":
		onActor(t, s, func() { s.testHooks.midTurn = func(bool) { kill() } })
	case "kill-before", "kill-inside", "abort":
		store.SetCommitFault(func(stage string) error {
			if mode == "kill-before" && stage == "before-write" || mode == "kill-inside" && stage == "after-write" {
				kill()
			}
			if mode == "abort" && stage == "after-write" {
				assertDrawn()
				return errors.New("abort world plus RNG")
			}
			return nil
		})
	}
	ctx, cancel := context.WithTimeout(ctxT(t, 20*time.Second), 15*time.Second)
	defer cancel()
	if mode == "segment" {
		requirePhaseSave(t, s.TriggerSegment(ctx))
	} else if err = s.TriggerUpdate(ctx); mode == "abort" {
		reason, _ := s.HaltDetails()
		if !errors.Is(err, ErrHalted) || !strings.Contains(reason, "abort world plus RNG") {
			t.Fatalf("wrong abort outcome: %v, %s", err, reason)
		}
		onActor(t, s, func() {
			got, e := db.EncodeTurnRNG(s.turnRandom.source)
			requirePhaseSave(t, e)
			if got != old {
				t.Error("rollback did not restore the actor's old RNG")
			}
		})
	} else {
		requirePhaseSave(t, err)
	}
	if mode == "sequence" {
		requirePhaseSave(t, s.TriggerSegment(ctx))
		requirePhaseSave(t, s.TriggerUpdate(ctx))
	}
	if mode == "shutdown" {
		before := commitRecord(t, store)
		requirePhaseSave(t, s.Stop(ctx))
		after := commitRecord(t, store)
		if after.Kind != db.CommitKindShutdown || after.TurnRNG != before.TurnRNG {
			t.Errorf("shutdown changed the turn stream: %s -> %s", before.TurnRNG, after.TurnRNG)
		}
		return
	}
	if s.Mode() == ModeServing {
		onActor(t, s, func() { s.halt("test exits without a shutdown commit", "") })
	}
	if err := s.Stop(ctx); !errors.Is(err, ErrHaltedNotFlushed) {
		t.Fatal(err)
	}
}

func TestCR15TurnOrderAndColdContinuation(t *testing.T) {
	t.Parallel()
	one := seedCR15Fleet(t)
	old := readCR15(t, one)
	runCR15(t, one, "update", false)
	first := readCR15(t, one)
	t.Logf("old fleet %v, first update %v, digest %s", old.ships, first.ships, first.digest)
	// Original C visits IDs 2, 80, then 1: ascending IDs in speed 0,
	// followed by the lower ID in speed 1. The draws use Go ChaCha8.
	if want := [3]string{"1:true/15/6", "2:true/23/6", "80:true/22/6"}; first.ships != want {
		t.Fatalf("ship outcomes violate C speed-band/ID order: %v, want %v", first.ships, want)
	}
	if first.rng == old.rng || first.seq != old.seq+1 || first.turn != 1 {
		t.Fatal("update did not advance the world and RNG together")
	}
	for i := range 4 {
		path := seedCR15Fleet(t)
		runCR15(t, path, "update", i%2 == 0)
		if again := readCR15(t, path); again != first {
			t.Fatalf("same seed and reversed map load changed first update: %v, want %v", again, first)
		}
	}
	runCR15(t, one, "segment", true)
	moved := readCR15(t, one)
	if moved.rng == first.rng || moved.turn != 1 || moved.seg != 1 || moved.seq != first.seq+1 {
		t.Fatal("movement-only segment did not commit its draws and its own counters")
	}
	runCR15(t, one, "update", false)
	sequence := seedCR15Fleet(t)
	runCR15(t, sequence, "sequence", true)
	expected := readCR15(t, sequence)
	if actual := readCR15(t, one); actual != expected || actual.turn != 2 || actual.seg != 0 {
		t.Fatalf("restarted sequence diverged: %v, uninterrupted %v", actual, expected)
	}
}

func TestCR15CrashCheckpoint(t *testing.T) {
	t.Parallel()
	path := seedCR15Fleet(t)
	runCR15(t, path, "update", false)
	first := readCR15(t, path)
	runCR15(t, path, "update", false)
	next := readCR15(t, path)
	for _, mode := range []string{"abort", "kill-body", "kill-before", "kill-inside", "kill-after"} {
		t.Run(mode, func(t *testing.T) {
			path := seedCR15Fleet(t)
			before := readCR15(t, path)
			runCR15(t, path, mode, true)
			// Cold-open the database before any actor can restore a schedule.
			expected := before
			if mode == "kill-after" {
				expected = first
			}
			if actual := readCR15(t, path); actual != expected {
				t.Fatalf("first cold reopen at %s: %v, want %v", mode, actual, expected)
			}
			runCR15(t, path, "update", false)
			replayed := first
			if mode == "kill-after" {
				replayed = next
			}
			if actual := readCR15(t, path); actual != replayed {
				t.Fatalf("replay at %s: %v, want %v", mode, actual, replayed)
			}
		})
	}
	runCR15(t, path, "shutdown", false)
}

func TestCR15WeaponPassOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		shipFixture func() []*model.Ship
		check       func(*testing.T, *db.Store)
	}{
		{"mines", cr15Mines, func(t *testing.T, store *db.Store) {
			reports, _, err := store.ReadNewsFrom(model.NewsCombat, 0)
			requirePhaseSave(t, err)
			assertCR15ReportOrder(t, reports, shipDisplayName(cr15Mines()[2]), shipDisplayName(cr15Mines()[0]), "detonated")
		}},
		{"ABM", cr15ABMs, func(t *testing.T, store *db.Store) {
			first, err := store.GetShip(3)
			requirePhaseSave(t, err)
			second, err := store.GetShip(6)
			requirePhaseSave(t, err)
			target, err := store.GetShip(11)
			requirePhaseSave(t, err)
			if first.Destruct != 0 || second.Destruct != 80 || target.Alive || target.WhoKilled != 1 {
				t.Fatalf("first ABM must alone intercept: ammo=%d/%d, missile alive=%v killer=%d", first.Destruct, second.Destruct, target.Alive, target.WhoKilled)
			}
		}},
		{"planet-missiles", cr15Missiles, func(t *testing.T, store *db.Store) {
			reports, err := store.ReadAndClearTelegrams(2, 0)
			requirePhaseSave(t, err)
			assertCR15ReportOrder(t, reports, shipDisplayName(cr15Missiles()[1]), shipDisplayName(cr15Missiles()[0]), "bombards")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTurnPhaseFixture("Weapons")
			ships := tc.shipFixture()
			f.planet.Ships = ships[0].Number
			for i := 0; i+1 < len(ships); i++ {
				ships[i].NextShip = ships[i+1].Number
			}
			path := seedTurnPhases(t, []turnPhaseFixture{f}, ships, 0)
			runCR15(t, path, "update", true)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			defer func() { _ = store.Close() }()
			tc.check(t, store)
		})
	}
}

func assertCR15ReportOrder(t *testing.T, reports []string, first, second, action string) {
	t.Helper()
	var found []string
	for _, line := range reports {
		if strings.Contains(line, action) {
			found = append(found, line)
		}
	}
	if len(found) != 2 || !strings.Contains(found[0], first) || !strings.Contains(found[1], second) {
		t.Fatalf("wrong durable %s order: %q", action, reports)
	}
}

func cr15Mines() []*model.Ship {
	first, second, enemy := phaseCargo(3), phaseCargo(6), phaseCargo(11)
	for _, sh := range []*model.Ship{first, second} {
		sh.Type, sh.On, sh.Special.Trigger = model.StypeMine, true, &model.TriggerSpecial{Radius: 5}
	}
	enemy.Owner, enemy.Race = 2, 2
	return []*model.Ship{second, enemy, first}
}

func cr15ABMs() []*model.Ship {
	first, second := phaseCargo(3), phaseCargo(6)
	for _, sh := range []*model.Ship{first, second} {
		sh.Type, sh.On, sh.Docked, sh.WhatDest = model.OtypeABM, true, true, model.LevelPlan
		sh.Destruct, sh.MaxDestruct, sh.Retaliate, sh.Tech = 80, 80, 80, 100
		sh.Guns, sh.Primary, sh.PrimType, sh.Popn, sh.MaxCrew = model.GunPrimary, 80, 3, 80, 80
	}
	return []*model.Ship{second, cr15Missiles()[0], first}
}

func cr15Missiles() []*model.Ship {
	second, first := phaseCargo(11), phaseCargo(4)
	for _, sh := range []*model.Ship{second, first} {
		sh.Type, sh.Race, sh.Owner, sh.On = model.StypeMissile, 2, 2, true
		sh.WhatDest, sh.Destruct, sh.MaxDestruct = model.LevelPlan, 100, 100
		sh.Special.Impact = &model.ImpactSpecial{}
	}
	return []*model.Ship{second, first}
}

func TestCR15CheckedCommandUsesIndependentStream(t *testing.T) {
	t.Parallel()
	for _, abort := range []bool{false, true} {
		t.Run(fmt.Sprintf("failed-commit=%t", abort), func(t *testing.T) {
			f := surfaceLandFixture(t, 5, 1)
			start := digest(t, f.store)
			before := commitRecord(t, f.store)
			stream, ref := legacyFixtureRNG(9), legacyFixtureRNG(9)
			onActor(t, f.state, func() { f.state.commandRandom = stream })
			if abort {
				f.store.SetMetaFault(func(stage string) error {
					if stage == "surface-land.write:2" {
						return errors.New("abort checked landing")
					}
					return nil
				})
			}
			resp := &recordingResponder{}
			issueSurfaceLandCommand(t, f, 1, "land #77 0,0", resp)
			_ = ref.Intn(100) // successful legacy eligibility consumes exactly one crash roll
			onActor(t, f.state, func() {
				if stream.Int63() != ref.Int63() {
					t.Error("landing did not consume one draw from the command stream")
				}
				rng, err := db.EncodeTurnRNG(f.state.turnRandom.source)
				requirePhaseSave(t, err)
				if rng != before.TurnRNG {
					t.Error("command advanced the actor's turn stream")
				}
			})
			if !sameCommitRecord(before, commitRecord(t, f.store)) {
				t.Fatal("command rewrote the durable turn checkpoint")
			}
			landed := strings.Contains(resp.text(), " landed on planet.")
			if abort {
				if landed || f.state.Mode() != ModeHalted || digest(t, f.store) != start {
					t.Fatal("aborted command changed durable state, reported success or stayed serving")
				}
			} else if !landed || f.state.Mode() != ModeServing || !surfaceSaved(t, f).ship.Docked {
				t.Fatal("checked landing did not commit while leaving the turn RNG unchanged")
			}
		})
	}
}

func TestCR15LegacyCheckpointAndCorruption(t *testing.T) {
	t.Parallel()
	for _, makeLegacy := range []string{"v1", "no record", "no universe record"} {
		t.Run(makeLegacy, func(t *testing.T) {
			path := seedCR15Fleet(t)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			useCR15LegacyRecord(t, store)
			if makeLegacy != "v1" {
				requirePhaseSave(t, store.DeleteMeta(db.KeyCommit))
			}
			if makeLegacy == "no universe record" {
				requirePhaseSave(t, store.DeleteMeta(db.KeyUniverse))
			}
			old := rawMeta(t, store, db.KeyCommit)
			cfg := testConfig(t, path)
			s, err := New(cfg, store, Options{Now: func() time.Time { return mirrorTurnClock }})
			requirePhaseSave(t, err)
			if s.Mode() != ModeServing || !reflect.DeepEqual(old, rawMeta(t, store, db.KeyCommit)) {
				t.Fatal("legacy startup must serve without writing an RNG checkpoint")
			}
			wantSeed := int64(27) // seed recorded by seedTurnPhases
			if makeLegacy == "no universe record" {
				wantSeed = 0
			}
			wantRNG, err := db.EncodeTurnRNG(db.NewTurnRNG(wantSeed))
			requirePhaseSave(t, err)
			onActor(t, s, func() {
				got, err := db.EncodeTurnRNG(s.turnRandom.source)
				if err != nil || got != wantRNG {
					t.Errorf("legacy stream did not derive from seed %d: got %q, want %q, err=%v", wantSeed, got, wantRNG, err)
				}
			})
			requirePhaseSave(t, s.TriggerUpdate(ctxT(t, 10*time.Second)))
			rec := commitRecord(t, store)
			if rec.SchemaVersion != db.CommitSchemaVersion || rec.TurnRNG == "" {
				t.Fatal("first successful update did not persist the migration checkpoint")
			}
			onActor(t, s, func() { s.halt("fixture exits without a shutdown commit", "") })
			if err := s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
				t.Fatal(err)
			}
			requirePhaseSave(t, store.Close())
			runCR15(t, path, "segment", true)
			if got := readCR15(t, path); got.turn != 1 || got.seg != 1 || got.rng == rec.TurnRNG {
				t.Fatal("legacy migration did not enable restart continuation")
			}
		})
	}
	for _, corrupt := range []string{"rng removed", "rng null", "duplicate RNG field", "checksum", "commit removed", "v1 replacement", "marker removed", "schedule ahead", "segment ahead"} {
		t.Run(corrupt, func(t *testing.T) {
			path := seedCR15Fleet(t)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			defer func() { _ = store.Close() }()
			rec := commitRecord(t, store)
			switch corrupt {
			case "commit removed":
				requirePhaseSave(t, store.DeleteMeta(db.KeyCommit))
			case "v1 replacement":
				rec.SchemaVersion, rec.TurnRNG = 1, ""
				writeCR15CommitRecord(t, store, rec)
			case "marker removed":
				requirePhaseSave(t, store.DeleteMeta(db.KeyTurnRNGRequired))
			case "schedule ahead", "segment ahead":
				schedule, err := store.GetSchedule()
				requirePhaseSave(t, err)
				if corrupt == "schedule ahead" {
					schedule.NumUpdates++
				} else {
					schedule.NumSegments++
				}
				requirePhaseSave(t, store.PutSchedule(schedule))
			default:
				raw := string(rawMeta(t, store, db.KeyCommit))
				switch corrupt {
				case "rng removed":
					raw = strings.Replace(raw, `,"turn_rng":"`+rec.TurnRNG+`"`, "", 1)
				case "rng null":
					raw = strings.Replace(raw, `"`+rec.TurnRNG+`"`, "null", 1)
				case "duplicate RNG field":
					raw = raw[:len(raw)-1] + `,"turn_rng":"` + rec.TurnRNG + `"}`
				case "checksum":
					raw = strings.Replace(raw, rec.TurnRNG, rec.TurnRNG[:48]+"aa"+rec.TurnRNG[50:], 1)
				}
				requirePhaseSave(t, store.PutMeta(db.KeyCommit, []byte(raw)))
			}
			before, writes := digest(t, store), store.WriteCount()
			s, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
			requirePhaseSave(t, err)
			reason, _ := s.HaltDetails()
			if s.Mode() != ModeHalted || !strings.Contains(reason, "CORRUPT_STORE") {
				t.Fatalf("damaged checkpoint started in %s: %s", s.Mode(), reason)
			}
			if corrupt == "v1 replacement" && !strings.Contains(reason, "legacy commit record cannot replace a required turn RNG checkpoint") {
				t.Fatalf("wrong refusal for legacy replacement: %q", reason)
			}
			if err := s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
				t.Fatal(err)
			}
			if digest(t, store) != before || store.WriteCount() != writes {
				t.Fatal("startup modified a store with corrupted checkpoint metadata")
			}
		})
	}
}

func BenchmarkCR15OrderedFleet(b *testing.B) {
	s := &State{ships: make(map[uint32]*model.Ship)}
	for n := range uint32(16000) {
		s.ships[n+1] = &model.Ship{Number: n + 1}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = s.orderedShipIDs()
	}
}

func TestCR15ReadbackRejectsCheckpointOnlyMismatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		abort bool
	}{
		{name: "previous", abort: true},
		{name: "intended"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store, _ := newTestEngine(t, true)
			reg := &fakeRegistry{}
			s.SetRegistry(reg)
			prev := commitRecord(t, store)
			var original, altered db.CommitRecord
			var injectErr error
			onActor(t, s, func() {
				if tc.abort {
					store.SetCommitFault(func(stage string) error {
						if stage == "after-write" {
							return errors.New("abort before changing only the checkpoint")
						}
						return nil
					})
				}
				s.testHooks = &testHooks{
					midTurn: func(bool) { s.notifyRace(1, "checkpoint mismatch test notice") },
					afterCommit: func(string) {
						var rec *db.CommitRecord
						rec, injectErr = store.GetCommitRecord()
						if injectErr != nil || rec == nil {
							return
						}
						original, altered = *rec, *rec
						source, err := db.DecodeTurnRNG(rec.TurnRNG)
						if err != nil {
							injectErr = err
							return
						}
						_ = source.Uint64()
						altered.TurnRNG, injectErr = db.EncodeTurnRNG(source)
						if injectErr != nil {
							return
						}
						raw, err := json.Marshal(&altered)
						if err != nil {
							injectErr = err
							return
						}
						injectErr = store.PutMeta(db.KeyCommit, raw)
						panic("injected outcome read-back with only the RNG changed")
					},
				}
			})
			err := s.TriggerUpdate(ctxT(t, 10*time.Second))
			requirePhaseSave(t, injectErr)
			reason, _ := s.HaltDetails()
			if !errors.Is(err, ErrHalted) || s.Mode() != ModeHalted ||
				!strings.Contains(reason, "changed unexpectedly") || !strings.Contains(reason, "outcome uncertain") {
				t.Fatalf("checkpoint-only read-back was not classified as unexpected and uncertain: %v, %q", err, reason)
			}
			seq := prev.CommitSeq + 1
			if tc.abort {
				seq = prev.CommitSeq
			}
			if original.CommitSeq != seq || original.TurnRNG == altered.TurnRNG || !reflect.DeepEqual(commitRecord(t, store), &altered) {
				t.Fatal("the intended valid checkpoint-only substitution did not reach durable read-back")
			}
			if s.Metrics().Commits.Value("update", "uncertain") != 1 || strings.Contains(reg.all(), "checkpoint mismatch test notice") {
				t.Fatal("the uncertain outcome was not counted or released a staged notice")
			}
		})
	}
}

func TestCR15HomingMissileFiresAfterMoving(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"update", "segment"} {
		for _, tc := range []struct {
			name     string
			distance float64
			impacts  bool
		}{
			{name: "crosses-trigger", distance: 150, impacts: true},
			{name: "stays-outside", distance: 240},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				star := newTurnPhaseFixture("Intercept")
				missile, target := phaseCargo(1), phaseCargo(2)
				missile.Type, missile.On, missile.Speed, missile.MaxSpeed = model.StypeMissile, true, 1, 1
				missile.Tech, missile.Destruct, missile.MaxDestruct = 100, 100, 100
				missile.WhatOrbits, missile.WhatDest, missile.DestShipNo = model.LevelStar, model.LevelShip, target.Number
				target.Owner, target.Race, target.XPos, target.WhatOrbits = 2, 2, 400, model.LevelStar
				missile.XPos = target.XPos - tc.distance
				missile.NextShip = target.Number
				star.star.Ships = missile.Number
				// Keep the missile row observable after non-planet impact, which
				// takes place before retirement. This dormant aim pins the row.
				witness := phaseWreckWitness(3, 1)
				path := seedTurnPhases(t, []turnPhaseFixture{star}, []*model.Ship{missile, target, witness}, 0)
				trigger := testConfig(t, path).StrikeDistanceFactor * float64(missile.Speed)
				if tc.distance <= trigger {
					t.Fatal("missile must start outside its trigger radius")
				}

				runCR15(t, path, mode, false)
				store, err := db.Open(path)
				requirePhaseSave(t, err)
				defer func() { _ = store.Close() }()
				saved, err := store.GetShip(missile.Number)
				requirePhaseSave(t, err)
				victim, err := store.GetShip(target.Number)
				requirePhaseSave(t, err)
				if saved.Fuel >= missile.Fuel || saved.XPos <= missile.XPos || saved.WhatDest != model.LevelShip {
					t.Fatalf("missile did not move toward its ship target: x=%f fuel=%f dest=%d", saved.XPos, saved.Fuel, saved.WhatDest)
				}
				if (victim.XPos-saved.XPos <= trigger) != tc.impacts {
					t.Fatalf("unexpected range after movement: missile x=%f target x=%f trigger=%f", saved.XPos, victim.XPos, trigger)
				}
				if saved.Alive == tc.impacts {
					t.Fatalf("missile did not resolve against post-movement range: alive=%v, want impact=%v", saved.Alive, tc.impacts)
				}
				reports, err := store.ReadAndClearTelegrams(2, 0)
				requirePhaseSave(t, err)
				if (len(reports) > 0) != tc.impacts {
					t.Fatalf("target mailbox did not reflect missile impact: %q", reports)
				}
			})
		}
	}
}

func TestCR15QuiescedShutdownMigratesLegacyCheckpoint(t *testing.T) {
	path := seedCR15Fleet(t)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	useCR15LegacyRecord(t, store)
	before := commitRecord(t, store)
	requirePhaseSave(t, store.PutMaintenance(&db.MaintenanceRecord{
		SchemaVersion: db.MaintenanceSchemaVersion, Quiesced: true,
		SetAt: mirrorTurnClock, Reason: "fixture already quiesced",
	}))
	s, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	if s.Mode() != ModeQuiesced || !sameCommitRecord(before, commitRecord(t, store)) {
		t.Fatal("legacy world must start quiesced without migrating on open")
	}
	requirePhaseSave(t, s.Stop(ctxT(t, 10*time.Second)))
	after := commitRecord(t, store)
	wantRNG, err := db.EncodeTurnRNG(db.NewTurnRNG(27))
	requirePhaseSave(t, err)
	if after.SchemaVersion != db.CommitSchemaVersion || after.Kind != db.CommitKindShutdown ||
		after.CommitSeq != before.CommitSeq+1 || after.Turn != before.Turn || after.Segment != before.Segment ||
		after.TurnRNG != wantRNG {
		t.Fatalf("quiesced shutdown did not migrate directly from the legacy seed with unchanged counters: %+v", after)
	}
}
