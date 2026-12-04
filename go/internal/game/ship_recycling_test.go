package game

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func TestCR16RetirementCrashBoundaries(t *testing.T) {
	for _, mode := range []string{"abort", "kill-before", "kill-inside", "kill-after", "segment"} {
		t.Run(mode, func(t *testing.T) {
			f := newTurnPhaseFixture("Graveyard")
			f.star.NovaStage = 15
			first, last := phaseCargo(8), phaseCargo(9)
			first.Alive, last.Alive = false, false
			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{first, last}, 50)
			initial, err := db.Open(path)
			requirePhaseSave(t, err)
			race, err := initial.GetRace(1)
			requirePhaseSave(t, err)
			race.Governor[0].Active = true
			requirePhaseSave(t, initial.PutRace(race))
			blocks, err := initial.GetBlocks()
			requirePhaseSave(t, err)
			blocks[0].SystemsOwned, blocks[0].VPs = 11, 110
			requirePhaseSave(t, initial.PutBlocks(blocks))
			before := digest(t, initial)
			requirePhaseSave(t, initial.Close())

			cold := runTurnPhases(t, path, mode, 27)
			committed := mode == "segment" || mode == "kill-after"
			for _, want := range []*model.Ship{first, last} {
				saved, readErr := cold.GetShip(want.Number)
				requirePhaseSave(t, readErr)
				if (saved == nil) != committed {
					t.Fatalf("ship #%d presence disagrees with commit: %+v", want.Number, saved)
				}
			}
			free, err := cold.FreeShipNums()
			requirePhaseSave(t, err)
			if !committed {
				if !slices.Equal(free, []uint32{50}) || digest(t, cold) != before {
					t.Fatalf("aborted turn changed cold state or free list: %v", free)
				}
				return
			}
			if !slices.Equal(free, []uint32{9, 8, 50}) {
				t.Fatalf("recycling must append in ascending number order and reuse LIFO: %v", free)
			}
			if mode == "kill-after" {
				saved, readErr := cold.GetBlocks()
				requirePhaseSave(t, readErr)
				mail, readErr := cold.ReadAndClearTelegrams(1, 0)
				requirePhaseSave(t, readErr)
				record := commitRecord(t, cold)
				if saved[0].SystemsOwned != 1 || saved[0].VPs != 10 ||
					strings.Count(strings.Join(mail, "\n"), "no longer undergoing nova") != 1 ||
					record.Turn != 1 || record.Segment != 0 || record.Kind != db.CommitKindUpdate {
					t.Fatalf("cold commit separated retirement from census, schedule or inbox: block=%+v record=%+v mail=%q",
						saved[0], record, mail)
				}
			}
			requirePhaseSave(t, cold.Close())
			next := runTurnPhases(t, path, "update", 27)
			after, err := next.FreeShipNums()
			requirePhaseSave(t, err)
			if !slices.Equal(after, free) {
				t.Fatalf("restart must not recycle again: %v", after)
			}
			if mode == "kill-after" {
				mail, readErr := next.ReadAndClearTelegrams(1, 0)
				requirePhaseSave(t, readErr)
				if strings.Contains(strings.Join(mail, "\n"), "no longer undergoing nova") {
					t.Fatalf("restart redelivered the completed nova: %q", mail)
				}
			}
			pool, err := next.TurnShipAllocator()
			requirePhaseSave(t, err)
			for _, want := range free {
				got, allocErr := pool.Next(nil)
				requirePhaseSave(t, allocErr)
				if got.Number != want {
					t.Fatalf("allocator got %d, want %d", got.Number, want)
				}
			}
		})
	}
}

