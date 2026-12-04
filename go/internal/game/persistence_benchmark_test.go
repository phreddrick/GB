package game

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/platform/metrics"
	"github.com/phreddrick/GB/go/internal/universe"
	bolt "go.etcd.io/bbolt"
)

// BenchmarkCR25Persistence runs real actor turns against independent copies
// of the same seeded store. A caller must supply a disposable disk directory.
func BenchmarkCR25Persistence(b *testing.B) {
	dir := cr25Directory(b)
	template := filepath.Join(dir, "seed.db")
	fixture := cr25Seed(b, template)
	before := cr25ReadRows(b, template)
	for _, kind := range []turnKind{turnSegment, turnUpdate} {
		b.Run(string(kind), func(b *testing.B) {
			b.StopTimer()
			b.Logf("CR25_FIXTURE kind=%s n=%d %s", kind, b.N, cr25JSON(b, fixture))
			var pause, commit []float64
			for i := 1; i <= b.N; i++ {
				sample := cr25Run(b, dir, before, kind, false)
				b.Logf("CR25_SAMPLE kind=%s n=%d i=%d %s", kind, b.N, i, cr25JSON(b, sample))
				pause = append(pause, float64(sample.ActorNS))
				commit = append(commit, float64(sample.CommitNS))
			}
			cr25Report(b, "actor", pause)
			cr25Report(b, "commit", commit)
		})
	}
}

// TestCR25PersistenceRollback uses the same representative world but is
// separate from the timing samples. The injected error occurs after all
// proposed writes and before bbolt commits them.
func TestCR25PersistenceRollback(t *testing.T) {
	dir := cr25Directory(t)
	template := filepath.Join(dir, "seed.db")
	cr25Seed(t, template)
	before := cr25ReadRows(t, template)
	for _, kind := range []turnKind{turnSegment, turnUpdate} {
		t.Run(string(kind), func(t *testing.T) {
			cr25Run(t, dir, before, kind, true)
		})
	}
}

func cr25Report(b *testing.B, name string, samples []float64) {
	slices.Sort(samples)
	var total float64
	for _, sample := range samples {
		total += sample
	}
	b.ReportMetric(total/float64(len(samples))/1e6, name+"-mean-ms")
	for _, pct := range []int{50, 95, 100} {
		b.ReportMetric(samples[(len(samples)*pct+99)/100-1]/1e6, fmt.Sprintf("%s-p%d-ms", name, pct))
	}
	b.ReportMetric(0, "ns/op") // Only the explicitly bounded measurements are meaningful.
}

func cr25Directory(t testing.TB) string {
	t.Helper()
	root := os.Getenv("GB_CR25_BENCH_DIR")
	if root == "" {
		t.Skip("set GB_CR25_BENCH_DIR to a disposable directory on local persistent disk")
	}
	parent, err := os.OpenRoot(root)
	cr25Check(t, err)
	t.Cleanup(func() { cr25Check(t, parent.Close()) })
	dir, err := os.MkdirTemp(root, "cr25-")
	cr25Check(t, err)
	t.Cleanup(func() { cr25Check(t, parent.RemoveAll(filepath.Base(dir))) })
	return dir
}

type cr25Fixture struct {
	Stars, Planets, Sectors, Colonies, OwnedSectors, InitialPopulation, Races, Ships, MovingShips, Seed int
}

