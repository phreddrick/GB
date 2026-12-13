package game

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func autoProbe(number uint32, orbit uint8, x float64, speed uint8) *model.Ship {
	return &model.Ship{
		Number: number, Owner: 1, Race: 1, Governor: 1, Type: model.OtypeProbe,
		Alive: true, Active: true, WhatOrbits: orbit, XPos: x, Speed: speed,
		Fuel: 8, MaxFuel: 8, Mass: 2, BaseMass: 1, BuildCost: 14,
	}
}

func seedAutoProbes(t *testing.T, ships ...*model.Ship) string {
	t.Helper()
	fixtures := []turnPhaseFixture{
		newTurnPhaseFixture("Cache"), newTurnPhaseFixture("West"),
		newTurnPhaseFixture("East"), newTurnPhaseFixture("Already"), newTurnPhaseFixture("Near"),
	}
	for i, x := range []float64{0, -4000, 14500, 13000, 5500} {
		fixtures[i].star.XPos = x
		if i != 0 {
			p := fixtures[i].planet
			p.Info = [model.MaxPlayers]model.PlInfo{}
			p.Popn, p.Sectors[0].Owner, p.Sectors[0].Race, p.Sectors[0].Popn = 0, 0, 0, 0
		}
	}
	fixtures[0].star.SetExplored(1)
	fixtures[0].star.AP[0] = 10
	fixtures[0].planet.Info[0].Fuel = 20
	fixtures[2].star.SetExplored(2)
	fixtures[3].star.SetExplored(1)
	// Same visible planet type and distinct underlying compatibility. A
	// closer low-quality planet loses, and equal scores prefer lower orbit.
	fixtures[0].planet.XPos = -850
	for i, x := range []float64{250, 160, 200} {
		p := newTurnPhaseFixture("unused").planet
		p.XPos = x
		p.Info = [model.MaxPlayers]model.PlInfo{}
		p.Popn, p.Sectors[0].Owner, p.Sectors[0].Race, p.Sectors[0].Popn = 0, 0, 0, 0
		switch i {
		case 0:
			p.Conditions[model.AtmosToxic] = 75
		case 1:
			p.Info[1].Explored = true
		}
		fixtures[0].otherPlanets = append(fixtures[0].otherPlanets, p)
		fixtures[0].star.PlanetNames[i+1] = fmt.Sprintf("World%d", i+1)
	}
	var universeHead uint32
	for _, sh := range ships {
		var head *uint32
		switch sh.WhatOrbits {
		case model.LevelUniv:
			head = &universeHead
		case model.LevelStar:
			head = &fixtures[sh.StOrbits].star.Ships
		case model.LevelPlan:
			head = &fixtures[sh.StOrbits].planet.Ships
		}
		if head != nil {
			sh.NextShip, *head = *head, sh.Number
		}
	}
	path := seedTurnPhases(t, fixtures, ships, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	for i := 1; i <= 2; i++ {
		r, err := store.GetRace(i)
		requirePhaseSave(t, err)
		r.Governors = 2
		for n := 0; n <= int(r.Governors); n++ {
			r.Governor[n].Active = true
		}
		requirePhaseSave(t, store.PutRace(r))
	}
	data, err := store.GetStarData()
	requirePhaseSave(t, err)
	data.Ships = universeHead
	requirePhaseSave(t, store.PutStarData(data))
	return path
}

func autoProbeActor(t *testing.T, path string) (*State, *db.Store, func()) {
	t.Helper()
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	state, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	if state.Mode() != ModeServing {
		t.Fatalf("probe fixture not serving: %s", state.Mode())
	}
	return state, store, func() {
		if state.Mode() == ModeServing {
			onActor(t, state, func() { state.halt("fixture closes without a shutdown write", "") })
		}
		if err := state.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
			t.Errorf("probe fixture stop: %v", err)
		}
		requirePhaseSave(t, store.Close())
	}
}

func autoProbeCommand(t *testing.T, state *State, player, governor int, text string) string {
	t.Helper()
	r := &recordingResponder{}
	requirePhaseSave(t, state.HandleCommand(ctxT(t, 10*time.Second), player, governor, text, r))
	return r.text()
}

func savedAutoProbe(t *testing.T, store *db.Store, number uint32) *model.Ship {
	t.Helper()
	sh, err := store.GetShip(number)
	requirePhaseSave(t, err)
	if sh == nil {
		t.Fatalf("missing probe #%d", number)
	}
	return sh
}

