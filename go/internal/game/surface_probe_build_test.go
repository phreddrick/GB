package game

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

const surfaceProbeCost = 24

func configureSurfaceProbeBuild(t *testing.T, f *factoryFixture, stock, fuel uint16, autoload bool, free ...uint32) {
	t.Helper()
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		p, r := f.state.planets[f.star][f.planet], f.state.races[0]
		p.Info[0].Resource, p.Info[0].Fuel = stock, fuel
		r.Governor[0].Toggle.AutoLoad = autoload
		for _, e := range []error{f.store.PutPlanet(p), f.store.PutRace(r)} {
			if e != nil {
				t.Error(e)
			}
		}
		for _, id := range free {
			if e := f.store.DeleteShip(id); e != nil {
				t.Error(e)
			}
		}
	})
	if t.Failed() {
		t.FailNow()
	}
}

// Independent full-record expectations using the original Go design, autoload,
// and initialization routines. Only the links and stock durability are new.
func surfaceProbeBuildExpected(t *testing.T, f *factoryFixture, governor int, before map[string]string, free, ids []uint32) (map[string]string, []string) {
	t.Helper()
	want := make(map[string]string, len(before)+len(ids))
	for k, v := range before {
		want[k] = v
	}
	var notices []string
	p, pe := f.store.GetPlanet(f.star, f.planet)
	st, se := f.store.GetStar(f.star)
	r, re := f.store.GetRace(1)
	if pe != nil || se != nil || re != nil || p == nil || st == nil || r == nil {
		t.Fatal("expected persisted construction context", pe, se, re)
	}
	legacy := &State{cfg: f.cfg}
	for _, id := range ids {
		for i, candidate := range free {
			if candidate == id {
				delete(want, fmt.Sprintf("%x/%016x", db.BucketShipFree, i+1))
			}
		}
		var child model.Ship
		legacy.getshipDefaults(&child, model.OtypeProbe, r)
		child.Number, child.Tech, child.Class = id, r.Tech, "Standard"
		child.WhatOrbits, child.WhatDest, child.Docked = model.LevelPlan, model.LevelPlan, true
		child.StOrbits, child.DestStar, child.PNumOrbits, child.DestPNum = f.star, f.star, f.planet, f.planet
		child.XPos, child.YPos, child.LandX, child.LandY = st.XPos+p.XPos, st.YPos+p.YPos, 6, 2
		child.NextShip, p.Ships = p.Ships, id
		p.Info[0].Resource -= child.BuildCost
		var crew int
		var fuel float64
		if r.Governor[governor].Toggle.AutoLoad {
			autoloadAtPlanet(1, &child, p, p.SectorAt(6, 2), &crew, &fuel)
		}
		legacy.initializeNewShip(1, governor, r, &child, fuel, crew)
		want[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(id))] = factoryBuildJSON(t, &child)
		notices = append(notices, fmt.Sprintf(":%d built at a cost of %d resources.\n", id, surfaceProbeCost),
			fmt.Sprintf("Technology %.1f.\n", r.Tech), fmt.Sprintf(":%d is on sector 6,2.\n", id),
			"This ship is robotic, and may not repair itself.\n", fmt.Sprintf("Loaded with 0 crew and %.1f fuel.\n", fuel))
	}
	if len(ids) != 0 {
		want[fmt.Sprintf("%x/%x", db.BucketPlanets, db.PlanetKey(f.star, f.planet))] = factoryBuildJSON(t, p)
	}
	return want, notices
}

