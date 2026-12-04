package game

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

type cr13Fleet [4]*model.Ship // outer carrier, inner carrier, leaf, and sibling

func newCR13Fleet(outer, leaf, sibling uint32) cr13Fleet {
	ship := func(n uint32, owner, governor uint8, hold, crew, troops, resource, destruct uint16, fuel float64) *model.Ship {
		hull := model.StypeShuttle
		if hold != 0 {
			hull = model.StypeCarrier
		}
		return &model.Ship{Number: n, Type: hull, Owner: owner, Governor: governor, Race: owner,
			Alive: true, Active: true, WhatOrbits: model.LevelStar,
			Size: 1 + hold, MaxHanger: hold, Hanger: 99, Mass: 100,
			Popn: crew, Troops: troops, Resource: resource, Destruct: destruct, Fuel: fuel,
			MaxCrew: 4, MaxResource: 10, MaxDestruct: 4, MaxFuel: 20}
	}
	fleet := cr13Fleet{
		ship(outer, 1, 3, 40, 3, 2, 7, 4, 20),
		ship(2, 2, 2, 10, 2, 1, 4, 2, 10),
		ship(leaf, 2, 2, 0, 1, 0, 1, 0, 4),
		ship(sibling, 1, 2, 0, 0, 0, 3, 0, 0),
	}
	fleet[0].Armor, fleet[0].Ships = 2, fleet[1].Number
	fleet[1].Ships, fleet[1].NextShip = fleet[2].Number, fleet[3].Number
	for i, holder := range []int{0, 1, 0} {
		child := fleet[i+1]
		child.Docked = true
		child.WhatOrbits, child.WhatDest = model.LevelShip, model.LevelShip
		child.DestShipNo = fleet[holder].Number
	}
	return fleet
}

func seedCR13Fleet(t *testing.T, fleet cr13Fleet, recycle uint32) string {
	t.Helper()
	f := newTurnPhaseFixture("Dockyard")
	f.star.Ships = fleet[0].Number
	path := seedTurnPhases(t, []turnPhaseFixture{f}, fleet[:], recycle)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	for i, mass := range []float64{2, 5} {
		race, err := store.GetRace(i + 1)
		requirePhaseSave(t, err)
		race.Mass = mass
		race.Governor[2].Active, race.Governor[3].Active = true, true
		requirePhaseSave(t, store.PutRace(race))
	}
	requirePhaseSave(t, store.Close())
	return path
}

func assertCR13Fleet(t *testing.T, store *db.Store, fleet cr13Fleet, masses [4]float64, leafOwner uint8) {
	t.Helper()
	owners := [4]uint8{1, 1, leafOwner, 1}
	governors := [4]uint8{3, 3, 3, 3}
	if leafOwner == 2 {
		governors[2] = 2
	}
	for i, start := range fleet {
		sh, err := store.GetShip(start.Number)
		requirePhaseSave(t, err)
		if sh == nil {
			t.Fatalf("ship %d disappeared", start.Number)
		}
		t.Logf("ship %d: mass %.3f hangar %d owner/governor %d/%d crew race %d",
			sh.Number, sh.Mass, sh.Hanger, sh.Owner, sh.Governor, sh.Race)
		if math.Abs(sh.Mass-masses[i]) > 1e-9 || sh.Hanger != [4]uint16{12, 1, 0, 0}[i] {
			t.Errorf("ship %d mass/hangar = %g/%d, want %g/%d", sh.Number, sh.Mass, sh.Hanger, masses[i], [4]uint16{12, 1, 0, 0}[i])
		}
		if sh.Owner != owners[i] || sh.Governor != governors[i] || sh.Race != start.Race {
			t.Errorf("ship %d authority = %d/%d race %d, want %d/%d race %d", sh.Number,
				sh.Owner, sh.Governor, sh.Race, owners[i], governors[i], start.Race)
		}
		if sh.Ships != start.Ships || sh.NextShip != start.NextShip || sh.WhatOrbits != start.WhatOrbits || sh.DestShipNo != start.DestShipNo {
			t.Errorf("ship %d containment changed", sh.Number)
		}
	}
}