func savedProbeStar(t *testing.T, store *db.Store, n uint8) *model.Star {
	t.Helper()
	st, err := store.GetStar(n)
	requirePhaseSave(t, err)
	return st
}

func savedProbePlanet(t *testing.T, store *db.Store, star, orbit uint8) *model.Planet {
	t.Helper()
	p, err := store.GetPlanet(star, orbit)
	requirePhaseSave(t, err)
	return p
}

func TestProbeAutoScout(t *testing.T) {
	t.Parallel()
	path := seedAutoProbes(t, autoProbe(11, model.LevelUniv, 10000, 2), autoProbe(12, model.LevelUniv, 10000, 2))
	state, store, close := autoProbeActor(t, path)
	defer close()
	for _, id := range []uint32{11, 12} {
		prior := savedAutoProbe(t, store, id)
		reply := autoProbeCommand(t, state, 1, 1, fmt.Sprintf("order #%d explore scout", id))
		got := savedAutoProbe(t, store, id)
		want := *prior
		want.Speed = 0
		want.ProbeOrder = model.ProbeOrder{Mode: model.ProbeScout, Owner: 1, Speed: prior.Speed}
		if !strings.Contains(reply, "/explore scout") || !reflect.DeepEqual(*got, want) {
			t.Fatalf("expected a durable order only, with existing positive speed: %q, %+v", reply, got)
		}
	}
	if st := savedProbeStar(t, store, 2); !st.IsExplored(2) || st.IsExplored(1) {
		t.Fatal("orders changed per-race discoveries before a turn")
	}
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	for _, id := range []uint32{11, 12} {
		sh := savedAutoProbe(t, store, id)
		if sh.WhatOrbits != model.LevelUniv || sh.WhatDest != model.LevelStar || sh.DestStar != 2 ||
			sh.XPos <= 10000 || sh.Fuel >= 8 || sh.Docked {
			t.Fatalf("expected actual approach to lower star index of equidistant targets: %+v", sh)
		}
	}
	if savedProbeStar(t, store, 2).IsExplored(1) {
		t.Fatal("planning or partial progress explored the star")
	}
	before := digest(t, store)
	fuel := autoProbeCommand(t, state, 1, 1, "fuel #11 East")
	orders := autoProbeCommand(t, state, 1, 1, "order #11")
	if digest(t, store) != before || !strings.Contains(fuel, "manual destination") ||
		strings.Contains(orders, "East") || !strings.Contains(orders, "/explore scout") {
		t.Fatalf("automatic target was disclosed or changed by a read: %q %q", fuel, orders)
	}
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	a, b := savedAutoProbe(t, store, 11), savedAutoProbe(t, store, 12)
	if a.WhatOrbits != model.LevelStar || a.StOrbits != 2 || a.WhatDest != model.LevelUniv || a.ProbeOrder.Mode != model.ProbeScout ||
		b.WhatOrbits != model.LevelUniv || b.DestStar != 4 || b.XPos >= a.XPos ||
		!savedProbeStar(t, store, 2).IsExplored(1) || savedProbeStar(t, store, 4).IsExplored(1) ||
		savedProbeStar(t, store, 4).IsExplored(2) || savedProbePlanet(t, store, 2, 0).Info[0].Explored {
		t.Fatalf("expected one true arrival, second scout to retarget, no other exploration: first=%+v second=%+v", a, b)
	}
	autoProbeCommand(t, state, 1, 0, "order #12 explore off")
	stopped := savedAutoProbe(t, store, 12)
	requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 10*time.Second)))
	if got := savedAutoProbe(t, store, 11); got.DestStar != 4 || got.XPos >= a.XPos {
		t.Fatalf("first scout did not continue after confirmed arrival: %+v", got)
	}
	if got := savedAutoProbe(t, store, 12); got.ProbeOrder.Mode != model.ProbeOff ||
		got.XPos != stopped.XPos || got.Fuel != stopped.Fuel {
		t.Fatalf("stop affected the wrong probe or still moved: %+v", got)
	}

	before = digest(t, store)
	autoProbeCommand(t, state, 1, 1, "order #11 destination /missing-probe-target")
	if digest(t, store) != before {
		t.Fatal("invalid destination canceled the active order")
	}
	autoProbeCommand(t, state, 1, 1, "order #11 destination /Cache")
	got := savedAutoProbe(t, store, 11)
	if got.ProbeOrder.Mode != model.ProbeOff || got.WhatDest != model.LevelStar || got.DestStar != 0 {
		t.Fatalf("manual destination did not override exploration: %+v", got)
	}
	before = digest(t, store)
	autoProbeCommand(t, state, 1, 1, "order #11 explore off")
	if digest(t, store) != before {
		t.Fatal("off while already off erased a manual destination")
	}
}