func cr25Seed(t testing.TB, path string) cr25Fixture {
	t.Helper()
	const seed, stars, races = 4242, 100, 4
	generated, err := universe.Generate(universe.Params{Stars: stars, MinPlanets: 2, MaxPlanets: 10}, seed)
	cr25Check(t, err)
	now := time.Now()
	fixture := cr25Fixture{Stars: stars, Planets: len(generated.Planets), Races: races, Seed: seed}
	owners := [races]model.Race{}
	for i := range owners {
		race := &owners[i]
		*race = model.Race{PlayerNum: i + 1, Name: fmt.Sprintf("Benchmark %d", i+1), Mass: 1,
			Tech: 60, Metabolism: 1, NumberSexes: 2, IQ: 100, Governors: 1}
		race.Governor[0] = model.Governor{Active: true, Money: 100000}
		for terrain := range race.Likes {
			race.Likes[terrain] = 1
		}
	}
	home := make(map[uint8]*model.Planet)
	var colonyCount [stars]int
	for _, planet := range generated.Planets {
		fixture.Sectors += len(planet.Sectors)
		if home[planet.StarNum] == nil {
			home[planet.StarNum] = planet
		}
		if planet.Type == model.PlanetAsteroid || colonyCount[planet.StarNum] == 2 {
			continue
		}
		colonyCount[planet.StarNum]++
		fixture.Colonies++
		race := planet.StarNum % races
		planet.Explored = true
		info := &planet.Info[race]
		info.Explored, info.Resource, info.Fuel, info.Destruct = true, 600, 500, 100
		for i := range min(12, len(planet.Sectors)) {
			sector := &planet.Sectors[i]
			sector.Owner, sector.Race, sector.Popn, sector.Eff = race+1, race+1, 24, 30
			info.NumSectsOwned++
			info.Popn += uint32(sector.Popn)
			planet.Popn += uint64(sector.Popn)
			fixture.OwnedSectors++
			fixture.InitialPopulation += int(sector.Popn)
		}
		generated.Stars[planet.StarNum].Explored |= uint64(1) << race
		generated.Stars[planet.StarNum].Inhabited |= uint64(1) << race
	}
	ships := make(map[uint32]*model.Ship)
	n := uint32(1)
	for _, star := range generated.Stars {
		race := star.Number % races
		planet := home[star.Number]
		for slot := range 6 {
			fixture.Ships++
			sh := &model.Ship{Number: n, Name: "Benchmark Ship", Type: model.StypeCargo, BuildCost: 100,
				Alive: true, Active: true, On: true, Owner: race + 1, Race: race + 1,
				StOrbits: star.Number, WhatOrbits: model.LevelStar, Fuel: 90, MaxFuel: 100,
				Popn: 20, MaxCrew: 100, BaseMass: 40, Mass: 60, Tech: 60, MaxSpeed: 5,
				XPos: star.XPos, YPos: star.YPos}
			switch {
			case slot < 3:
				fixture.MovingShips++
				sh.Speed = uint8(slot + 1)
				sh.Navigate = model.NavigateState{On: true, Turns: 8, Bearing: 90}
				fallthrough
			case slot == 3:
				sh.NextShip, star.Ships = star.Ships, n
			default:
				sh.WhatOrbits, sh.PNumOrbits = model.LevelPlan, planet.PlanetNum
				sh.XPos += planet.XPos
				sh.YPos += planet.YPos
				sh.NextShip, planet.Ships = planet.Ships, n
				if owners[race].GovShip == 0 {
					sh.Type, owners[race].GovShip = model.OtypeGov, n
				}
			}
			ships[n] = sh
			n++
		}
	}
	// A natural full-update nova-clearance event exercises durable offline
	// mail. The segment should not advance the nova or append this notice.
	generated.Stars[0].NovaStage = 15
	store, err := db.Open(path)
	cr25Check(t, err)
	defer func() { cr25Check(t, store.Close()) }()
	cr25Check(t, store.PutUniverse(generated.StarData, generated.Stars, generated.Planets, &db.UniverseRecord{
		Seed: seed, Stars: stars, Planets: fixture.Planets, MinPlanets: 2, MaxPlanets: 10,
		Generator: universe.GeneratorVersion, InitializedAt: now.UTC(), Tool: "cr25-benchmark"}))
	for i := range owners {
		cr25Check(t, store.PutRace(&owners[i]))
	}
	cr25Check(t, store.PutShipsBatch(ships))
	defaults := State{cfg: config.Default()}
	cr25Check(t, store.PutSchedule(defaults.scheduleRecord(defaults.freshSchedule(now), now)))
	cr25Check(t, store.PushTelegram(1, 0, "Preexisting CR-25 mail"))
	_, err = store.AppendNews(model.NewsCombat, "Preexisting CR-25 news")
	cr25Check(t, err)
	return fixture
}

