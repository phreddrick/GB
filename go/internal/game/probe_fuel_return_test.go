package game

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
)

func TestProbeFuelReturnDryScoutSurvives(t *testing.T) {
	probe := autoProbe(11, model.LevelUniv, 10000, 1)
	probe.Fuel = 0
	state, store, close := autoProbeActor(t, seedAutoProbes(t, probe))
	defer close()

	autoProbeCommand(t, state, 1, 1, "order #11 explore scout")
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	got, err := store.GetShip(11)
	requirePhaseSave(t, err)
	if got == nil || !got.Alive || got.XPos != probe.XPos || got.Fuel != 0 {
		t.Fatalf("automatic scout must hold safely in deep space without fuel: %+v", got)
	}
}

func fuelSurveyWorld(t *testing.T, fuel float64) string {
	t.Helper()
	sh := autoProbe(11, model.LevelStar, 80, 1)
	sh.Fuel = fuel
	path := seedAutoProbes(t, sh)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { requirePhaseSave(t, store.Close()) }()
	for orbit, position := range []float64{-300, 100, 1500, 230} {
		p := savedProbePlanet(t, store, 0, uint8(orbit))
		p.XPos = position
		if orbit == 3 {
			p.Info[0].Explored = true
		}
		requirePhaseSave(t, store.PutPlanet(p))
	}
	return path
}

func nextProbeFuelTurn(t *testing.T, state *State) {
	t.Helper()
	if state.Status().NumSegments == state.cfg.MovesPerUpdate-1 {
		requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 10*time.Second)))
	} else {
		requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	}
}