func TestCR16LateWeaponWreckWaitsUntilNextTurn(t *testing.T) {
	path, _ := seedLateWeaponsTurn(t, true)
	runLateWeaponsTurn(t, path, "update")
	cold, err := db.Open(path)
	requirePhaseSave(t, err)
	ship, err := cold.GetShip(incomingMissile)
	requirePhaseSave(t, err)
	free, err := cold.FreeShipNums()
	requirePhaseSave(t, err)
	if ship == nil || ship.Alive || slices.Contains(free, incomingMissile) {
		t.Fatalf("late ABM casualty must be saved once before retirement, ship=%+v free=%v", ship, free)
	}
	requirePhaseSave(t, cold.Close())
	next := runTurnPhases(t, path, "segment", 27)
	ship, err = next.GetShip(incomingMissile)
	requirePhaseSave(t, err)
	free, err = next.FreeShipNums()
	requirePhaseSave(t, err)
	if ship != nil || !slices.Contains(free, incomingMissile) {
		t.Fatalf("next movement pass did not retire the unreferenced casualty, ship=%+v free=%v", ship, free)
	}
}

func cr16Retire(t *testing.T, f *actorEnrollmentFixture, ids ...uint32) {
	t.Helper()
	onEnrollmentActor(t, f, func() {
		for _, id := range ids {
			wreck := phaseCargo(id)
			wreck.Alive = false
			f.state.ships[id] = wreck
			if err := f.store.PutShip(wreck); err != nil {
				t.Error(err)
			}
		}
	})
	requirePhaseSave(t, f.state.TriggerSegment(ctxT(t, 10*time.Second)))
	for _, id := range ids {
		sh, err := f.store.GetShip(id)
		requirePhaseSave(t, err)
		if sh != nil {
			t.Fatalf("fixture did not retire #%d", id)
		}
	}
}

func cr16AddGuard(t *testing.T, f *factoryFixture) {
	t.Helper()
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		sh := factoryCopyShip(t, f.state.ships[77])
		sh.Number, sh.Type = 80, model.StypeCruiser
		sh.NextShip = f.state.stars[f.star].Ships
		f.state.stars[f.star].Ships = sh.Number
		f.state.ships[sh.Number] = sh
		for _, err := range []error{f.store.PutShip(sh), f.store.PutStar(f.state.stars[f.star])} {
			if err != nil {
				t.Error(err)
			}
		}
	})
}

func cr16RequireFree(t *testing.T, store *db.Store, want ...uint32) {
	t.Helper()
	free, err := store.FreeShipNums()
	requirePhaseSave(t, err)
	if !slices.Equal(free, want) {
		t.Fatalf("free=%v want=%v", free, want)
	}
}

func cr16OrdersPin(t *testing.T, f *factoryFixture, id uint32) {
	t.Helper()
	_ = f.command(t, fmt.Sprintf("order #80 protect #%d", id))
	guard := landingShip(t, f, 80)
	if uint32(guard.Protect.Ship) != id || !guard.Protect.On {
		t.Fatal("legacy protect order did not install the absent target")
	}
}

func TestCR16RecyclingDispatcherLIFO(t *testing.T) {
	f := stationFixture(t, 5, false)
	cr16AddGuard(t, f)
	cr16Retire(t, f.actorEnrollmentFixture, 90, 91, 92, 93)
	cr16RequireFree(t, f.store, 93, 92, 91, 90)
	cr16OrdersPin(t, f, 93)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		f.state.dirs[0][1].ShipNo = 90 // live-only pin, outside the builder's scope
	})
	check := func(command string, ids ...uint32) {
		t.Helper()
		want := stationExpected(t, f, factoryBuildRecords(t, f), ids...)
		out := f.command(t, command)
		if out != "" || f.state.Mode() != ModeServing || !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
			t.Fatalf("wrong checked build or allocator update: %s, output %q mode %v", command, out, f.state.Mode())
		}
		assertActorStoreAgreement(t, f.actorEnrollmentFixture)
	}
	check("build S 2", 92, 91)
	cr16RequireFree(t, f.store, 93, 90)
	check("build S", 94)
	cr16RequireFree(t, f.store, 93, 90)
	// Protect 0 turns the order off but preserves the saved target. Reset
	// the target to a live ship before the reclaimed ID can be reused.
	_ = f.command(t, "order #80 protect #77")
	check("build S", 93)
	cr16RequireFree(t, f.store, 90)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() { f.state.dirs[0][1].ShipNo = 0 })
	check("build S", 90)
	cr16RequireFree(t, f.store)
}