type cr25Sample struct {
	ActorNS, CommitNS, FileBefore, FileAfter, PageWriteCalls int64
	AllocBytes, Allocs, HeapBefore, HeapAfter                uint64
	GCCycles                                                 uint32
	Payload                                                  cr25Payload
}

type cr25Payload struct {
	Rows, KeyBytes, ValueBytes, ChangedRows, NewMail, NewNews, NovaMail int
}

func cr25Run(t testing.TB, dir string, before cr25Rows, kind turnKind, abort bool) cr25Sample {
	t.Helper()
	f, err := os.CreateTemp(dir, "sample-*.db")
	cr25Check(t, err)
	path := f.Name()
	defer func() { cr25Check(t, os.Remove(path)) }()
	root, err := os.OpenRoot(dir)
	cr25Check(t, err)
	defer func() { cr25Check(t, root.Close()) }()
	source, err := root.Open("seed.db")
	cr25Check(t, err)
	_, copyErr := io.Copy(f, source)
	cr25Check(t, source.Close())
	cr25Check(t, copyErr)
	cr25Check(t, f.Sync())
	cr25Check(t, f.Close())

	cfg, _, err := config.Load("", config.MapEnv(map[string]string{
		"GB_DB_PATH": path, "GB_JWT_SECRET": "0123456789abcdef0123456789abcdef-test",
		"GB_ADMIN_TOKEN": "benchmark-only-not-live-credentials",
	}))
	cr25Check(t, err)
	store, err := db.Open(path)
	cr25Check(t, err)
	open := true
	defer func() {
		if open {
			cr25Check(t, store.Close())
		}
	}()
	registry := metrics.NewRegistry()
	s, err := New(cfg, store, Options{Registry: registry, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	cr25Check(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	defer func() {
		if s.Mode() != ModeStopped {
			stop, cancelStop := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancelStop()
			if errors.Is(s.Stop(stop), ErrShutdownTimeout) {
				open = false // the actor may still own the store
				t.Error("disposable benchmark actor did not stop")
			}
		}
	}()

	initial := cr25LiveState(t, store)
	fileBefore, err := os.Stat(path)
	cr25Check(t, err)
	writesBefore := store.WriteCount()
	fault := errors.New("CR-25 rollback witness")
	var progressStart, progressEnd uint64
	var reached bool
	store.SetCommitFault(func(stage string) error {
		switch stage {
		case "before-write":
			progressStart = s.progress.Load()
		case "after-write":
			progressEnd = s.progress.Load()
			reached = true
			if abort {
				return fault
			}
		}
		return nil
	})
	var memBefore, memAfter runtime.MemStats
	var pause time.Duration
	op := opSegment
	if kind == turnUpdate {
		op = opUpdate
	}
	runtime.GC()
	err = s.request(ctx, op, func() error {
		runtime.ReadMemStats(&memBefore)
		start := time.Now()
		e := s.runTurn(kind, "admin")
		pause = time.Since(start)
		runtime.ReadMemStats(&memAfter)
		return e
	})
	if err != nil && !errors.Is(err, ErrHalted) {
		t.Fatalf("%s actor request did not complete normally: %v", kind, err)
	}
	if !reached {
		t.Fatalf("%s never reached the end of its world transaction: %v", kind, err)
	}
	pageWrites := store.WriteCount() - writesBefore
	visible := cr25LiveState(t, store)
	if abort {
		if !errors.Is(err, ErrHalted) || s.Mode() != ModeHalted || initial != visible || pageWrites != 0 {
			t.Fatalf("%s abort changed the committed world or wrote pages: err=%v writes=%d", kind, err, pageWrites)
		}
	} else {
		cr25Check(t, err)
		if visible.digest == initial.digest || visible.commit.CommitSeq != initial.commit.CommitSeq+1 ||
			visible.commit.Kind != string(kind) || visible.commit.TurnRNG == "" {
			t.Fatalf("%s did not produce a new durable turn: %+v", kind, visible.commit)
		}
		// Prevent a second shutdown commit. This is after the timed,
		// normal turn and does not write any state.
		cr25Check(t, s.request(ctx, opTest, func() error { s.setMode(ModeHalted); return nil }))
	}
	fileAfter, err := os.Stat(path)
	cr25Check(t, err)
	if err := s.Stop(ctx); !errors.Is(err, ErrHaltedNotFlushed) {
		t.Fatalf("expected to close without a second commit: %v", err)
	}
	closeErr := store.Close()
	open = false
	cr25Check(t, closeErr)

	// Read the exact post-turn bytes before any restart initialization.
	after := cr25ReadRows(t, path)
	cold, err := db.Open(path)
	cr25Check(t, err)
	defer func() { cr25Check(t, cold.Close()) }()
	if got := cr25LiveState(t, cold); got != visible {
		t.Fatalf("%s first reopen disagrees on world digest, schedule or RNG", kind)
	}
	payload := cr25CountPayload(t, before, after, progressEnd-progressStart, !abort)
	if abort {
		if payload.NewMail != 0 || payload.NewNews != 0 {
			t.Fatal("aborted turn leaked durable effects")
		}
		return cr25Sample{}
	}
	if kind == turnUpdate {
		if visible.commit.Turn != initial.commit.Turn+1 || visible.commit.Segment != 0 || payload.NovaMail != 4 {
			t.Fatalf("full update counters or durable nova mail missing: %+v, %+v", visible.commit, payload)
		}
	} else if visible.commit.Turn != initial.commit.Turn || visible.commit.Segment != initial.commit.Segment+1 || payload.NewMail != 0 {
		t.Fatalf("movement boundary or unexpected durable mail: %+v, %+v", visible.commit, payload)
	}
	ship, err := cold.GetShip(1)
	cr25Check(t, err)
	if ship == nil || !ship.Alive || ship.Navigate.Turns >= 8 || ship.Fuel >= 90 {
		t.Fatalf("%s did not persist the seeded moving-ship witness: %+v", kind, ship)
	}
	if visible.commit.Turn != visible.schedule.NumUpdates || visible.commit.Segment != visible.schedule.NumSegments {
		t.Fatalf("%s committed inconsistent schedule counters", kind)
	}
	commitNS := cr25CommitNS(t, registry, kind)
	if commitNS > pause.Nanoseconds() || pageWrites <= 0 {
		t.Fatalf("%s inconsistent measured boundaries: actor=%v commit=%dns writes=%d", kind, pause, commitNS, pageWrites)
	}
	return cr25Sample{ActorNS: pause.Nanoseconds(), CommitNS: commitNS,
		FileBefore: fileBefore.Size(), FileAfter: fileAfter.Size(), PageWriteCalls: pageWrites,
		AllocBytes: memAfter.TotalAlloc - memBefore.TotalAlloc, Allocs: memAfter.Mallocs - memBefore.Mallocs,
		HeapBefore: memBefore.HeapAlloc, HeapAfter: memAfter.HeapAlloc, GCCycles: memAfter.NumGC - memBefore.NumGC,
		Payload: payload}
}

type cr25State struct {
	digest   string
	commit   db.CommitRecord
	schedule db.ScheduleRecord
}

func cr25LiveState(t testing.TB, store *db.Store) cr25State {
	t.Helper()
	digest, err := store.WorldDigest()
	cr25Check(t, err)
	commit, err := store.GetCommitRecord()
	cr25Check(t, err)
	schedule, err := store.GetSchedule()
	cr25Check(t, err)
	return cr25State{digest, *commit, *schedule}
}

func cr25CommitNS(t testing.TB, r *metrics.Registry, kind turnKind) int64 {
	t.Helper()
	var output bytes.Buffer
	_, err := r.WriteTo(&output)
	cr25Check(t, err)
	const metric = "gb_commit_duration_seconds"
	suffix := fmt.Sprintf("{kind=%q} ", kind)
	var seconds float64
	var count int
	for line := range strings.SplitSeq(output.String(), "\n") {
		if n, ok := strings.CutPrefix(line, metric+"_sum"+suffix); ok {
			seconds, err = strconv.ParseFloat(n, 64)
			cr25Check(t, err)
		}
		if n, ok := strings.CutPrefix(line, metric+"_count"+suffix); ok {
			count, err = strconv.Atoi(n)
			cr25Check(t, err)
		}
	}
	if count != 1 || seconds <= 0 {
		t.Fatalf("expected one positive %s observation for %s, got %d / %f", metric, kind, count, seconds)
	}
	return int64(seconds * 1e9)
}

type cr25Row struct {
	hash  [32]byte
	bytes int
	nova  bool
}

type cr25Rows map[string]map[string]cr25Row

func cr25ReadRows(t testing.TB, path string) cr25Rows {
	t.Helper()
	raw, err := bolt.Open(path, 0600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	cr25Check(t, err)
	defer func() { cr25Check(t, raw.Close()) }()
	out := make(cr25Rows)
	cr25Check(t, raw.View(func(tx *bolt.Tx) error {
		return tx.ForEach(func(name []byte, b *bolt.Bucket) error {
			rows := make(map[string]cr25Row)
			out[string(name)] = rows
			return b.ForEach(func(k, v []byte) error {
				if v == nil {
					return fmt.Errorf("unexpected nested bucket %q/%q", name, k)
				}
				isNovaMail := bytes.Equal(name, db.BucketTelegrams) && bytes.Contains(v, []byte("is no longer undergoing nova."))
				rows[string(k)] = cr25Row{sha256.Sum256(v), len(v), isNovaMail}
				return nil
			})
		})
	}))
	return out
}

// Count the key and serialized value bytes supplied to Put, not disk I/O.
// Compare the unconditional row count against the transaction's Progress
// witness. Effects are append-only. All other logical changes are rejected
// so this bounded fixture cannot silently omit a new mutation category.
func cr25CountPayload(t testing.TB, before, after cr25Rows, putCount uint64, committed bool) cr25Payload {
	t.Helper()
	var payload cr25Payload
	var unconditional uint64
	for bucket, rows := range before {
		for key := range rows {
			if _, ok := after[bucket][key]; !ok {
				t.Fatalf("unexpected deletion from %s", bucket)
			}
		}
	}
	for bucket, rows := range after {
		for key, row := range rows {
			old, exists := before[bucket][key]
			changed := !exists || old != row
			write := false
			switch bucket {
			case string(db.BucketShips), string(db.BucketRaces), string(db.BucketStars), string(db.BucketPlanets),
				string(db.BucketSData), string(db.BucketPower), string(db.BucketBlocks):
				write = committed
			case string(db.BucketMeta):
				write = committed && (key == string(db.KeyCommit) || key == string(db.KeySchedule))
				if !committed && key == string(db.KeySchedule) {
					// Startup creates or refreshes the schedule before the
					// rollback baseline is captured by cr25LiveState.
					continue
				}
			case string(db.BucketNews), string(db.BucketTelegrams):
				if !exists && committed {
					payload.Rows++
					payload.KeyBytes += len(key)
					payload.ValueBytes += row.bytes
					payload.ChangedRows++
					if bucket == string(db.BucketNews) {
						payload.NewNews++
					} else {
						payload.NewMail++
						if row.nova {
							payload.NovaMail++
						}
					}
					continue
				}
			}
			if write {
				unconditional++
				payload.Rows++
				payload.KeyBytes += len(key)
				payload.ValueBytes += row.bytes
				if changed {
					payload.ChangedRows++
				}
			} else if changed {
				t.Fatalf("unaccounted logical write to bucket %s key %x", bucket, key)
			}
		}
	}
	if committed && unconditional != putCount {
		t.Fatalf("readback counted %d unconditional puts, transaction reported %d", unconditional, putCount)
	}
	return payload
}

func cr25JSON(t testing.TB, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	cr25Check(t, err)
	return b
}

func cr25Check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