func TestProbeFuelReturnSurveyAndManualRefuel(t *testing.T) {
	t.Parallel()
	state, store, close := autoProbeActor(t, fuelSurveyWorld(t, 0.04))
	defer close()
	if r := autoProbeCommand(t, state, 1, 1, "order #11 explore survey"); !strings.Contains(r, "/explore survey") {
		t.Fatal(r)
	}

	onActor(t, state, func() {
		// The leading compatibility target is reachable one way, while the
		// nearer, worse target would fit. Survey must return instead of
		// silently changing its target ranking.
		initial := *state.ships[11]
		initial.Mass = state.getMass(&initial) + initial.Fuel*state.cfg.MassFuel
		race := state.raceByNum(1)
		start := probeFlight{ship: initial}
		state.sched.numSegments++
		defer func() { state.sched.numSegments-- }()
		high, highOK := state.forecastProbeLeg(start, model.Place{Level: model.LevelPlan, PlanetNum: 2}, false)
		low, lowOK := state.forecastProbeLeg(start, model.Place{Level: model.LevelPlan, PlanetNum: 1}, false)
		_, canReturnHigh := state.findProbeRefuelStop(high, race)
		_, canReturnLow := state.findProbeRefuelStop(low, race)
		if !highOK || !lowOK || canReturnHigh || !canReturnLow ||
			compatibility(state.planets[0][2], race) <= compatibility(state.planets[0][1], race) {
			t.Errorf("not a valid one-way-only high-compatibility witness: outward %t/%t round trip %t/%t", highOK, lowOK, canReturnHigh, canReturnLow)
		}
	})

	// The decisive first movement is scheduled by the real actor.
	onActor(t, state, func() {
		when := state.sched.nextSegment.Add(time.Nanosecond)
		state.now = func() time.Time { return when }
	})
	deadline := time.Now().Add(10 * time.Second)
	for state.Status().NumSegments == 0 {
		if time.Now().After(deadline) {
			t.Fatal("scheduled movement did not run")
		}
		time.Sleep(time.Millisecond)
	}
	first := savedAutoProbe(t, store, 11)
	if first.ProbeOrder.FuelState != model.ProbeReturning || first.DestPNum != 0 ||
		first.XPos >= 80 || first.Fuel >= .04 || !first.Alive || first.Docked ||
		savedProbePlanet(t, store, 0, 2).Info[0].Explored {
		t.Fatalf("unsafe high-compatibility Survey should start a real return instead: %+v", first)
	}
	if r := autoProbeCommand(t, state, 1, 1, "order #11"); !strings.Contains(r, "returning for fuel /Cache/Target") {
		t.Fatal(r)
	}
	for range 10 {
		nextProbeFuelTurn(t, state)
		if savedAutoProbe(t, store, 11).ProbeOrder.FuelState != model.ProbeReturning {
			break
		}
	}
	waiting := savedAutoProbe(t, store, 11)
	if waiting.ProbeOrder.FuelState != model.ProbeRefueling || waiting.WhatDest != model.LevelUniv ||
		waiting.WhatOrbits != model.LevelPlan || waiting.PNumOrbits != 0 || waiting.Docked ||
		waiting.Fuel <= 0 || waiting.Fuel >= first.Fuel || savedProbePlanet(t, store, 0, 0).Info[0].Fuel < 20 {
		t.Fatalf("expected paid arrival and landing reserve with no transfer or landing: %+v", waiting)
	}
	checkFuelMap(t, state, store)

	nextProbeFuelTurn(t, state)
	if after := savedAutoProbe(t, store, 11); after.Fuel != waiting.Fuel || after.ProbeOrder.FuelState != model.ProbeRefueling {
		t.Fatalf("waiting probe spent fuel or resumed automatically: %+v", after)
	}
	notices, err := store.ReadAndClearTelegrams(1, 1)
	requirePhaseSave(t, err)
	all := strings.Join(notices, "\n")
	if strings.Count(all, "returning to /Cache/Target for manual refueling") != 1 ||
		strings.Count(all, "waiting at /Cache/Target") != 1 {
		t.Fatalf("missing or duplicate diversion notices: %q", all)
	}

	autoProbeCommand(t, state, 1, 1, "cs /Cache/Target")
	autoProbeCommand(t, state, 1, 1, "land #11 0,0")
	if sh := savedAutoProbe(t, store, 11); !sh.Alive || !sh.Docked || sh.Fuel >= waiting.Fuel {
		t.Fatalf("reserved fuel did not permit normal manual landing: %+v", sh)
	}
	before := digest(t, store)
	var actorAP uint8
	onActor(t, state, func() { actorAP = state.stars[0].AP[0] })
	if reply := autoProbeCommand(t, state, 1, 1, "load #11 f 5"); !strings.Contains(reply, "Fuel transfer deferred") {
		t.Fatalf("landing must cause the #151 transient fuel deferral: %s", reply)
	}
	if got := digest(t, store); got != before {
		t.Fatal("the refused fuel transfer changed the durable world")
	}
	onActor(t, state, func() {
		if state.stars[0].AP[0] != actorAP {
			t.Error("the refused transfer charged actor AP")
		}
	})
	nextProbeFuelTurn(t, state)
	// Set a two-AP balance after the persist barrier, so load and launch
	// each take one and the explicit restart runs with zero remaining.
	onActor(t, state, func() {
		st := state.stars[0]
		st.AP[0] = 2
		if err := store.PutStar(st); err != nil {
			t.Error(err)
		}
	})
	landed := savedAutoProbe(t, store, 11)
	stock := savedProbePlanet(t, store, 0, 0).Info[0].Fuel
	if reply := autoProbeCommand(t, state, 1, 1, "load #11 f 5"); strings.Contains(reply, "deferred") {
		t.Fatalf("a persisted landing should allow loading: %s", reply)
	}
	if sh := savedAutoProbe(t, store, 11); sh.Fuel != landed.Fuel+5 ||
		math.Abs(sh.Mass-(landed.Mass+5*state.cfg.MassFuel)) > 1e-10 ||
		savedProbePlanet(t, store, 0, 0).Info[0].Fuel != stock-5 || savedProbeStar(t, store, 0).AP[0] != 1 {
		t.Fatalf("loading did not atomically transfer five fuel and charge one stellar AP: %+v", sh)
	}
	autoProbeCommand(t, state, 1, 1, "launch #11")
	if sh := savedAutoProbe(t, store, 11); sh.Docked {
		t.Fatalf("failed manual launch: %+v", sh)
	}
	onActor(t, state, func() {
		if state.stars[0].AP[0] != 0 {
			t.Error("restart witness must have exhausted stellar AP")
		}
	})
	autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
	nextProbeFuelTurn(t, state)
	if sh := savedAutoProbe(t, store, 11); sh.ProbeOrder.FuelState != "" || sh.DestPNum != 2 || sh.Docked {
		t.Fatalf("explicit restart did not resume highest-compatibility exploration: %+v", sh)
	}
}