func TestPlanetSurfaceProbeBatchAccounting(t *testing.T) {
	for _, tc := range []struct {
		name, count string
		stock, fuel uint16
		autoload    bool
		free, built []uint32
		refused     bool
	}{
		{"default without fuel", "", 2 * surfaceProbeCost, 30, false, nil, []uint32{7}, false},
		{"two fresh with partial fuel", " 2", 2 * surfaceProbeCost, 29, true, nil, []uint32{7, 8}, false},
		{"two free in LIFO order", " 2", 2 * surfaceProbeCost, 41, true, []uint32{40, 55}, []uint32{55, 40}, false},
		{"affordable prefix retains other ticket", " 2", 2*surfaceProbeCost - 1, 0, true, []uint32{40, 55}, []uint32{55}, true},
		{"no affordability retains all tickets", " 2", surfaceProbeCost - 1, 30, true, []uint32{40}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSurfaceConstructionFixture(t)
			configureSurfaceProbeBuild(t, f, tc.stock, tc.fuel, tc.autoload, tc.free...)
			want, notices := surfaceProbeBuildExpected(t, f, 0, factoryBuildRecords(t, f), tc.free, tc.built)
			var got []string
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				obj := f.state.planets[f.star][f.planet]
				f.state.SetRegistry(&factoryBuildRegistry{at: func(message string) {
					got = append(got, message)
					if !strings.Contains(message, "built at a cost") {
						return
					}
					p, err := f.store.GetPlanet(f.star, f.planet)
					if err != nil || obj != f.state.planets[f.star][f.planet] || !reflect.DeepEqual(obj, p) ||
						!reflect.DeepEqual(want, commandFixtureRecords(t, stringMustReadFactoryBuild(t, f.path))) {
						t.Error("notice before the complete durable planet and hull install")
					}
					for _, id := range tc.built {
						sh, err := f.store.GetShip(id)
						if err != nil || sh == nil || !reflect.DeepEqual(sh, f.state.ships[id]) {
							t.Errorf("notice before the install of #%d", id)
						}
					}
				}})
			})
			reply := f.command(t, "build : 6,2"+tc.count)
			wantReply := ""
			if tc.refused {
				wantReply = "You need 24r to construct this ship.\n"
			}
			if f.state.Mode() != ModeServing || reply != wantReply || !reflect.DeepEqual(got, notices) || !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatalf("wrong world or output: mode=%v reply=%q notices=%q", f.state.Mode(), reply, got)
			}
			reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
			if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatal("cold reopen changed the command's durable records")
			}
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
		})
	}
}

func TestBrowserBuildRequiresTheConfirmedPlanet(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	before := factoryBuildRecords(t, f)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		req := &mapOrderResponder{}
		f.state.cmdBuild(1, 0, []string{":", "6,2", "#planet:999/1"}, req)
		if req.text() != "Build refused: command scope no longer matches the selected planet.\n" {
			t.Fatal(req.text())
		}
	})
	if after := factoryBuildRecords(t, f); !reflect.DeepEqual(before, after) {
		t.Fatal("wrong planet changed persistent records")
	}
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		f.state.stars[f.star].SetExplored(1)
		target := "#planet:" + strconv.Itoa(int(f.star)) + "/" + strconv.Itoa(int(f.planet)+1)
		f.state.planets[f.star][f.planet].Info[0].Explored = false
		denied := &mapOrderResponder{}
		f.state.cmdBuild(1, 0, []string{":", "6,2", target}, denied)
		if denied.text() != "Build refused: command scope no longer matches the selected planet.\n" {
			t.Fatal("unexplored build target", denied.text())
		}
		f.state.planets[f.star][f.planet].Info[0].Explored = true
		req := &mapOrderResponder{}
		f.state.cmdBuild(1, 0, []string{":", "6,2", target}, req)
		if req.text() != "" {
			t.Fatal(req.text())
		}
	})
	built := f.snapshot(t)
	if built.StoredShip == nil || built.StoredPlanet.Ships != 7 || built.StoredShip.Type != model.OtypeProbe {
		t.Fatal("confirmed sector build did not persist a Probe")
	}
}