func TestCR13ShipPrepassAtTurnBoundary(t *testing.T) {
	// Golden numbers from running the original C domass/doown and the
	// ascending-ID driver block with this same four-ship fixture.
	for _, mode := range []string{"update", "segment"} {
		t.Run(mode+"/carrier-last", func(t *testing.T) {
			fleet := newCR13Fleet(4, 1, 3)
			path := seedCR13Fleet(t, fleet, 0)
			store := runTurnPhases(t, path, mode, 27)
			assertCR13Fleet(t, store, fleet, [4]float64{45.9, 24.9, 6.5, 1.5}, 2)
			requirePhaseSave(t, store.Close())
			// Start another actor from the first committed state. The C
			// recursion visits the leaf before installing the parent's owner.
			store = runTurnPhases(t, path, mode, 27)
			assertCR13Fleet(t, store, fleet, [4]float64{33.9, 12.9, 3.5, 1.5}, 1)
		})
		t.Run(mode+"/carrier-first", func(t *testing.T) {
			fleet := newCR13Fleet(1, 3, 4)
			path := seedCR13Fleet(t, fleet, 0)
			store := runTurnPhases(t, path, mode, 27)
			assertCR13Fleet(t, store, fleet, [4]float64{45.9, 15.9, 3.5, 1.5}, 1)
		})
	}
}

func TestCR13LoadedMassAffectsCurrentMovement(t *testing.T) {
	fleet := newCR13Fleet(4, 1, 3)
	root := fleet[0]
	root.Speed, root.MaxSpeed = 1, 1
	root.Navigate = model.NavigateState{On: true, Bearing: 90, Turns: 2}
	path := seedCR13Fleet(t, fleet, 0)
	store := runTurnPhases(t, path, "segment", 27)
	cfg := testConfig(t, path)
	got, err := store.GetShip(root.Number)
	requirePhaseSave(t, err)
	fuelUsed := 0.5 * 45.9 * cfg.FuelUse / float64(cfg.MovesPerUpdate)
	if got == nil || !got.Alive || got.WhatOrbits != model.LevelStar || got.XPos <= root.XPos ||
		math.Abs(got.Fuel-(20-fuelUsed)) > 1e-9 || math.Abs(got.Mass-(45.9-fuelUsed*cfg.MassFuel)) > 1e-9 {
		t.Fatalf("movement must use this segment's recomputed loaded mass and charge %g fuel: %+v", fuelUsed, got)
	}
}

// Independent C expression using the durable pre-movement dimensions and
// cargo, rather than a cached or post-movement Mass.
func cr13ReferenceLocalMass(cfg *config.Config, sh *model.Ship, raceMass float64) float64 {
	return 1 + cfg.MassArmor*float64(sh.Armor) + cfg.MassSize*(float64(sh.Size)-float64(sh.MaxHanger)) +
		cfg.MassHanger*float64(sh.MaxHanger) + cfg.MassGuns*float64(sh.Primary)*float64(sh.PrimType) +
		cfg.MassGuns*float64(sh.Secondary)*float64(sh.SecType) + (float64(sh.Popn)+float64(sh.Troops))*raceMass +
		float64(sh.Destruct)*cfg.MassDestruct + sh.Fuel*cfg.MassFuel + float64(sh.Resource)*cfg.MassResource
}

func TestCR13DurableCargoFeedsPrepass(t *testing.T) {
	f := newCargoFixture(t, true)
	response := f.command(t, fmt.Sprintf("load #%d r 2", f.factory))
	if !strings.Contains(response, "2 resources transferred.") {
		t.Fatal("checked cargo dispatch did not transfer two resources:", response)
	}
	child, err := f.store.GetShip(f.factory)
	requirePhaseSave(t, err)
	holder, err := f.store.GetShip(f.partner)
	requirePhaseSave(t, err)
	race, err := f.store.GetRace(1)
	requirePhaseSave(t, err)
	if child.Resource != 12 || holder.Resource != 28 {
		t.Fatalf("expected already-durable cargo preimages, got child/holder %d/%d", child.Resource, holder.Resource)
	}
	wantChild := cr13ReferenceLocalMass(f.cfg, child, race.Mass)
	wantHolder := wantChild + cr13ReferenceLocalMass(f.cfg, holder, race.Mass)
	requirePhaseSave(t, f.state.TriggerSegment(ctxT(t, 10*time.Second)))
	check := func() {
		t.Helper()
		for _, check := range []struct {
			id       uint32
			resource uint16
			mass     float64
		}{{f.factory, 12, wantChild}, {f.partner, 28, wantHolder}} {
			stored, err := f.store.GetShip(check.id)
			requirePhaseSave(t, err)
			if stored == nil || stored.Resource != check.resource || math.Abs(stored.Mass-check.mass) > 1e-9 {
				t.Fatalf("durable ship %d lost cargo or loaded mass, want %d/%g: %+v", check.id, check.resource, check.mass, stored)
			}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				actor := f.state.ships[check.id]
				if actor == nil || actor.Resource != stored.Resource || actor.Mass != stored.Mass {
					t.Errorf("ship %d differs between actor and store", check.id)
				}
			})
		}
	}
	check()
	f.restart(t)
	check()
}