func checkFuelMap(t *testing.T, state *State, store *db.Store) {
	t.Helper()
	ctx := ctxT(t, 10*time.Second)
	viewProbe := func(governor int, fuel bool) *engine.MapProbeNavigation {
		view, err := state.SystemMap(ctx, probeMapIdentity(t, store, 1, governor), 0,
			engine.MapOptions{Ships: true, Orders: true, ProbeOrders: true, ProbeFuel: fuel})
		requirePhaseSave(t, err)
		for _, p := range view.Planets {
			if p.Known != nil {
				for _, sh := range p.Known.Orbiting {
					if sh.Number == 11 && sh.Navigation != nil {
						return sh.Navigation.Probe
					}
				}
			}
		}
		return nil
	}
	if p := viewProbe(1, true); p == nil || p.Mode != "survey" || p.FuelState != "waiting" || p.RefuelAt != "/Cache/Target" {
		t.Fatalf("waiting projection missing or inaccurate: %+v", p)
	}
	if p := viewProbe(1, false); p == nil || p.FuelState != "" || p.RefuelAt != "" {
		t.Fatalf("older probe projection changed: %+v", p)
	}
	if p := viewProbe(2, true); p != nil {
		t.Fatalf("another governor received the probe's fuel plan: %+v", p)
	}
}

func TestProbeFuelReturnForecastMatchesPaidMotion(t *testing.T) {
	t.Parallel()
	state, store, close := autoProbeActor(t, fuelSurveyWorld(t, 8))
	defer close()
	autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
	var expected probeFlight
	onActor(t, state, func() {
		initial := *state.ships[11]
		initial.Mass = state.getMass(&initial) + initial.Fuel*state.cfg.MassFuel
		state.sched.numSegments++
		var ok bool
		expected, ok = state.forecastProbeLeg(probeFlight{ship: initial},
			model.Place{Level: model.LevelPlan, StarNum: 0, PlanetNum: 2}, false)
		state.sched.numSegments--
		if !ok {
			t.Error("forecast refused a fully fueled Survey")
		}
	})
	if expected.next <= state.cfg.MovesPerUpdate {
		t.Fatal("the witness must include a full orbital update")
	}
	for range expected.next {
		nextProbeFuelTurn(t, state)
	}
	got := savedAutoProbe(t, store, 11)
	if got.WhatOrbits != model.LevelPlan || got.PNumOrbits != 2 || got.Docked ||
		!savedProbePlanet(t, store, 0, 2).Info[0].Explored ||
		math.Abs(got.Fuel-expected.ship.Fuel) > 1e-9 ||
		math.Hypot(got.XPos-expected.ship.XPos, got.YPos-expected.ship.YPos) > 1e-8 {
		t.Fatalf("forecast and real actor movement differ: planned %+v, got %+v", expected.ship, got)
	}
}

func TestProbeFuelReturnCrossSystem(t *testing.T) {
	t.Parallel()
	sh := autoProbe(11, model.LevelStar, -4000, 9)
	sh.StOrbits, sh.Fuel = 1, .25
	path := seedAutoProbes(t, sh)
	seed, err := db.Open(path)
	requirePhaseSave(t, err)
	st := savedProbeStar(t, seed, 1)
	st.SetExplored(1)
	requirePhaseSave(t, seed.PutStar(st))
	pl := savedProbePlanet(t, seed, 1, 0)
	pl.XPos = -1800
	requirePhaseSave(t, seed.PutPlanet(pl))
	requirePhaseSave(t, seed.Close())

	state, store, close := autoProbeActor(t, path)
	defer close()
	autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
	nextProbeFuelTurn(t, state)
	first := savedAutoProbe(t, store, 11)
	if first.ProbeOrder.FuelState != model.ProbeReturning || first.ProbeOrder.Star != 1 ||
		first.XPos <= -4000 || first.DestStar != 0 {
		t.Fatalf("expected a paid cross-system return without changing Survey system: %+v", first)
	}
	for range 12 {
		nextProbeFuelTurn(t, state)
		if savedAutoProbe(t, store, 11).ProbeOrder.FuelState != model.ProbeReturning {
			break
		}
	}
	after := savedAutoProbe(t, store, 11)
	if after.ProbeOrder.FuelState != model.ProbeRefueling || after.StOrbits != 0 ||
		after.PNumOrbits != 0 || after.WhatOrbits != model.LevelPlan || after.Docked ||
		savedProbePlanet(t, store, 1, 0).Info[0].Explored {
		t.Fatalf("Survey must return across systems without making a discovery: %+v", after)
	}
}