func TestPlanetSurfaceProbeBuildThenFuelAndLaunch(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	star := scrapStar(t, f)
	if reply := f.command(t, "build : 6,2"); reply != "" {
		t.Fatal(reply)
	}
	built := f.snapshot(t)
	if built.StoredShip == nil || built.StoredPlanet.Ships != 7 || built.StoredShip.NextShip != 6 || built.Star.AP != star.AP {
		t.Fatal("build did not persist its hull and planet head without spending AP")
	}
	if reply := f.command(t, "load #7 f"); !strings.Contains(reply, "20 fuel transferred.\n") {
		t.Fatal("same-turn load did not complete", reply)
	}
	loaded := f.snapshot(t)
	if loaded.StoredShip.Fuel != 20 || loaded.StoredPlanet.Info[0].Fuel != 10 || loaded.Star.AP[0] != star.AP[0]-1 ||
		math.Abs(loaded.StoredShip.Mass-loaded.StoredShip.BaseMass-20*f.cfg.MassFuel) > 1e-9 {
		t.Fatal("unexpected fuel, mass, planet stock or AP after immediate load")
	}
	beforeLaunch := surfaceSaved(t, f)
	want := factoryBuildRecords(t, f)
	if reply := f.command(t, "launch #7"); !strings.Contains(reply, "launched from planet") || f.state.Mode() != ModeServing {
		t.Fatal("same-turn launch did not complete", reply)
	}
	beforeLaunch.checkResult(t, f, false, want)
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) || scrapStar(t, f).AP[0] != star.AP[0]-2 {
		t.Fatal("cold reopen before a turn must retain the entire launch debit and hull state")
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
	waitTransferSegment(t, f.actorEnrollmentFixture)
	reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
	if snap := f.snapshot(t); snap.StoredShip.Docked || snap.Star.AP[0] != star.AP[0]-2 || snap.StoredPlanet.Info[0].Fuel != 10 {
		t.Fatal("normal scheduled segment/reopen lost the construction, transfer or launch")
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
}

func TestPlanetSurfaceProbeBuildGovernor(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		s := f.state
		r := s.races[0]
		activateFixtureGovernor(r, 1)
		r.Governor[1].Toggle.AutoLoad = true
		s.dirs[0][1] = s.dirs[0][0]
		if err := f.store.PutRace(r); err != nil {
			t.Error(err)
		}
	})
	command := func() string {
		t.Helper()
		r := &recordingResponder{}
		if err := f.state.HandleCommand(ctxT(t, 10*time.Second), 1, 1, "build : 6,2 1", r); err != nil {
			t.Fatal(err)
		}
		return r.text()
	}
	before := factoryBuildRecords(t, f)
	if reply := command(); reply != "You are not authorized in this system.\n" || !reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
		t.Fatal("unassigned governor was not refused before writing", reply)
	}
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		star := f.state.stars[f.star]
		star.Governor[0] = 1
		if err := f.store.PutStar(star); err != nil {
			t.Error(err)
		}
	})
	want, _ := surfaceProbeBuildExpected(t, f, 1, factoryBuildRecords(t, f), nil, []uint32{7})
	if reply := command(); reply != "" || f.state.Mode() != ModeServing || !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
		t.Fatal("assigned governor did not build its own autoloaded probe", reply)
	}
}

func TestPlanetSurfaceProbeBuildAdmission(t *testing.T) {
	t.Run("pending legacy orbit", func(t *testing.T) {
		f := newSurfaceConstructionFixture(t)
		buildPendingSurfaceHull(t, f, model.OtypePlow)
		expectPendingSurfaceAction(t, f, "build : 6,2", "surface-probe-build.before", "Construction deferred")
		waitTransferSegment(t, f.actorEnrollmentFixture)
		want, _ := surfaceProbeBuildExpected(t, f, 0, factoryBuildRecords(t, f), nil, []uint32{8})
		if reply := f.command(t, "build : 6,2"); reply != "" || !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
			t.Fatal("settled build failed", reply)
		}
	})
	t.Run("corrupt orbit", func(t *testing.T) {
		f := newSurfaceConstructionFixture(t)
		onEnrollmentActor(t, f.actorEnrollmentFixture, func() { f.state.ships[6].NextShip = 6 })
		before := factoryBuildRecords(t, f)
		if reply := f.command(t, "build : 6,2"); f.state.Mode() != ModeHalted || !strings.Contains(reply, "NOT_COMMITTED") ||
			!reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
			t.Fatal("malformed chain did not halt before writing", reply)
		}
	})
	t.Run("larger batch stays legacy", func(t *testing.T) {
		f := newSurfaceConstructionFixture(t)
		if reply := f.command(t, "build : 6,2 3"); reply != "" {
			t.Fatal(reply)
		}
		f.factory = 9
		x := f.snapshot(t)
		if x.StoredShip == nil || x.StoredShip.NextShip != 8 || x.ActorPlanet.Ships != 9 || x.StoredPlanet.Ships != 6 {
			t.Fatal("expected the existing larger-batch route")
		}
	})
}