func TestProbeAutoSurvey(t *testing.T) {
	t.Parallel()
	path := seedAutoProbes(t, autoProbe(11, model.LevelStar, 0, 0))
	state, store, close := autoProbeActor(t, path)
	defer close()
	race, err := store.GetRace(1)
	requirePhaseSave(t, err)
	w1, w2, w3 := savedProbePlanet(t, store, 0, 1), savedProbePlanet(t, store, 0, 2), savedProbePlanet(t, store, 0, 3)
	if w1.Type != w2.Type || w2.Type != w3.Type || compatibility(w1, race) != 25 ||
		compatibility(w2, race) != 100 || compatibility(w3, race) != 100 || !w2.Info[1].Explored {
		t.Fatal("fixture does not discriminate compatibility or verify race scope")
	}
	if reply := autoProbeCommand(t, state, 1, 1, "order #11 Explore SURVEY"); !strings.Contains(reply, "/explore survey") {
		t.Fatal(reply)
	}
	if sh := savedAutoProbe(t, store, 11); sh.OrderedSpeed() != 1 || sh.Fuel != 8 || sh.WhatDest != model.LevelUniv {
		t.Fatalf("stopped probe did not receive speed 1 without moving: %+v", sh)
	}
	seen := map[uint8]bool{}
	progression := []uint8{}
	for tick := 0; tick < 12; tick++ {
		if tick%3 == 2 {
			requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 10*time.Second)))
		} else {
			requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
		}
		sh := savedAutoProbe(t, store, 11)
		if sh.StOrbits != 0 || sh.WhatOrbits == model.LevelUniv || sh.Docked {
			t.Fatalf("survey left its system or landed: %+v", sh)
		}
		for n := uint8(1); n <= 3; n++ {
			p := savedProbePlanet(t, store, 0, n)
			if p.Info[0].Explored && !seen[n] {
				if sh.WhatOrbits != model.LevelPlan || sh.PNumOrbits != n {
					t.Fatal("planet became explored before arrival", n)
				}
				progression = append(progression, n)
				seen[n] = true
			}
			if p.Info[1].Explored != (n == 2) {
				t.Fatal("survey edited another race's explored flag", n)
			}
		}
		if sh.ProbeOrder.Mode == model.ProbeOff {
			break
		}
	}
	if !reflect.DeepEqual(progression, []uint8{2, 3, 1}) {
		t.Fatalf("descending compatibility and deterministic tie expected, got %v", progression)
	}
	sh := savedAutoProbe(t, store, 11)
	if sh.ProbeOrder.Mode != model.ProbeOff || sh.WhatDest != model.LevelUniv || sh.Fuel >= 8 ||
		savedProbeStar(t, store, 4).IsExplored(1) {
		t.Fatalf("survey should spend fuel and stop at the final unexplored planet: %+v", sh)
	}
	notices, err := store.ReadAndClearTelegrams(1, 1)
	requirePhaseSave(t, err)
	if all := strings.Join(notices, "\n"); strings.Count(all, "stopped automatic exploration: no unexplored targets") != 1 {
		t.Fatalf("missing or duplicate durable final notice: %q", all)
	}
}