func TestProbeFuelReturnSourceLostAndManualLoss(t *testing.T) {
	t.Parallel()
	manual := autoProbe(12, model.LevelUniv, 10000, 1)
	manual.Fuel, manual.WhatDest, manual.DestStar = 0, model.LevelStar, 0
	returning := autoProbe(11, model.LevelUniv, 3500, 2)
	returning.ProbeOrder = model.ProbeOrder{Mode: model.ProbeScout, Owner: 1, FuelState: model.ProbeReturning}
	returning.WhatDest = model.LevelPlan
	path := seedAutoProbes(t, returning, manual)
	state, store, close := autoProbeActor(t, path)
	defer close()
	onActor(t, state, func() { state.planets[0][0].Sectors[0].Owner = 0 })
	for range 2 {
		nextProbeFuelTurn(t, state)
	}
	got := savedAutoProbe(t, store, 11)
	dead, err := store.GetShip(12)
	requirePhaseSave(t, err)
	if got.ProbeOrder.FuelState != model.ProbeStranded || !got.Alive || got.XPos != returning.XPos ||
		got.Fuel != returning.Fuel || got.WhatDest != model.LevelUniv || dead != nil {
		t.Fatalf("source loss should hold only the automatic probe: %+v, %+v", got, dead)
	}
	notices, err := store.ReadAndClearTelegrams(1, 1)
	requirePhaseSave(t, err)
	if all := strings.Join(notices, "\n"); strings.Count(all, "no reachable explored refueling stop") != 1 ||
		strings.Count(all, "lost in deep space") != 1 {
		t.Fatalf("unexpected notices: %q", all)
	}
}

func TestProbeFuelReturnAtomicColdOpen(t *testing.T) {
	t.Parallel()
	path := fuelSurveyWorld(t, .04)
	state, store, close := autoProbeActor(t, path)
	autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
	before := digest(t, store)
	close()
	for _, outcome := range []string{"abort", "kill-inside"} {
		copy := copyProbeWorld(t, path)
		runCR15(t, copy, outcome, false)
		if got := probeWorldDigest(t, copy); got != before {
			t.Fatalf("%s changed the cold-open world, notice, schedule or RNG: %s", outcome, got)
		}
	}
	cold, normal := copyProbeWorld(t, path), copyProbeWorld(t, path)
	runCR15(t, cold, "kill-after", false)
	runCR15(t, normal, "update", false)
	if got, want := probeWorldDigest(t, cold), probeWorldDigest(t, normal); got != want || got == before {
		t.Fatalf("postcommit death and normal full update differ: %s vs %s (before %s)", got, want, before)
	}
	post, err := db.Open(cold)
	requirePhaseSave(t, err)
	if sh := savedAutoProbe(t, post, 11); sh.ProbeOrder.FuelState != model.ProbeReturning || sh.Fuel >= .04 || sh.Docked {
		t.Fatalf("cold reopen lost committed fuel diversion: %+v", sh)
	}
	requirePhaseSave(t, post.Close())
	runCR15(t, cold, "segment", false)
	runCR15(t, normal, "segment", false)
	if probeWorldDigest(t, cold) != probeWorldDigest(t, normal) {
		t.Fatal("restart changed the returning probe, notices, or turn checkpoint")
	}
}