func TestPlanetSurfaceProbeBuildRejectsLateWitnessChange(t *testing.T) {
	for _, witness := range []string{"stellar AP", "allocator"} {
		t.Run(witness, func(t *testing.T) {
			f := newSurfaceConstructionFixture(t)
			before := factoryBuildRecords(t, f)
			star := scrapStar(t, f)
			f.store.SetMetaFault(func(op string) error {
				if op != "surface-probe-build.before" {
					return nil
				}
				if witness == "allocator" {
					return f.store.DeleteShip(40)
				}
				star.AP[0]--
				return f.store.PutStar(star)
			})
			reply := f.command(t, "build : 6,2 2")
			f.store.SetMetaFault(nil)
			if f.state.Mode() != ModeHalted || !strings.Contains(reply, "NOT_COMMITTED") {
				t.Fatal("a stale preimage was not rejected", reply)
			}
			after := factoryBuildRecords(t, f)
			if witness == "allocator" {
				free, err := f.store.FreeShipNums()
				if err != nil || !reflect.DeepEqual(free, []uint32{40}) {
					t.Fatal("late free-list entry lost", free, err)
				}
				key := fmt.Sprintf("bucket:%x", db.BucketShipFree)
				after[key] = before[key]
				delete(after, fmt.Sprintf("%x/%016x", db.BucketShipFree, 1))
			} else {
				key := fmt.Sprintf("%x/%x", db.BucketStars, db.StarKey(f.star))
				before[key] = factoryBuildJSON(t, star)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatal("stale command wrote records beyond the independent late change")
			}
		})
	}
}

func TestPlanetSurfaceProbeBuildFaultOutcomes(t *testing.T) {
	for _, stage := range []string{"write:3", "write:5", "before-commit", "commit-error", "after-commit"} {
		t.Run(stage, func(t *testing.T) {
			f := newSurfaceConstructionFixture(t)
			free, ids := []uint32{40, 55}, []uint32{55, 40}
			configureSurfaceProbeBuild(t, f, 48, 29, true, free...)
			before := factoryBuildRecords(t, f)
			installed, outcome := false, "NOT_COMMITTED"
			want := before
			if stage == "after-commit" || stage == "commit-error" {
				want, _ = surfaceProbeBuildExpected(t, f, 0, before, free, ids)
				installed, outcome = stage == "after-commit", "COMMITTED"
				if !installed {
					outcome = "UNCERTAIN"
				}
			}
			reg := &factoryBuildRegistry{}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() { f.state.SetRegistry(reg) })
			f.store.SetMetaFault(func(op string) error {
				if op == "surface-probe-build."+stage {
					return errors.New("injected construction fault")
				}
				return nil
			})
			reply := f.command(t, "build : 6,2 2")
			f.store.SetMetaFault(nil)
			if f.state.Mode() != ModeHalted || !strings.Contains(reply, outcome) || strings.Contains(reg.all(), "built at a cost") ||
				!reflect.DeepEqual(want, factoryBuildRecords(t, f)) || f.store.CommandWriteUncertain() != (outcome == "UNCERTAIN") {
				t.Fatalf("wrong fault outcome: reply=%q notices=%q store_equal=%v uncertain=%v", reply, reg.all(),
					reflect.DeepEqual(want, factoryBuildRecords(t, f)), f.store.CommandWriteUncertain())
			}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				for _, id := range ids {
					if (f.state.ships[id] != nil) != installed {
						t.Errorf("unexpected actor install for #%d, outcome %s", id, outcome)
					}
				}
			})
			if !errors.Is(f.state.Stop(ctxT(t, 10*time.Second)), ErrHaltedNotFlushed) || !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatal("HALT shutdown changed the checked outcome")
			}
		})
	}
}

func TestPlanetSurfaceProbeBuildRealProcessCrash(t *testing.T) {
	for _, stage := range []string{"write:1", "write:2", "write:3", "write:4", "write:5", "before-commit", "after-commit", "preinstall", "installed"} {
		t.Run(stage, func(t *testing.T) {
			f := newSurfaceConstructionFixture(t)
			free, ids := []uint32{40}, []uint32{40, 41}
			configureSurfaceProbeBuild(t, f, 48, 29, true, free...)
			if err := f.state.Stop(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal(err)
			}
			before := factoryBuildRecords(t, f)
			want, _ := surfaceProbeBuildExpected(t, f, 0, before, free, ids)
			sched, err := f.store.GetSchedule()
			if err != nil || sched == nil {
				t.Fatal("missing saved clock", err)
			}
			committed := stage == "after-commit" || stage == "preinstall" || stage == "installed"
			if !committed {
				want = before
			}
			killConstructionAt(t, f, "surface-probe-build."+stage, sched.SavedAt)
			if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatal("real process death produced an incomplete durable change")
			}
			f.open(t)
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			if stage == "after-commit" || stage == "before-commit" {
				waitTransferSegment(t, f.actorEnrollmentFixture)
				f.restart(t)
				for _, id := range ids {
					if sh, err := f.store.GetShip(id); err != nil || (sh != nil) != committed {
						t.Fatalf("normal segment/restart changed the crash outcome for #%d: %v", id, err)
					}
				}
			}
		})
	}
}