func TestProbeAutoAdmissionAndFuel(t *testing.T) {
	t.Parallel()
	docked := autoProbe(13, model.LevelPlan, -850, 1)
	docked.Docked, docked.WhatDest = true, model.LevelPlan
	docked.ProbeOrder = model.ProbeOrder{Mode: model.ProbeScout, Owner: 1}
	empty := autoProbe(14, model.LevelStar, 0, 1)
	empty.Fuel = 0
	drifting := autoProbe(15, model.LevelUniv, 10000, 1)
	drifting.Fuel = 0
	path := seedAutoProbes(t, autoProbe(11, model.LevelUniv, 10000, 0), docked, empty, drifting)
	state, store, close := autoProbeActor(t, path)
	defer close()
	before := digest(t, store)
	for _, tc := range []struct {
		player, gov int
		cmd, want   string
	}{
		{2, 0, "order #11 explore scout", "No authorized Space Probe"},
		{1, 2, "order #11 explore scout", "No authorized Space Probe"},
		{1, 1, "order * explore scout", "Usage:"},
		{1, 1, "order #4294967307 explore scout", "Usage:"},
		{1, 1, "order #11 explore survey", "in star or planet orbit"},
		{1, 1, "order #13 explore scout", "Launch or undock"},
		{1, 1, "order #11 explore", "Usage:"},
	} {
		if reply := autoProbeCommand(t, state, tc.player, tc.gov, tc.cmd); !strings.Contains(reply, tc.want) || digest(t, store) != before {
			t.Errorf("%s should refuse without a write: %q", tc.cmd, reply)
		}
	}
	requirePhaseSave(t, state.Quiesce(ctxT(t, 10*time.Second)))
	expectPausedOrder := digest(t, store)
	r := &recordingResponder{}
	err := state.HandleCommand(ctxT(t, 10*time.Second), 1, 1, "order #11 explore scout", r)
	if err != nil && !errors.Is(err, ErrNotServing) || strings.Contains(r.text(), "/explore scout") ||
		digest(t, store) != expectPausedOrder || state.Mode() != ModeQuiesced {
		t.Fatalf("maintenance accepted an exploration order: %v, %q", err, r.text())
	}
	requirePhaseSave(t, state.Resume(ctxT(t, 10*time.Second)))

	autoProbeCommand(t, state, 1, 1, "order #11 explore scout")
	autoProbeCommand(t, state, 1, 1, "order #11 speed 0")
	autoProbeCommand(t, state, 1, 1, "order #14 explore scout")
	autoProbeCommand(t, state, 1, 1, "order #15 explore scout")
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	if sh := savedAutoProbe(t, store, 11); sh.Speed != 0 || sh.XPos != 10000 || sh.Fuel != 8 || sh.ProbeOrder.Mode != model.ProbeScout {
		t.Fatalf("speed zero should pause without dropping the order: %+v", sh)
	}
	if sh := savedAutoProbe(t, store, 13); !sh.Docked || sh.WhatDest != model.LevelPlan ||
		sh.XPos != -850 || sh.Fuel != 8 || sh.ProbeOrder.Mode != model.ProbeScout {
		t.Fatalf("automatic movement while docked: %+v", sh)
	}
	if sh := savedAutoProbe(t, store, 14); sh.XPos != 0 || sh.Fuel != 0 || sh.ProbeOrder.FuelState != model.ProbeStranded {
		t.Fatalf("dry probe should stop without free movement: %+v", sh)
	}
	if sh := savedAutoProbe(t, store, 15); !sh.Alive || sh.WhatOrbits != model.LevelUniv || sh.ProbeOrder.FuelState != model.ProbeStranded {
		t.Fatalf("dry automatic probe should hold safely in deep space: %+v", sh)
	}
	autoProbeCommand(t, state, 1, 1, "order #13 explore off")
	autoProbeCommand(t, state, 1, 1, "order #11 speed 2")
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	if sh := savedAutoProbe(t, store, 13); !sh.Docked || sh.WhatDest != model.LevelPlan || sh.ProbeOrder.Mode != model.ProbeOff {
		t.Fatalf("off erased docking state: %+v", sh)
	}
	if sh := savedAutoProbe(t, store, 11); sh.OrderedSpeed() != 2 || sh.XPos <= 10000 || sh.Fuel >= 8 {
		t.Fatalf("positive speed did not resume the probe: %+v", sh)
	}
	notices, err := store.ReadAndClearTelegrams(1, 1)
	requirePhaseSave(t, err)
	all := strings.Join(notices, "\n")
	if strings.Count(all, "paused automatic exploration: no reachable explored refueling stop") != 2 || strings.Contains(all, "lost in deep space") {
		t.Fatalf("one safe-hold notice per halted probe expected: %q", all)
	}
}