func TestCR13ReusedExteriorIDDoesNotTransferAuthority(t *testing.T) {
	fleet := newCR13Fleet(4, 1, 3)
	root := fleet[0]
	root.Docked, root.WhatDest, root.DestShipNo, root.NextShip = true, model.LevelShip, 9, 9
	fleet[3].NextShip = 9 // a stale hold-list tail pointing at a recycled exterior ID
	path := seedCR13Fleet(t, fleet, 9)
	before, err := db.Open(path)
	requirePhaseSave(t, err)
	id, err := before.AllocShipNum()
	requirePhaseSave(t, err)
	if id != 9 {
		t.Fatalf("fixture allocator did not reuse the stale reference: %d", id)
	}
	peer := &model.Ship{Number: id, Owner: 2, Race: 2, Governor: 2, Type: model.StypeCargo, Alive: true, Docked: true,
		WhatOrbits: model.LevelStar, WhatDest: model.LevelShip, DestShipNo: root.Number, Size: 1}
	requirePhaseSave(t, before.PutShip(peer))
	requirePhaseSave(t, before.PutShip(phaseCargo(8)))
	requirePhaseSave(t, before.DeleteShip(8))
	requirePhaseSave(t, before.Close())
	store := runTurnPhases(t, path, "update", 27)
	got, err := store.GetShip(id)
	requirePhaseSave(t, err)
	if got == nil || !got.Alive || got.Owner != 2 || got.Governor != 2 || got.WhatOrbits != model.LevelStar ||
		!got.Docked || got.WhatDest != model.LevelShip || got.DestShipNo != root.Number {
		t.Fatalf("unrelated recycled exterior ship must not gain hold mass or authority: %+v", got)
	}
	holder, err := store.GetShip(root.Number)
	requirePhaseSave(t, err)
	if holder == nil || holder.Owner != 1 || holder.Governor != 3 || holder.Hanger != 12 ||
		math.Abs(holder.Mass-45.9) > 1e-9 || holder.NextShip != id {
		t.Fatalf("stale hold tail must not affect the genuine carrier: %+v", holder)
	}
	tail, err := store.GetShip(fleet[3].Number)
	requirePhaseSave(t, err)
	if tail == nil || tail.NextShip != 0 {
		t.Fatalf("normal late orbit rebuild should clean the stale hold tail: %+v", tail)
	}
	free, err := store.FreeShipNums()
	requirePhaseSave(t, err)
	if !slices.Equal(free, []uint32{8}) {
		t.Fatalf("turn moved a free slot during the hold prepass: %v", free)
	}
}

func TestCR13CyclicHoldHaltsWithoutFlush(t *testing.T) {
	for _, kind := range []string{"siblings", "containment"} {
		t.Run(kind, func(t *testing.T) {
			fleet := newCR13Fleet(4, 1, 3)
			want := "cyclic hold list"
			if kind == "siblings" {
				fleet[3].NextShip = fleet[1].Number
			} else {
				fleet[0].WhatOrbits, fleet[0].WhatDest, fleet[0].Docked = model.LevelShip, model.LevelShip, true
				fleet[0].DestShipNo = fleet[1].Number
				fleet[1].Ships = fleet[0].Number
				want = "cyclic containment"
			}
			path := seedCR13Fleet(t, fleet, 0)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			defer func() { _ = store.Close() }()
			before := digest(t, store)
			s, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
			requirePhaseSave(t, err)
			err = s.TriggerSegment(ctxT(t, 10*time.Second))
			reason, _ := s.HaltDetails()
			if !errors.Is(err, ErrHalted) || s.Mode() != ModeHalted || !strings.Contains(reason, want) {
				t.Errorf("expected %s turn abort and HALTED, got %v / %s", want, err, reason)
			}
			if err := s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
				t.Errorf("cyclic hold must suppress shutdown flush: %v", err)
			}
			if digest(t, store) != before {
				t.Fatal("cyclic hold committed partial changes")
			}
		})
	}
}