func TestCR16RecyclingLegacyBuildKeepsAtomicSlots(t *testing.T) {
	f := stationFixture(t, 3, false, 85)
	cr16AddGuard(t, f)
	cr16Retire(t, f.actorEnrollmentFixture, 91, 92)
	cr16OrdersPin(t, f, 92)
	// Count three still takes the original split-save command. It uses the
	// ordinary free slot and fresh IDs, leaving both marked slots to the
	// callers that bind the pop and row in one transaction.
	out := f.command(t, "build S 3")
	for _, n := range []uint32{85, 93, 94} {
		sh, err := f.store.GetShip(n)
		requirePhaseSave(t, err)
		if sh == nil || sh.Type != model.StypeStation {
			t.Fatalf("legacy route did not build #%d: %+v output=%q", n, sh, out)
		}
	}
	cr16RequireFree(t, f.store, 92, 91)
}

func TestCR16RecyclingEnrollmentMakesProgress(t *testing.T) {
	for _, mode := range []string{"imported", "directory"} {
		t.Run(mode, func(t *testing.T) {
			f := newEnrollmentActor(t)
			first := enrollActor(t, f, actorEnrollmentRequest("operator"))
			cr16Retire(t, f, 90)
			onEnrollmentActor(t, f, func() {
				if mode == "directory" {
					f.state.dirs[0][1].ShipNo = 90
					return
				}
				sh := f.state.ships[first.Placement.GovernmentShip]
				sh.Special.Transport = &model.TransportSpecial{Target: 90}
				if err := f.store.PutShip(sh); err != nil {
					t.Error(err)
				}
			})
			secondReq := actorEnrollmentRequest("account-2")
			second := enrollActor(t, f, secondReq)
			if second.Placement.GovernmentShip != 91 {
				t.Fatalf("enrollment did not fall back to a fresh ID: %+v", second.Placement)
			}
			cr16RequireFree(t, f.store, 90)

			f.restart(t)
			if retry := enrollActor(t, f, secondReq); retry.Placement != second.Placement || !retry.Replay {
				t.Fatalf("wrong placement replay after restart: %+v", retry)
			}
			onEnrollmentActor(t, f, func() {
				sh := f.state.ships[first.Placement.GovernmentShip]
				sh.Special.Transport = nil
				if err := f.store.PutShip(sh); err != nil {
					t.Error(err)
				}
			})
			third := enrollActor(t, f, actorEnrollmentRequest("account-3"))
			if third.Placement.GovernmentShip != 90 {
				t.Fatalf("enrollment did not reclaim the cleared slot: %+v", third.Placement)
			}
			cr16RequireFree(t, f.store)
			assertActorStoreAgreement(t, f)
		})
	}
}

func TestCR16RecyclingCheckedLateReference(t *testing.T) {
	f := stationFixture(t, 2, true)
	cr16Retire(t, f.actorEnrollmentFixture, 92)
	r, err := f.store.GetRace(1)
	requirePhaseSave(t, err)
	witness := landingShip(t, f, r.GovShip)
	before := factoryBuildRecords(t, f)
	witness.Protect.Ship = 92
	// The witness is not in the builder's star-orbit chain. The changed
	// allocation must be detected by the store's re-selection itself.
	f.store.SetMetaFault(func(op string) error {
		if op == "star-cargo-build.before" {
			return f.store.PutShip(witness)
		}
		return nil
	})
	out := f.command(t, "build S")
	f.store.SetMetaFault(nil)
	before[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(witness.Number))] = factoryBuildJSON(t, witness)
	if f.state.Mode() != ModeHalted || !strings.Contains(out, "halted") {
		t.Fatalf("late allocator conflict did not fail closed: %q (%v)", out, f.state.Mode())
	}
	assertStationNoFlush(t, f, before)
	cr16RequireFree(t, f.store, 92)

	// Restart is the existing reconciliation boundary. The conflicting
	// reference remains durable, so the same command now chooses a fresh ID.
	requirePhaseSave(t, f.store.Close())
	f.store, err = db.Open(f.path)
	requirePhaseSave(t, err)
	if !reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
		t.Fatal("cold restart changed the refused transaction")
	}
	f.open(t)
	_ = f.command(t, "cs #77")
	want := stationExpected(t, f, before, 93)
	if out = f.command(t, "build S"); out != "" || !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
		t.Fatalf("late pin stranded construction after restart: %q", out)
	}
	cr16RequireFree(t, f.store, 92)
}