func TestProbeAutoSwitchAndLegacyOff(t *testing.T) {
	t.Parallel()
	path := seedAutoProbes(t, autoProbe(11, model.LevelStar, 0, 2))
	state, store, close := autoProbeActor(t, path)
	defer close()
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	sh := savedAutoProbe(t, store, 11)
	if sh.ProbeOrder.Mode != model.ProbeOff || sh.XPos != 0 || sh.Fuel != 8 || sh.WhatDest != model.LevelUniv {
		t.Fatalf("legacy omitted mode moved an idle probe: %+v", sh)
	}
	if reply := autoProbeCommand(t, state, 1, 1, "help order"); !strings.Contains(reply, "explore survey") ||
		!strings.Contains(reply, "speed 1") {
		t.Fatal("Help did not provide the control and speed instructions:", reply)
	}
	autoProbeCommand(t, state, 1, 1, "order #11 explore scout")
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	scout := savedAutoProbe(t, store, 11)
	if scout.WhatDest != model.LevelStar || scout.DestStar != 1 || scout.WhatOrbits != model.LevelStar {
		t.Fatal("fixture requires an active Scout leg from star orbit")
	}
	// Legitimate pending counters are unrelated to either the issuing
	// governor's authority or the identity of the system being surveyed.
	onActor(t, state, func() {
		state.stars[0].AP[0]++
		state.races[0].Governor[1].Income++
	})
	autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
	sh = savedAutoProbe(t, store, 11)
	if sh.ProbeOrder != (model.ProbeOrder{Mode: model.ProbeSurvey, Owner: 1, Star: 0, Speed: scout.OrderedSpeed()}) ||
		sh.WhatDest != model.LevelUniv || sh.Fuel != scout.Fuel || sh.OrderedSpeed() != scout.OrderedSpeed() {
		t.Fatalf("switch retained the old leg, consumed fuel or changed speed: %+v", sh)
	}
	autoProbeCommand(t, state, 1, 1, "order #11 navigate 90 1")
	sh = savedAutoProbe(t, store, 11)
	if sh.ProbeOrder.Mode != model.ProbeOff || !sh.Navigate.On || sh.WhatDest != model.LevelUniv {
		t.Fatalf("manual heading failed to cancel automatic exploration: %+v", sh)
	}
}

func TestProbeAutoScheduledAndHeldLaunch(t *testing.T) {
	t.Parallel()
	t.Run("scheduled segment", func(t *testing.T) {
		path := seedAutoProbes(t, autoProbe(11, model.LevelStar, 155, 0))
		state, store, close := autoProbeActor(t, path)
		defer close()
		autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
		onActor(t, state, func() {
			when := state.sched.nextSegment.Add(time.Nanosecond)
			state.now = func() time.Time { return when }
		})
		deadline := time.Now().Add(10 * time.Second)
		for state.Status().NumSegments == 0 {
			if time.Now().After(deadline) {
				t.Fatal("natural segment never ran")
			}
			time.Sleep(time.Millisecond)
		}
		sh := savedAutoProbe(t, store, 11)
		if sh.WhatOrbits != model.LevelPlan || sh.PNumOrbits != 2 || sh.Fuel >= 8 ||
			!savedProbePlanet(t, store, 0, 2).Info[0].Explored || commitRecord(t, store).Segment != 1 {
			t.Fatalf("scheduled movement did not discover the chosen planet with a real fuel debit: %+v", sh)
		}
	})
	t.Run("nearby scout arrival spends fuel", func(t *testing.T) {
		path := seedAutoProbes(t, autoProbe(11, model.LevelUniv, 14500, 1))
		state, store, close := autoProbeActor(t, path)
		defer close()
		autoProbeCommand(t, state, 1, 1, "order #11 explore scout")
		if savedProbeStar(t, store, 2).IsExplored(1) {
			t.Fatal("nearby target was explored before movement")
		}
		requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
		sh := savedAutoProbe(t, store, 11)
		if sh.WhatOrbits != model.LevelStar || sh.StOrbits != 2 || sh.Fuel >= 8 ||
			!savedProbeStar(t, store, 2).IsExplored(1) {
			t.Fatalf("nearby arrival must use a paid movement tick: %+v", sh)
		}
	})
	t.Run("explicit launch from carrier", func(t *testing.T) {
		f := probeLaunchFixture(t, false, true)
		before := digest(t, f.store)
		if reply := f.command(t, "order #78 explore survey"); !strings.Contains(reply, "Launch or undock") || digest(t, f.store) != before {
			t.Fatal("held probe did not refuse without writes:", reply)
		}
		if reply := f.command(t, "launch #78"); !strings.Contains(reply, "launched from") {
			t.Fatal(reply)
		}
		if reply := f.command(t, "order #78 explore survey"); !strings.Contains(reply, "/explore survey") {
			t.Fatal(reply)
		}
		sh := savedAutoProbe(t, f.store, 78)
		if sh.Docked || sh.WhatOrbits != model.LevelPlan || sh.ProbeOrder.Star != f.star || sh.ProbeOrder.Mode != model.ProbeSurvey {
			t.Fatalf("launched probe not admitted in its current system: %+v", sh)
		}
	})
}

