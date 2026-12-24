package game

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

// Select east for migration, otherwise the greatest legal integer draw.
type lossMaxRoll struct{}

func (lossMaxRoll) Intn(n int) int {
	if n == 8 {
		return 4
	}
	return n - 1
}
func (lossMaxRoll) Float64() float64 { return 0.75 }

func TestCivilianLossScheduledUpdate(t *testing.T) {
	var fixtures []turnPhaseFixture
	for _, name := range []string{"Peak", "Rising", "Toxic", "Starving", "Garrison", "Empty", "AtThreshold", "Both", "Migration"} {
		fixtures = append(fixtures, newTurnPhaseFixture(name))
	}
	fixtures[0].star.NovaStage = 13
	fixtures[1].star.NovaStage = 1
	fixtures[2].planet.Conditions[model.AtmosToxic] = 71
	fixtures[2].planet.MaxX = 2
	fixtures[2].planet.Sectors = append([]model.Sector{{}}, fixtures[2].planet.Sectors...)
	migration := newTurnPhaseFixture("colony").planet
	migration.MaxX = 2
	migration.Sectors[0].Owner = 2
	migration.Sectors[0].Fert = 20
	migration.Sectors = append(migration.Sectors, model.Sector{Condition: model.SectorLand, Fert: 100})
	poorColony := *migration
	poorColony.Sectors = append([]model.Sector(nil), migration.Sectors...)
	poorColony.Sectors[1].Fert = 0
	fixtures[8].otherPlanets = []*model.Planet{migration, &poorColony}
	fixtures[3].planet.Sectors[0].Fert = 0
	fixtures[4].planet.Sectors[0].Fert = 0
	fixtures[4].planet.Sectors[0].Troops = 1
	fixtures[5].planet.Sectors[0] = model.Sector{Owner: 2}
	fixtures[6].planet.Conditions[model.AtmosToxic] = 70 // damage requires strictly greater
	fixtures[7].planet.Conditions[model.AtmosToxic] = 71
	fixtures[7].planet.Sectors[0].Fert = 0
	fixtures[7].planet.Sectors[0].Troops = 1
	path := seedTurnPhases(t, fixtures, nil, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	var logs bytes.Buffer
	registry := &fakeRegistry{}
	s, err := New(testConfig(t, path), store, Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	defer func() { _ = s.Stop(ctxT(t, 10*time.Second)) }()
	onActor(t, s, func() {
		s.registry = registry
		s.races[1].Adventurism = 0.5
		s.testHooks = &testHooks{midTurn: func(update bool) {
			if !update {
				return
			}
			pending, err := store.GetMeta(db.CivilianLossKey(1))
			if err != nil || pending != nil || len(s.effects.losses.Groups) == 0 || strings.Contains(logs.String(), `"op":"civilian_loss"`) {
				t.Error("losses must be staged privately before commit", err)
			}
		}}
		s.testRandom = lossMaxRoll{}
		s.sched.nextUpdate = mirrorTurnClock // wake the normal scheduler
	})
	deadline := time.Now().Add(10 * time.Second)
	for s.Status().NumUpdates == 0 && s.Mode() != ModeHalted && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	onActor(t, s, func() {}) // wait for report delivery
	if s.Mode() != ModeServing || s.Status().NumUpdates != 1 {
		t.Fatalf("scheduled update: %+v", s.Status())
	}
	raw, err := store.GetMeta(db.CivilianLossKey(1))
	requirePhaseSave(t, err)
	var record db.CivilianLossRecord
	requirePhaseSave(t, json.Unmarshal(raw, &record))
	if record.CommitSeq != commitRecord(t, store).CommitSeq || record.Turn != 1 || record.Segment != 0 || !record.WallTime.Equal(mirrorTurnClock) || record.Omitted.Events != 0 {
		t.Fatalf("metadata %+v", record)
	}
	type expected struct {
		star, planet, player uint8
		x                    int
		cause                string
		before, after        uint16
		control              bool
		value                int
	}
	wants := []expected{
		{0, 0, 1, 0, "nova", 20, 0, true, 14},
		{1, 0, 1, 0, "nova", 20, 10, false, 2},
		{2, 0, 1, 1, "toxicity", 20, 0, true, 71},
		{3, 0, 1, 0, "insufficient_support", 20, 0, true, 0},
		{4, 0, 1, 0, "insufficient_support", 20, 0, false, 0},
		{5, 0, 2, 0, "unknown", 0, 0, true, 0},
		{7, 0, 1, 0, "insufficient_support", 20, 0, false, 0},
		{7, 0, 1, 0, "toxicity", 0, 0, true, 71},
		{8, 2, 2, 1, "insufficient_support", 6, 0, true, 0},
	}
	if len(record.Groups) != len(wants) {
		t.Fatalf("groups %+v", record.Groups)
	}
	for i, w := range wants {
		g := record.Groups[i]
		want := db.SectorLoss{X: w.x, Before: w.before, After: w.after, ControlLost: w.control, RuleValue: w.value}
		var wantControl int64
		if w.control {
			wantControl = 1
		}
		if g.Star != w.star || g.Planet != w.planet || g.Player != w.player || g.Cause != w.cause || g.Events != 1 || g.Civilians != int64(w.before-w.after) || g.Control != wantControl || len(g.Samples) != 1 || g.Samples[0] != want {
			t.Errorf("group %d = %+v, expected %+v", i, g, w)
		}
	}
	if !strings.Contains(logs.String(), `"trigger":"schedule"`) || strings.Count(logs.String(), `"op":"civilian_loss"`) != len(wants) || strings.Contains(registry.all(), "civilian_loss") {
		t.Fatal("unexpected operator or player delivery")
	}
	quiet, err := store.GetPlanet(6, 0)
	requirePhaseSave(t, err)
	if quiet.Sectors[0].Popn != 20 || quiet.Sectors[0].Owner != 1 {
		t.Fatal("threshold fixture changed")
	}
	colony, err := store.GetPlanet(8, 1)
	requirePhaseSave(t, err)
	if colony.Sectors[1].Owner != 2 || colony.Sectors[1].Popn == 0 || colony.Sectors[0].Popn+colony.Sectors[1].Popn != 20 {
		t.Fatalf("migration control failed: %+v", colony.Sectors)
	}
	requirePhaseSave(t, s.TriggerSegment(ctxT(t, 10*time.Second)))
	raw2, err := store.GetMeta(db.CivilianLossKey(1))
	requirePhaseSave(t, err)
	if !bytes.Equal(raw, raw2) {
		t.Fatal("segment changed update history")
	}
}

func TestCivilianLossRecovery(t *testing.T) {
	for _, mode := range []string{"abort", "kill-inside", "kill-after"} {
		t.Run(mode, func(t *testing.T) {
			f := newTurnPhaseFixture("Nova")
			f.star.NovaStage = 13
			path := seedTurnPhases(t, []turnPhaseFixture{f}, nil, 0)
			store := runTurnPhases(t, path, mode, 11) // fresh handle, no shutdown flush
			raw, err := store.GetMeta(db.CivilianLossKey(1))
			requirePhaseSave(t, err)
			p, err := store.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			if mode == "kill-after" {
				var record db.CivilianLossRecord
				requirePhaseSave(t, json.Unmarshal(raw, &record))
				if record.CommitSeq != 2 || record.Turn != 1 || len(record.Groups) != 1 || record.Groups[0].Civilians != 20 || p.Sectors[0].Owner != 0 {
					t.Fatalf("partial committed turn: %+v", record)
				}
			} else if raw != nil || commitRecord(t, store).CommitSeq != 1 || p.Sectors[0].Popn != 20 {
				t.Fatal("aborted turn produced durable effects")
			}
			var logs bytes.Buffer
			s, err := New(testConfig(t, path), store, Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Now: func() time.Time { return mirrorTurnClock }})
			requirePhaseSave(t, err)
			defer func() { _ = s.Stop(ctxT(t, 10*time.Second)) }()
			if s.Mode() != ModeServing {
				t.Fatal("cold restart failed")
			}
			if mode != "kill-after" {
				requirePhaseSave(t, s.TriggerUpdate(ctxT(t, 10*time.Second)))
			}
			requirePhaseSave(t, s.Stop(ctxT(t, 10*time.Second)))
			final, err := store.GetMeta(db.CivilianLossKey(1))
			requirePhaseSave(t, err)
			var record db.CivilianLossRecord
			requirePhaseSave(t, json.Unmarshal(final, &record))
			if record.CommitSeq != 2 || len(record.Groups) != 1 || record.Groups[0].Events != 1 {
				t.Fatalf("duplicate or missing history: %+v", record)
			}
			if mode == "kill-after" && (!bytes.Equal(final, raw) || strings.Contains(logs.String(), `"op":"civilian_loss"`)) {
				t.Fatal("restart replayed committed diagnostic")
			}
		})
	}
}

func TestCivilianLossVolume(t *testing.T) {
	// Stress a fully occupied galaxy; keep exact counts for groups and overflow.
	s := &State{}
	s.effects.active = true
	before := model.Sector{Owner: 1, Popn: 120}
	after := model.Sector{}
	var events int64
	for star := range uint8(100) {
		for planet := range uint8(12) {
			p := model.Planet{StarNum: star, PlanetNum: planet}
			for y := range 10 {
				for x := range 20 {
					s.recordSectorLoss(&p, x, y, before, &after, "nova", 14)
					events++
				}
			}
		}
	}
	j := s.effects.losses
	if len(j.Groups) != maxLossGroups || len(j.index) != maxLossGroups {
		t.Fatal("group cap")
	}
	for _, g := range j.Groups {
		if len(g.Samples) != maxLossSamples || g.Events != 200 || g.Civilians != 24000 || g.Control != 200 {
			t.Fatal("group totals", g)
		}
	}
	omitted := events - int64(len(j.Groups))*200
	if j.Omitted != (db.LossCounts{Events: omitted, Civilians: omitted * 120, Control: omitted}) {
		t.Fatal("dropped uncounted events", j.Omitted)
	}
	raw, err := json.Marshal(j.CivilianLosses)
	requirePhaseSave(t, err)
	if len(raw) > 512*1024 {
		t.Fatalf("diagnostic body %d bytes", len(raw))
	}
	t.Logf("%d sector losses; %d retained groups, %d overflow events, %d JSON bytes", events, len(j.Groups), omitted, len(raw))
}

// No private loss logs should escape even when the new rows were already
// written in the uncommitted transaction or a committed response is lost.
func TestCivilianLossNoUnconfirmedLog(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		name := "abort"
		if uncertain {
			name = "uncertain"
		}
		t.Run(name, func(t *testing.T) {
			f := newTurnPhaseFixture("Unconfirmed")
			f.star.NovaStage = 13
			path := seedTurnPhases(t, []turnPhaseFixture{f}, nil, 0)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			defer func() { _ = store.Close() }()
			var logs bytes.Buffer
			s, err := New(testConfig(t, path), store, Options{Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Now: func() time.Time { return mirrorTurnClock }})
			requirePhaseSave(t, err)
			defer func() { _ = s.Stop(ctxT(t, 10*time.Second)) }()
			if uncertain {
				onActor(t, s, func() { s.testHooks = &testHooks{afterCommit: func(string) { panic("simulated lost acknowledgment") }} })
			} else {
				store.SetCommitFault(func(stage string) error {
					if stage == "after-write" {
						return errors.New("injected rollback")
					}
					return nil
				})
			}
			if err := s.TriggerUpdate(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHalted) {
				t.Fatalf("expected halted actor: %v", err)
			}
			if err := s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
				t.Fatal(err)
			}
			raw, err := store.GetMeta(db.CivilianLossKey(1))
			requirePhaseSave(t, err)
			if (raw != nil) != uncertain || strings.Contains(logs.String(), `"op":"civilian_loss`) {
				t.Fatalf("unexpected outcome: record present=%t logs=%s", raw != nil, logs.String())
			}
		})
	}
}