func TestProbeFuelReturnTemporaryShortage(t *testing.T) {
	for _, mode := range []string{"scout", "survey"} {
		for _, shortage := range []string{"stellar AP", "owned fuel stock"} {
			t.Run(mode+"/"+shortage, func(t *testing.T) {
				sh := autoProbe(11, model.LevelPlan, -850, 1)
				sh.Fuel = .04
				path := seedAutoProbes(t, sh)
				seed, err := db.Open(path)
				requirePhaseSave(t, err)
				st, pl := savedProbeStar(t, seed, 0), savedProbePlanet(t, seed, 0, 0)
				if shortage == "stellar AP" {
					st.AP[0] = 0
				} else {
					pl.Info[0].Fuel = 0
				}
				if mode == "scout" {
					for i := uint8(1); i < 5; i++ {
						far := savedProbeStar(t, seed, i)
						far.XPos = 20000 * float64(i)
						requirePhaseSave(t, seed.PutStar(far))
					}
				}
				requirePhaseSave(t, seed.PutStar(st))
				requirePhaseSave(t, seed.PutPlanet(pl))
				requirePhaseSave(t, seed.Close())

				state, store, close := autoProbeActor(t, path)
				ordered := autoProbeCommand(t, state, 1, 1, "order #11 explore "+mode)
				if !strings.Contains(ordered, "/explore "+mode) {
					t.Fatal(ordered)
				}
				onActor(t, state, func() {
					when := state.sched.nextSegment.Add(time.Nanosecond)
					state.now = func() time.Time { return when }
				})
				deadline := time.Now().Add(10 * time.Second)
				for state.Status().NumSegments == 0 {
					if time.Now().After(deadline) {
						t.Fatal("scheduled movement did not run")
					}
					time.Sleep(time.Millisecond)
				}
				waiting := savedAutoProbe(t, store, 11)
				reply := autoProbeCommand(t, state, 1, 1, "order #11")
				if waiting.ProbeOrder.FuelState != model.ProbeRefueling || waiting.Docked || waiting.Fuel != sh.Fuel ||
					waiting.XPos != sh.XPos || !strings.Contains(reply, "waiting for "+shortage) {
					t.Fatalf("a temporary shortage must leave the probe waiting at its valid stop: %q, %+v", reply, waiting)
				}
				close()

				state, store, close = autoProbeActor(t, path)
				defer close()
				onActor(t, state, func() {
					state.stars[0].AP[0] = 5
					state.planets[0][0].Info[0].Fuel = 20
				})
				nextProbeFuelTurn(t, state)
				after := savedAutoProbe(t, store, 11)
				if after.ProbeOrder.FuelState != model.ProbeRefueling || after.WhatDest != model.LevelUniv ||
					after.Fuel != waiting.Fuel || after.Docked || savedProbePlanet(t, store, 0, 0).Info[0].Fuel != 20 {
					t.Fatalf("a recovered supply must not cause automatic transfer or restart: %+v", after)
				}
				notice, err := store.ReadAndClearTelegrams(1, 1)
				requirePhaseSave(t, err)
				if got := strings.Join(notice, "\n"); strings.Count(got, "waiting at /Cache/Target") != 1 ||
					strings.Contains(got, "no reachable explored") {
					t.Fatalf("wait transition was lost or repeated after cold reopen: %s", got)
				}
			})
		}
	}
}

func TestProbeFuelReturnRestartAtZeroAP(t *testing.T) {
	for _, mode := range []model.ProbeMode{model.ProbeScout, model.ProbeSurvey} {
		t.Run(string(mode), func(t *testing.T) {
			sh := autoProbe(11, model.LevelPlan, -850, 2)
			sh.Fuel = 7.995
			sh.ProbeOrder = model.ProbeOrder{Mode: mode, Owner: 1, FuelState: model.ProbeRefueling, Speed: 2}
			sh.Speed = 0
			path := seedAutoProbes(t, sh)
			seed, err := db.Open(path)
			requirePhaseSave(t, err)
			st := savedProbeStar(t, seed, 0)
			st.AP[0] = 0
			requirePhaseSave(t, seed.PutStar(st))
			requirePhaseSave(t, seed.Close())

			state, _, close := autoProbeActor(t, path)
			if reply := autoProbeCommand(t, state, 1, 1, "order #11 explore "+string(mode)); !strings.Contains(reply, "/explore "+string(mode)) {
				t.Fatal(reply)
			}
			close()
			state, store, close := autoProbeActor(t, path)
			defer close()
			nextProbeFuelTurn(t, state)
			got := savedAutoProbe(t, store, 11)
			if got.ProbeOrder.FuelState != "" || got.Fuel >= sh.Fuel || got.WhatDest == model.LevelUniv ||
				got.Docked || savedProbeStar(t, store, 0).AP[0] != 0 {
				t.Fatalf("zero current AP should not invalidate the flight budget after explicit restart: %+v", got)
			}
		})
	}
}