func TestCR13PrepassCommitAndColdOpen(t *testing.T) {
	for _, mode := range []string{"abort", "kill-inside", "kill-after"} {
		t.Run(mode, func(t *testing.T) {
			fleet := newCR13Fleet(4, 1, 3)
			path := seedCR13Fleet(t, fleet, 9)
			before, err := db.Open(path)
			requirePhaseSave(t, err)
			old := digest(t, before)
			requirePhaseSave(t, before.Close())
			store := runTurnPhases(t, path, mode, 27)
			if mode != "kill-after" {
				if digest(t, store) != old {
					t.Fatal("uncommitted mass, hold ownership, free list or schedule changed")
				}
				return
			}
			record := commitRecord(t, store)
			schedule, err := store.GetSchedule()
			requirePhaseSave(t, err)
			if record.CommitSeq != 2 || record.Kind != db.CommitKindUpdate || record.Turn != 1 ||
				schedule.NumUpdates != 1 || schedule.NumSegments != 0 {
				t.Fatalf("ship state and full-update schedule did not commit together: %+v %+v", record, schedule)
			}
			assertCR13Fleet(t, store, fleet, [4]float64{45.9, 24.9, 6.5, 1.5}, 2)
			free, err := store.FreeShipNums()
			requirePhaseSave(t, err)
			if !slices.Equal(free, []uint32{9}) {
				t.Fatalf("unrelated free list changed: %v", free)
			}
			requirePhaseSave(t, store.Close())
			next := runTurnPhases(t, path, "segment", 27)
			assertCR13Fleet(t, next, fleet, [4]float64{33.9, 12.9, 3.5, 1.5}, 1)
		})
	}
}

func TestCR13MissingHoldLinkSettlesThroughOrbitRebuild(t *testing.T) {
	incomplete := newCR13Fleet(4, 1, 3)
	incomplete[0].Ships = 0
	path := seedCR13Fleet(t, incomplete, 0)
	store := runTurnPhases(t, path, "segment", 27)
	holder, err := store.GetShip(4)
	requirePhaseSave(t, err)
	child, err := store.GetShip(2)
	requirePhaseSave(t, err)
	if holder == nil || holder.Ships != 2 || math.Abs(holder.Mass-19.5) > 1e-9 || child == nil || child.Owner != 2 {
		t.Fatalf("an unconfirmed hold must wait for the existing orbit rebuild: holder=%+v child=%+v", holder, child)
	}
	requirePhaseSave(t, store.Close())
	store = runTurnPhases(t, path, "segment", 27)
	assertCR13Fleet(t, store, newCR13Fleet(4, 1, 3), [4]float64{45.9, 24.9, 6.5, 1.5}, 2)
}

func TestCR13MassAndHoldWidth(t *testing.T) {
	fleet := newCR13Fleet(4, 1, 3)
	root := fleet[0]
	root.Popn, root.Troops = 40000, 40000
	root.MaxHanger, root.Size = 60000, 60001
	fleet[1].MaxHanger, fleet[1].Size = 40000, 40001
	fleet[3].MaxHanger, fleet[3].Size = 40000, 40001
	path := seedCR13Fleet(t, fleet, 0)
	store := runTurnPhases(t, path, "segment", 27)
	got, err := store.GetShip(root.Number)
	requirePhaseSave(t, err)
	// Crew and troops are promoted in C. The Go hold stays full when these
	// adversarial stored children cannot fit in a uint16 total.
	if got == nil || math.Abs(got.Mass-174030.9) > 1e-9 || got.Hanger != math.MaxUint16 {
		t.Fatalf("large crew and hold counts must not wrap, want mass=174030.9 hold=65535: %+v", got)
	}
}

func newCR13SingleChildHold() (turnPhaseFixture, *model.Ship, *model.Ship) {
	f := newTurnPhaseFixture("Single hold")
	holder := &model.Ship{
		Number: 2, Type: model.StypeHabitat, Owner: 1, Governor: 3, Race: 1,
		Alive: true, Active: true, WhatOrbits: model.LevelStar, Ships: 1,
		Size: 21, MaxHanger: 20, Hanger: 17, Mass: 88, Fuel: 10, MaxFuel: 10,
		Resource: 10, MaxResource: 10,
	}
	child := &model.Ship{
		Number: 1, Type: model.StypeShuttle, Owner: 2, Governor: 2, Race: 2,
		Alive: true, Active: true, Docked: true, WhatOrbits: model.LevelShip,
		WhatDest: model.LevelShip, DestShipNo: holder.Number,
		Size: 3, Mass: 37, Fuel: 20, MaxFuel: 200, Resource: 10, MaxResource: 10,
		Destruct: 2, MaxDestruct: 2,
	}
	f.star.Ships = holder.Number
	return f, holder, child
}