func TestCR16RecyclingCheckedCrashAndRestart(t *testing.T) {
	for _, stage := range []string{"before", "write:1", "write:5", "after-commit"} {
		t.Run(stage, func(t *testing.T) {
			f := stationFixture(t, 2, true)
			cr16AddGuard(t, f)
			cr16Retire(t, f.actorEnrollmentFixture, 91, 92)
			cr16OrdersPin(t, f, 92)
			checkStarCargoCrash(t, f, stage, "build S 2", model.StypeStation, 427, []uint32{91, 93})
			if stage == "after-commit" {
				cr16RequireFree(t, f.store, 92)
			} else {
				cr16RequireFree(t, f.store, 92, 91)
			}
		})
	}
}

func TestCR16RecyclingWasteSpawn(t *testing.T) {
	for _, mode := range []string{"same turn", "next turn", "pinned", "stored-only pin", "actor-only pin", "late-abort"} {
		t.Run(mode, func(t *testing.T) {
			f := newTurnPhaseFixture("Toxic")
			gov, wreck := phaseCargo(2), phaseCargo(8)
			wreck.Alive = false
			gov.Type, gov.Docked, gov.WhatDest = model.OtypeGov, true, model.LevelPlan
			f.planet.Ships = gov.Number
			f.planet.Info[0].ToxThresh, f.planet.Info[0].Resource = 10, 1000
			f.planet.Conditions[model.AtmosToxic] = 50
			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{gov, wreck}, 0)
			if mode != "same turn" {
				segment := runTurnPhases(t, path, "segment", 10)
				cr16RequireFree(t, segment, 8)
				if mode == "pinned" || mode == "stored-only pin" {
					sh, err := segment.GetShip(gov.Number)
					requirePhaseSave(t, err)
					sh.Protect.Ship = 8
					requirePhaseSave(t, segment.PutShip(sh))
				}
				requirePhaseSave(t, segment.Close())
			}
			if mode == "late-abort" {
				old, err := db.Open(path)
				requirePhaseSave(t, err)
				before := digest(t, old)
				requirePhaseSave(t, old.Close())
				cold := runTurnPhases(t, path, "kill-inside", 10)
				if digest(t, cold) != before {
					t.Fatal("resumed allocation leaked across the crash")
				}
				return
			}
			var cold *db.Store
			if mode == "actor-only pin" || mode == "stored-only pin" {
				store, err := db.Open(path)
				requirePhaseSave(t, err)
				state, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
				requirePhaseSave(t, err)
				onActor(t, state, func() {
					if mode == "actor-only pin" {
						state.dirs[0][1].ShipNo = 8
					} else {
						// Drop the actor's order after loading. The prior
						// durable graph still owns this ID until commit.
						state.testHooks = &testHooks{afterTurnShipLoad: func() {
							state.ships[gov.Number].Protect.Ship = 0
						}}
					}
					state.testRandom = legacyFixtureRNG(10)
				})
				requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 10*time.Second)))
				onActor(t, state, func() { state.halt("fixture exits without shutdown flush", "") })
				if err := state.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
					t.Fatal(err)
				}
				requirePhaseSave(t, store.Close())
				cold, err = db.Open(path)
				requirePhaseSave(t, err)
				t.Cleanup(func() { _ = cold.Close() })
			} else {
				cold = runTurnPhases(t, path, "update", 10)
			}
			want := uint32(9)
			if mode == "next turn" {
				want = 8
				cr16RequireFree(t, cold)
			} else {
				cr16RequireFree(t, cold, 8)
			}
			planet, err := cold.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			ship, err := cold.GetShip(want)
			requirePhaseSave(t, err)
			if ship == nil || ship.Type != model.OtypeToxWC || planet.Ships != want || ship.NextShip != 2 ||
				planet.Info[0].Resource != 991 || planet.Conditions[model.AtmosToxic] != 30 {
				t.Fatalf("wrong spawn or debits in %s: ship=%+v head=%d stock=%d toxicity=%d",
					mode, ship, planet.Ships, planet.Info[0].Resource, planet.Conditions[model.AtmosToxic])
			}
		})
	}
}