func TestProbeAutoOrderCommitFaults(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"write:1", "commit-error", "late-ship", "pending-ship"} {
		t.Run(stage, func(t *testing.T) {
			path := seedAutoProbes(t, autoProbe(11, model.LevelStar, 0, 0))
			state, store, close := autoProbeActor(t, path)
			defer close()
			before := savedAutoProbe(t, store, 11)
			durable := digest(t, store)
			if stage == "pending-ship" {
				onActor(t, state, func() { state.ships[11].Notified = true })
			} else {
				store.SetMetaFault(func(point string) error {
					if stage == "late-ship" && point == "probe-exploration.before" {
						// An independently persisted record wins the compare.
						next := *before
						next.Name = "Late writer"
						return store.PutShip(&next)
					}
					if point == "probe-exploration."+stage {
						return errors.New("injected automatic-order failure")
					}
					return nil
				})
			}
			reply := autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
			var actor model.Ship
			onActor(t, state, func() { actor = *state.ships[11] })
			stored := savedAutoProbe(t, store, 11)
			if strings.Contains(reply, "/explore survey") || actor.ProbeOrder.Mode != model.ProbeOff || actor.Speed != 0 {
				t.Fatalf("unproven order installed or reported success: %q, %+v", reply, actor)
			}
			switch stage {
			case "pending-ship":
				if state.Mode() != ModeServing || !strings.Contains(reply, "deferred") || digest(t, store) != durable {
					t.Fatalf("pending actor change did not defer without a write: %s %q", state.Mode(), reply)
				}
			case "late-ship":
				if state.Mode() != ModeHalted || stored.Name != "Late writer" || stored.ProbeOrder.Mode != model.ProbeOff {
					t.Fatalf("late writer overwritten or engine continued: %s %+v", state.Mode(), stored)
				}
			case "commit-error":
				if state.Mode() != ModeHalted || stored.ProbeOrder.Mode != model.ProbeSurvey ||
					stored.OrderedSpeed() != 1 || !store.CommandWriteUncertain() {
					t.Fatalf("ambiguous commit was adopted or retryable: %s %+v", state.Mode(), stored)
				}
			case "write:1":
				if state.Mode() != ModeHalted || digest(t, store) != durable {
					t.Fatalf("aborted order changed durable state: %s %+v", state.Mode(), stored)
				}
			}
		})
	}
}

func copyProbeWorld(t *testing.T, original string) string {
	t.Helper()
	src, err := os.OpenRoot(filepath.Dir(original))
	requirePhaseSave(t, err)
	defer func() { _ = src.Close() }()
	data, err := src.ReadFile(filepath.Base(original))
	requirePhaseSave(t, err)
	target := t.TempDir()
	dst, err := os.OpenRoot(target)
	requirePhaseSave(t, err)
	defer func() { _ = dst.Close() }()
	requirePhaseSave(t, dst.WriteFile("probe-world.db", data, 0600))
	return filepath.Join(target, "probe-world.db")
}

func probeWorldDigest(t *testing.T, path string) string {
	t.Helper()
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	return digest(t, store)
}