// Inject a persisted change only after admission has accepted the actor and
// store preimages. The expected world contains that change and nothing else.
func checkSurfaceProbeLateRecord(t *testing.T, f *factoryFixture, key, value string, write func() error) {
	t.Helper()
	want := factoryBuildRecords(t, f)
	want[key] = value
	actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
	injected := false
	f.store.SetMetaFault(func(op string) error {
		if op != "surface-probe-build.before" {
			return nil
		}
		err := write()
		injected = err == nil
		return err
	})
	reply := f.command(t, "build : 6,2 2")
	f.store.SetMetaFault(nil)
	if !injected || reply != "Construction NOT_COMMITTED; engine halted for reconciliation.\n" || f.state.Mode() != ModeHalted || f.store.CommandWriteUncertain() {
		t.Errorf("expected exact late-witness refusal, got %q with injected=%t and mode=%v", reply, injected, f.state.Mode())
	}
	if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
		t.Error("the original actor world and only the injected durable drift must remain")
	}
}

func TestPlanetSurfaceProbeBuildRejectsLateOrbitShip(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	configureSurfaceProbeBuild(t, f, 48, 29, true, 40, 55)
	// This ship is in the existing orbit, behind the head, and is not built or written by the operation.
	ship := landingShip(t, f, 5)
	ship.Damage++
	key := fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(ship.Number))
	checkSurfaceProbeLateRecord(t, f, key, factoryBuildJSON(t, ship), func() error { return f.store.PutShip(ship) })
}

func TestPlanetSurfaceProbeBuildRejectsLateRace(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	configureSurfaceProbeBuild(t, f, 48, 29, true, 40, 55)
	race, err := f.store.GetRace(1)
	if err != nil || race == nil {
		t.Fatal("missing persisted race", err)
	}
	race.Governor[0].Toggle.AutoLoad = false
	key := fmt.Sprintf("%x/%x", db.BucketRaces, db.RaceKey(1))
	checkSurfaceProbeLateRecord(t, f, key, factoryBuildJSON(t, race), func() error { return f.store.PutRace(race) })
}

func TestCommitSurfaceProbeBuildRejectsForgedProposal(t *testing.T) {
	f := newSurfaceConstructionFixture(t)
	configureSurfaceProbeBuild(t, f, 48, 29, true, 40, 55)
	want := factoryBuildRecords(t, f)
	actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		s := f.state
		planet := s.planets[f.star][f.planet]
		orbit, err := constructionChain(planet.Ships, func(id uint32) (*model.Ship, error) { return s.ships[id], nil })
		if err != nil {
			t.Error(err)
			return
		}
		input := commandrules.SurfaceProbeBuild{Player: 1, X: 6, Y: 2, Count: 2, Scope: s.dirs[0][0],
			Race: s.races[0], Star: s.stars[f.star], Planet: planet, Orbit: orbit}
		tickets, err := f.store.SurfaceProbeBuildCandidates(2, s.liveShipNumberPinned)
		if err != nil || len(tickets) != 2 || tickets[0].Number != 55 || tickets[1].Number != 40 {
			t.Errorf("fixture requires two valid LIFO tickets: %+v %v", tickets, err)
			return
		}
		proposal, err := commandrules.PlanSurfaceProbeBuild(input, []uint32{55, 40}, s.cfg)
		if err != nil {
			t.Error(err)
			return
		}
		proposal.Planet.Info[0].Resource++ // Forge one unit of credit on an otherwise valid proposal.
		out, err := f.store.CommitSurfaceProbeBuild(db.SurfaceProbeBuild{Input: input, Proposed: proposal,
			Allocations: tickets, Config: s.cfg, Pinned: s.liveShipNumberPinned})
		var commandErr *db.CommandError
		if out != db.CommandNotCommitted || !errors.As(err, &commandErr) || commandErr.Outcome != db.CommandNotCommitted || commandErr.Code != db.CommandInvalid {
			t.Errorf("expected invalid forged proposal refusal, got %v %v", out, err)
		}
	})
	if f.state.Mode() != ModeServing || f.store.CommandWriteUncertain() || !reflect.DeepEqual(want, factoryBuildRecords(t, f)) ||
		actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
		t.Error("forged proposal changed the world, allocator or actor status")
	}
}