func TestCR13DeadHeldChildCountsBeforeRebuild(t *testing.T) {
	for _, mode := range []string{"update", "segment"} {
		t.Run(mode, func(t *testing.T) {
			f, holder, child := newCR13SingleChildHold()
			child.Alive = false // sole child, with a reciprocal, persisted hold link
			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{holder, child, phaseWreckWitness(99, 1)}, 0)
			store := runTurnPhases(t, path, mode, 27)

			gotHolder, err := store.GetShip(holder.Number)
			requirePhaseSave(t, err)
			gotChild, err := store.GetShip(child.Number)
			requirePhaseSave(t, err)
			if gotHolder == nil || gotChild == nil || !gotHolder.Alive || gotChild.Alive || gotHolder.Ships != 0 {
				t.Fatalf("rebuild must exclude the dead child from the live hold: holder=%+v child=%+v", gotHolder, gotChild)
			}
			// The original C prepass adds mass 3.9 and immediate size 3
			// from the dead link. The offline Habitat retains that hangar
			// value through Go's rebuild, which refreshes live Carriers.
			if math.Abs(gotHolder.Mass-8.6) > 1e-9 || gotHolder.Hanger != 3 || math.Abs(gotChild.Mass-3.9) > 1e-9 {
				t.Errorf("dead held child must contribute mass and immediate hangar size: holder=%g/%d child=%g",
					gotHolder.Mass, gotHolder.Hanger, gotChild.Mass)
			}
			if gotChild.Owner != holder.Owner || gotChild.Governor != holder.Governor || gotChild.Race != child.Race {
				t.Errorf("dead held child must inherit holder authority and retain crew race: got %d/%d race %d",
					gotChild.Owner, gotChild.Governor, gotChild.Race)
			}

			requirePhaseSave(t, store.Close())
			store = runTurnPhases(t, path, mode, 27)
			gotHolder, err = store.GetShip(holder.Number)
			requirePhaseSave(t, err)
			if gotHolder == nil || math.Abs(gotHolder.Mass-4.7) > 1e-9 || gotHolder.Hanger != 0 || gotHolder.Ships != 0 {
				t.Fatalf("the next prepass must exclude the now-unlinked dead child: %+v", gotHolder)
			}
		})
	}
}

func TestCR13DeadTopLevelSkipsPrepass(t *testing.T) {
	for _, mode := range []string{"update", "segment"} {
		t.Run(mode, func(t *testing.T) {
			f, holder, child := newCR13SingleChildHold()
			holder.Type, holder.Alive = model.StypeCarrier, false
			// The dead exterior carrier has no containing ship. Its live
			// child gets its own top-level visit, with no path back up.
			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{holder, child}, 0)
			store := runTurnPhases(t, path, mode, 27)
			gotHolder, err := store.GetShip(holder.Number)
			requirePhaseSave(t, err)
			gotChild, err := store.GetShip(child.Number)
			requirePhaseSave(t, err)
			star, err := store.GetStar(0)
			requirePhaseSave(t, err)
			if gotHolder == nil || gotChild == nil || gotHolder.Alive || !gotChild.Alive || star.Ships != 0 {
				t.Fatalf("expected the dead carrier to be excluded from exterior orbit: holder=%+v child=%+v", gotHolder, gotChild)
			}
			if gotHolder.Mass != holder.Mass || gotHolder.Hanger != holder.Hanger {
				t.Errorf("dead exterior ship must retain stored mass and hangar: got %g/%d want %g/%d",
					gotHolder.Mass, gotHolder.Hanger, holder.Mass, holder.Hanger)
			}
			if gotChild.Owner != child.Owner || gotChild.Governor != child.Governor || math.Abs(gotChild.Mass-3.9) > 1e-9 {
				t.Errorf("live child must get its own mass calculation without inheriting a dead carrier's authority: got %g %d/%d",
					gotChild.Mass, gotChild.Owner, gotChild.Governor)
			}
		})
	}
}