func TestProbeAutoAtomicAndRestart(t *testing.T) {
	t.Parallel()
	path := seedAutoProbes(t, autoProbe(11, model.LevelStar, 155, 0))
	state, store, close := autoProbeActor(t, path)
	legacy, err := json.Marshal(savedAutoProbe(t, store, 11))
	requirePhaseSave(t, err)
	if bytes.Contains(legacy, []byte("probe_order")) {
		t.Fatal("off changed the serialized legacy record")
	}
	point := commitRecord(t, store)
	autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
	if sh := savedAutoProbe(t, store, 11); sh.ProbeOrder.Mode != model.ProbeSurvey || sh.OrderedSpeed() != 1 ||
		sh.XPos != 155 || sh.Fuel != 8 || !reflect.DeepEqual(point, commitRecord(t, store)) {
		t.Fatalf("order was not durable or moved before the turn: %+v", sh)
	}
	before := digest(t, store)
	close()

	for _, mode := range []string{"abort", "kill-before", "kill-inside"} {
		t.Run(mode, func(t *testing.T) {
			copy := copyProbeWorld(t, path)
			runCR15(t, copy, mode, false)
			if cold := probeWorldDigest(t, copy); cold != before {
				t.Fatalf("cold reopen had partial probe movement/discovery/notice/commit/RNG: %s != %s", cold, before)
			}
		})
	}
	cold, normal, uninterrupted := copyProbeWorld(t, path), copyProbeWorld(t, path), copyProbeWorld(t, path)
	runCR15(t, cold, "kill-after", false)
	runCR15(t, normal, "update", false)
	if got, want := probeWorldDigest(t, cold), probeWorldDigest(t, normal); got != want || got == before {
		t.Fatal("postcommit death should have exactly the completed turn", got, want, before)
	}
	post, err := db.Open(cold)
	requirePhaseSave(t, err)
	sh, p := savedAutoProbe(t, post, 11), savedProbePlanet(t, post, 0, 2)
	if sh.WhatOrbits != model.LevelPlan || sh.PNumOrbits != 2 || sh.Docked || sh.Fuel >= 8 ||
		math.Hypot(sh.XPos-p.XPos, sh.YPos-p.YPos) > 50 || !p.Info[0].Explored ||
		commitRecord(t, post).CommitSeq != point.CommitSeq+1 {
		t.Fatalf("cold reopen does not contain the expected close-range arrival and fuel debit: %+v", sh)
	}
	has, err := post.HasTelegrams(1, 1)
	requirePhaseSave(t, err)
	if !has {
		t.Fatal("cold reopen lost exploration arrival telegram")
	}
	requirePhaseSave(t, post.Close())
	runCR15(t, cold, "segment", false)
	runCR15(t, cold, "update", false)
	runCR15(t, uninterrupted, "sequence", false)
	if got, want := probeWorldDigest(t, cold), probeWorldDigest(t, uninterrupted); got != want {
		t.Fatalf("restart changed probe movements, discoveries, schedule or RNG: %s != %s", got, want)
	}
}

// A durable automatic order may predate capture or a carrier moving systems.
// The next real movement segment must discard that order before acting on it.
func TestProbeAutoClearsInheritedOrders(t *testing.T) {
	t.Parallel()
	t.Run("captured scout", func(t *testing.T) {
		probe := autoProbe(11, model.LevelUniv, -4000, 2)
		probe.Owner = 2
		probe.ProbeOrder = model.ProbeOrder{Owner: 1, Mode: model.ProbeScout}
		probe.WhatDest, probe.DestStar = model.LevelStar, 1
		state, store, close := autoProbeActor(t, seedAutoProbes(t, probe))
		defer close()
		if savedProbeStar(t, store, 1).IsExplored(2) {
			t.Fatal("new owner already knows nearby target")
		}
		requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
		got := savedAutoProbe(t, store, 11)
		if got.ProbeOrder != (model.ProbeOrder{}) || got.Owner != 2 || got.WhatOrbits != model.LevelUniv || got.WhatDest != model.LevelUniv ||
			got.XPos != probe.XPos || got.YPos != probe.YPos || got.Fuel != probe.Fuel || savedProbeStar(t, store, 1).IsExplored(2) {
			t.Fatalf("captured scout acted for new owner: %+v", got)
		}
	})
	t.Run("survey resumed in different system", func(t *testing.T) {
		// First flying tick after transport: a valid star orbit, with a
		// still-unexplored planet in the original survey system.
		probe := autoProbe(11, model.LevelStar, -4000, 2)
		probe.StOrbits = 1
		probe.ProbeOrder = model.ProbeOrder{Owner: 1, Mode: model.ProbeSurvey, Star: 0}
		probe.WhatDest, probe.DestStar, probe.DestPNum = model.LevelPlan, 0, 2
		state, store, close := autoProbeActor(t, seedAutoProbes(t, probe))
		defer close()
		requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
		got := savedAutoProbe(t, store, 11)
		if got.ProbeOrder != (model.ProbeOrder{}) || got.WhatDest != model.LevelUniv || got.WhatOrbits != model.LevelStar || got.StOrbits != 1 ||
			got.XPos != probe.XPos || got.YPos != probe.YPos || got.Fuel != probe.Fuel || savedProbePlanet(t, store, 0, 2).Info[0].Explored || savedProbePlanet(t, store, 1, 0).Info[0].Explored {
			t.Fatalf("continued survey outside its system: %+v", got)
		}
	})
}