func TestCR16RecyclingVNBatch(t *testing.T) {
	f := newTurnPhaseFixture("Replication")
	vn, first, pinned := phaseCargo(2), phaseCargo(9), phaseCargo(10)
	vn.Type, vn.Docked, vn.WhatDest = model.OtypeVN, true, model.LevelPlan
	if model.Shipdata[model.OtypeVN][model.AbilCost] != 100 {
		t.Fatal("fixture requires the original 100-resource replication cost")
	}
	vn.Resource, vn.MaxResource = 200, 200
	vn.Special.Mind = &model.MindSpecial{Busy: true, Progenitor: 1}
	first.Alive, pinned.Alive = false, false
	f.planet.Ships = vn.Number
	path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{vn, first, pinned}, 0)
	segment := runTurnPhases(t, path, "segment", 10)
	cr16RequireFree(t, segment, 10, 9)
	parent, err := segment.GetShip(vn.Number)
	requirePhaseSave(t, err)
	parent.Protect.Ship = 10
	requirePhaseSave(t, segment.PutShip(parent))
	requirePhaseSave(t, segment.Close())

	cold := runTurnPhases(t, path, "update", 10)
	cr16RequireFree(t, cold, 10)
	planet, err := cold.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	if planet.Ships != 11 {
		t.Fatalf("expected one reused ID then one fresh ID, head=%d", planet.Ships)
	}
	for i, pair := range [][2]uint32{{11, 9}, {9, 2}} {
		child, err := cold.GetShip(pair[0])
		requirePhaseSave(t, err)
		if child == nil || child.Type != model.OtypeVN || child.Special.Mind.Generation != 1 ||
			child.NextShip != pair[1] || child.BuildCost != 0 {
			t.Fatalf("replica %d was not installed exactly once: %+v", i, child)
		}
	}
	parent, err = cold.GetShip(vn.Number)
	requirePhaseSave(t, err)
	if parent.Resource != 0 || parent.Protect.Ship != 10 {
		t.Fatalf("VN reproduction changed the pinned target or split resource debits: %+v", parent)
	}
}

func TestCR16RetirementProtectsPreReloadActorReference(t *testing.T) {
	f := newTurnPhaseFixture("Pending order")
	wreck, observer := phaseCargo(8), phaseCargo(1)
	wreck.Alive = false
	path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{wreck, observer}, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	t.Cleanup(func() { _ = store.Close() })
	state, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	t.Cleanup(func() { _ = state.Stop(ctxT(t, 10*time.Second)) })
	onActor(t, state, func() {
		// The turn reload drops the pending order from memory. This turn
		// must not also recycle the identity the pending order named.
		state.ships[observer.Number].Protect.Ship = 8
	})
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 10*time.Second)))
	if ship, err := store.GetShip(8); err != nil || ship == nil {
		t.Fatalf("pending order was ignored during retirement: %+v %v", ship, err)
	}
	cr16RequireFree(t, store)
	requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 10*time.Second)))
	if ship, err := store.GetShip(8); err != nil || ship != nil {
		t.Fatalf("settled unreferenced wreck not retired: %+v %v", ship, err)
	}
	cr16RequireFree(t, store, 8)
}