func TestProbeFuelReturnIgnoresHiddenBatteries(t *testing.T) {
	path := fuelSurveyWorld(t, .04)
	other := copyProbeWorld(t, path)
	seed, err := db.Open(other)
	requirePhaseSave(t, err)
	p := savedProbePlanet(t, seed, 0, 0)
	p.Info[1].Popn, p.Info[1].Guns, p.Info[1].Destruct = 20, 20, 20
	requirePhaseSave(t, seed.PutPlanet(p))
	enemy, err := seed.GetRace(2)
	requirePhaseSave(t, err)
	enemy.AtWar = 1
	requirePhaseSave(t, seed.PutRace(enemy))
	requirePhaseSave(t, seed.Close())

	type observed struct {
		ship    model.Ship
		display string
		notices []string
		plan    engine.MapProbeNavigation
	}
	run := func(path string) observed {
		state, store, close := autoProbeActor(t, path)
		defer close()
		onActor(t, state, func() { state.cfg.Defense = true })
		autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
		nextProbeFuelTurn(t, state)
		ship := savedAutoProbe(t, store, 11)
		display := autoProbeCommand(t, state, 1, 1, "order #11")
		var plan *engine.MapProbeNavigation
		onActor(t, state, func() {
			chart := state.chartShip(state.ships[11], engine.MapOptions{Orders: true, ProbeOrders: true, ProbeFuel: true})
			plan = chart.Navigation.Probe
		})
		n, err := store.ReadAndClearTelegrams(1, 1)
		requirePhaseSave(t, err)
		if ship.ProbeOrder.FuelState != model.ProbeReturning || plan.RefuelAt != "/Cache/Target" ||
			!strings.Contains(strings.Join(n, "\n"), "returning to /Cache/Target") {
			t.Fatalf("expected an actual return and visible notice in both worlds: %+v, %v", plan, n)
		}
		return observed{ship: *ship, display: display, notices: n, plan: *plan}
	}
	if plain, defended := run(path), run(other); !reflect.DeepEqual(plain, defended) {
		t.Fatalf("hidden battery strength or war state changed the probe's observable route: %v, %v", plain.plan, defended.plan)
	}
}

func TestProbeFuelReturnRevokedGovernorAfterColdOpen(t *testing.T) {
	path := fuelSurveyWorld(t, .04)
	state, store, close := autoProbeActor(t, path)
	autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
	nextProbeFuelTurn(t, state)
	before := savedAutoProbe(t, store, 11)
	if before.ProbeOrder.FuelState != model.ProbeReturning {
		t.Fatal("revocation witness must be in flight returning")
	}
	close()

	seed, err := db.Open(path)
	requirePhaseSave(t, err)
	race, err := seed.GetRace(1)
	requirePhaseSave(t, err)
	race.Governor[1].Active = false
	requirePhaseSave(t, seed.PutRace(race))
	requirePhaseSave(t, seed.Close())

	state, store, close = autoProbeActor(t, path)
	nextProbeFuelTurn(t, state)
	stopped := savedAutoProbe(t, store, 11)
	if stopped.ProbeOrder.Mode != model.ProbeOff || stopped.WhatDest != model.LevelUniv || stopped.Owner != 1 ||
		stopped.Governor != 1 || stopped.XPos != before.XPos || stopped.YPos != before.YPos || stopped.Fuel != before.Fuel {
		t.Fatalf("revoked automation did not stop without movement or authority transfer: %+v", stopped)
	}
	close()

	state, store, close = autoProbeActor(t, path)
	defer close()
	nextProbeFuelTurn(t, state)
	beforeRetry := digest(t, store)
	if reply := autoProbeCommand(t, state, 1, 0, "order #11 explore survey"); !strings.Contains(reply, "assigned governor") ||
		digest(t, store) != beforeRetry {
		t.Fatalf("the stopped order was reauthorized without an active assigned governor: %q", reply)
	}
	leader, err := store.ReadAndClearTelegrams(1, 0)
	requirePhaseSave(t, err)
	var stopping []string
	for _, entry := range leader {
		if strings.Contains(entry, "governor is no longer authorized") {
			stopping = append(stopping, entry)
		}
	}
	if len(stopping) != 1 || strings.Contains(stopping[0], "/Cache/Target") {
		t.Fatalf("race leader did not receive one durable, route-free notice: %q", stopping)
	}
	for _, recipient := range [][2]int{{1, 1}, {1, 2}, {2, 0}} {
		inbox, err := store.ReadAndClearTelegrams(recipient[0], recipient[1])
		requirePhaseSave(t, err)
		if strings.Contains(strings.Join(inbox, "\n"), "governor is no longer authorized") {
			t.Fatalf("authorization notice leaked to %v", recipient)
		}
	}
}

// An earlier decoder knows the original three ProbeOrder fields. Its rewrite
// drops the extra speed and phase but still stores the inherited speed zero.
func TestProbeFuelReturnLegacyRoundTrip(t *testing.T) {
	type legacyOrder struct {
		Mode  model.ProbeMode `json:"mode"`
		Owner uint8           `json:"owner"`
		Star  uint8           `json:"star,omitempty"`
	}
	type legacyShip struct {
		model.Ship
		ProbeOrder legacyOrder `json:"probe_order"`
	}
	path := fuelSurveyWorld(t, .04)
	state, store, close := autoProbeActor(t, path)
	autoProbeCommand(t, state, 1, 1, "order #11 explore survey")
	nextProbeFuelTurn(t, state)
	returning := savedAutoProbe(t, store, 11)
	if returning.ProbeOrder.FuelState != model.ProbeReturning || returning.WhatDest != model.LevelPlan ||
		returning.Speed != 0 || returning.OrderedSpeed() != 1 {
		t.Fatalf("in-flight return lacks a legacy stop and retained selected speed: %+v", returning)
	}
	close()

	current := copyProbeWorld(t, path)
	state, store, close = autoProbeActor(t, current)
	nextProbeFuelTurn(t, state)
	if got := savedAutoProbe(t, store, 11); got.Fuel >= returning.Fuel || got.Speed != 0 || got.OrderedSpeed() != 1 {
		t.Fatalf("native cold reopen did not continue the safe return: %+v", got)
	}
	close()

	encoded, err := json.Marshal(returning)
	requirePhaseSave(t, err)
	var old legacyShip
	requirePhaseSave(t, json.Unmarshal(encoded, &old))
	if old.Speed != 0 || old.ProbeOrder.Mode != model.ProbeSurvey || old.WhatDest != model.LevelPlan {
		t.Fatalf("older decoder must see a stopped probe even with an in-flight destination: %+v", old)
	}
	encoded, err = json.Marshal(old)
	requirePhaseSave(t, err)
	var rewritten model.Ship
	requirePhaseSave(t, json.Unmarshal(encoded, &rewritten))
	if rewritten.ProbeOrder.FuelState != "" || rewritten.OrderedSpeed() != 0 {
		t.Fatalf("older rewrite must drop optional fields without restoring motion: %+v", rewritten)
	}
	seed, err := db.Open(path)
	requirePhaseSave(t, err)
	requirePhaseSave(t, seed.PutShip(&rewritten))
	requirePhaseSave(t, seed.Close())
	state, store, close = autoProbeActor(t, path)
	defer close()
	nextProbeFuelTurn(t, state)
	if got := savedAutoProbe(t, store, 11); got.Fuel != returning.Fuel || got.XPos != returning.XPos ||
		got.WhatDest != returning.WhatDest || got.OrderedSpeed() != 0 || !got.Alive {
		t.Fatalf("old rewrite followed by upgrade must leave the probe stopped: %+v", got)
	}
}
