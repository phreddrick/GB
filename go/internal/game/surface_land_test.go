package game

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func surfaceLandFixture(t *testing.T, ap uint8, governor int) *factoryFixture {
	t.Helper()
	return surfaceLandHullFixture(t, model.StypeShuttle, ap, governor)
}

func surfaceLandHullFixture(t *testing.T, kind model.ShipType, ap uint8, governor int) *factoryFixture {
	t.Helper()
	f := surfaceLaunchHullFixture(t, kind, false, false, true, ap)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		s := f.state
		s.cfg.Defense = true
		sh, r := s.ships[77], s.races[0]
		sh.Docked, sh.WhatDest, sh.Damage, sh.Governor = false, model.LevelUniv, 0, 2
		activateFixtureGovernor(r, governor)
		activateFixtureGovernor(r, 2)
		s.dirs[0][governor] = s.dirs[0][0]
		for _, err := range []error{f.store.PutShip(sh), f.store.PutRace(r)} {
			if err != nil {
				t.Error(err)
			}
		}
	})
	return f
}

func TestCR17SurfaceLandImmediateLaunch(t *testing.T) {
	for _, kind := range []model.ShipType{model.StypeShuttle, model.OtypeProbe} {
		t.Run(model.ShipNames[kind], func(t *testing.T) {
			checkSurfaceLandImmediateLaunch(t, kind)
		})
	}
}

func checkSurfaceLandImmediateLaunch(t *testing.T, kind model.ShipType) {
	t.Helper()
	f := surfaceLandHullFixture(t, kind, 5, 1)
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
	before, records := surfaceSaved(t, f), factoryBuildRecords(t, f)
	want := landExpected(t, f, before, 0, 0, records)
	resp := &probeLaunchResponder{at: func(msg string) {
		if strings.Contains(msg, " landed on planet.") {
			got := surfaceSaved(t, f)
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(f.state.ships[77], want.ship) ||
				!reflect.DeepEqual(f.state.stars[f.star], want.star) {
				t.Errorf("landing success preceded durable state or actor installation: saved docked=%v saved AP=%d actor AP=%d",
					got.ship.Docked, got.star.AP[0], f.state.stars[f.star].AP[0])
			}
		}
	}}
	issueSurfaceLandCommand(t, f, 1, "land #77 0,0", resp)
	got := surfaceSaved(t, f)
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(records, factoryBuildRecords(t, f)) {
		t.Errorf("landing did not commit exactly ship and AP: saved docked=%v saved AP=%d", got.ship.Docked, got.star.AP[0])
	}
	launch := &recordingResponder{}
	issueSurfaceLandCommand(t, f, 1, "launch #77", launch)
	if !strings.Contains(launch.text(), "launched from planet") {
		t.Fatalf("immediate launch failed: %q", launch.text())
	}
	want.checkResult(t, f, false, records)
	if !reflect.DeepEqual(records, factoryBuildRecords(t, f)) || f.state.Mode() != ModeServing {
		t.Fatal("land/launch changed unrelated records or halted")
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
}

func landExpected(t *testing.T, f *factoryFixture, before surfaceSnapshot, x, y uint8, records map[string]string) surfaceSnapshot {
	t.Helper()
	sh, st, pl := *before.ship, *before.star, before.planet
	gravity := float64(pl.MaxX) * float64(pl.MaxY) * f.cfg.GravFactor
	fuel := sh.Mass * gravity * f.cfg.LandGravMassFactor
	sh.LandX, sh.LandY, sh.Docked = x, y, true
	sh.XPos, sh.YPos = st.XPos+pl.XPos, st.YPos+pl.YPos
	sh.Fuel, sh.Mass = sh.Fuel-fuel, sh.Mass-fuel*f.cfg.MassFuel
	sh.WhatDest, sh.DestStar, sh.DestPNum = model.LevelPlan, sh.StOrbits, sh.PNumOrbits
	st.AP[0]--
	records[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(sh.Number))] = factoryBuildJSON(t, &sh)
	records[fmt.Sprintf("%x/%x", db.BucketStars, db.StarKey(st.Number))] = factoryBuildJSON(t, &st)
	return surfaceSnapshot{&sh, &st, pl}
}

func issueSurfaceLandCommand(t *testing.T, f *factoryFixture, governor int, cmd string, resp net.Responder) {
	t.Helper()
	if err := f.state.HandleCommand(ctxT(t, 10*time.Second), 1, governor, cmd, resp); err != nil {
		t.Fatal(err)
	}
}

func TestCR17SurfaceLandDispatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, warning    string
		owner, condition uint8
		armed, allied    bool
		absent           bool
	}{
		{name: "neutral"},
		{name: "owned", owner: 1},
		{name: "allied armed but peaceful", owner: 2, armed: true, allied: true, warning: "You have landed on allied sector (Neighbor).\n"},
		{name: "hostile but no battery", owner: 2, warning: "You have landed on an alien sector (Neighbor).\n"},
		{name: "wasteland takes precedence", owner: 2, condition: model.SectorWasted, warning: "Warning: That sector is a wasteland!\n"},
		{name: "armed with no race row", owner: 2, armed: true, absent: true, warning: "You have landed on an alien sector (unknown).\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := surfaceLandFixture(t, 1, 1)
			var actors surfaceSnapshot
			var events []string
			observed := func(text string) { events = append(events, text) }
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				sh, st, pl := s.ships[77], s.stars[f.star], s.planets[f.star][f.planet]
				actors = surfaceSnapshot{sh, st, pl}
				// A non-root Shuttle with exactly enough fuel and one AP.
				pred := &model.Ship{Number: 78, Owner: 1, WhatOrbits: model.LevelPlan, StOrbits: f.star, PNumOrbits: f.planet, NextShip: 77}
				s.ships[78], pl.Ships = pred, 78
				sh.Fuel = sh.Mass * s.gravityOf(pl) * s.cfg.LandGravMassFactor
				sh.WhatDest, sh.DestShipNo = model.LevelShip, 78 // advisory destination, not hold membership
				pl.SectorAt(1, 0).Owner, pl.SectorAt(1, 0).Condition = tc.owner, tc.condition
				pl.Info[1].NumSectsOwned, st.Governor[1] = 1, 3
				if tc.armed {
					pl.Info[1].Popn, pl.Info[1].Guns, pl.Info[1].Destruct = 1, 1, 1
				}
				if !tc.absent {
					other := &model.Race{PlayerNum: 2, Name: "Neighbor", AtWar: 1}
					if tc.allied {
						s.races[0].Allied, other.Allied, other.AtWar = 2, 1, 0
					}
					s.races[1] = other
					if err := f.store.PutRace(other); err != nil {
						t.Error(err)
					}
				}
				for _, err := range []error{f.store.PutRace(s.races[0]), f.store.PutShip(pred), f.store.PutShip(sh), f.store.PutStar(st), f.store.PutPlanet(pl)} {
					if err != nil {
						t.Error(err)
					}
				}
				s.SetRegistry(&surfaceLaunchRegistry{at: func(p, g int, msg string) {
					if p != 2 || g != 3 {
						t.Errorf("observer routed to %d/%d", p, g)
					}
					observed(msg)
				}})
			})
			before, records := surfaceSaved(t, f), factoryBuildRecords(t, f)
			want := landExpected(t, f, before, 1, 0, records)
			observed = func(msg string) {
				events = append(events, msg)
				if !reflect.DeepEqual(surfaceSaved(t, f), want) || !reflect.DeepEqual(actors, want) ||
					actors.star != f.state.stars[f.star] || actors.ship != f.state.ships[77] || actors.planet != f.state.planets[f.star][f.planet] {
					t.Error("notice preceded full commit/install or lost actor identity", msg)
				}
			}
			var writes int
			f.store.SetMetaFault(func(stage string) error {
				if strings.HasPrefix(stage, "surface-land.write:") {
					writes++
				}
				return nil
			})
			issueSurfaceLandCommand(t, f, 1, "land #77 1,0", &probeLaunchResponder{at: observed})
			st, pl := f.state.starName(int(f.star)), f.state.planetName(int(f.star), int(f.planet))
			wantEvents := []string{fmt.Sprintf("Planet /%s/%s has gravity field of %.2f.\n", st, pl, f.state.gravityOf(before.planet)), "Distance to planet: 0.00.\n"}
			if tc.warning != "" {
				wantEvents = append(wantEvents, tc.warning)
			}
			wantEvents = append(wantEvents, fmt.Sprintf("s77 observed landing on sector 1,0, planet /%s/%s.\n", st, pl), "s77 landed on planet.\n")
			if !reflect.DeepEqual(events, wantEvents) || writes != 2 || f.state.Mode() != ModeServing ||
				!reflect.DeepEqual(records, factoryBuildRecords(t, f)) {
				t.Fatalf("events=%q, want %q, writes=%d, mode=%v", events, wantEvents, writes, f.state.Mode())
			}
		})
	}
}

func TestCR17SurfaceLandLegacyRoutes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cmd   string
		setup func(*State, *model.Ship, *model.Star, *model.Planet)
		want  string
		lands bool
		dies  bool
	}{
		{name: "bare ID", cmd: "land 77 0,0", want: "landed on planet.", lands: true},
		{name: "type selector", cmd: "land s 0,0", want: "landed on planet.", lands: true},
		{name: "extra argument", cmd: "land #77 0,0 extra", want: "landed on planet.", lands: true},
		{name: "damaged crash", setup: func(_ *State, sh *model.Ship, _ *model.Star, _ *model.Planet) { sh.Damage = 100 }, want: "crashes on sector", dies: true},
		{name: "fuel crash", setup: func(_ *State, sh *model.Ship, _ *model.Star, _ *model.Planet) { sh.Fuel = 0 }, want: "crashes on sector", dies: true},
		{name: "active planetary defense", setup: func(s *State, _ *model.Ship, _ *model.Star, pl *model.Planet) {
			s.races[1] = &model.Race{PlayerNum: 2, AtWar: 1}
			pl.Info[1].Popn, pl.Info[1].Guns, pl.Info[1].Destruct = 1, 1, 1
		}, want: "Distance to planet:"},
		{name: "zero AP", setup: func(_ *State, _ *model.Ship, st *model.Star, _ *model.Planet) { st.AP[0] = 0 }, want: "gov:1/1:You don't have 1 action points there.\n"},
		{name: "overload before AP", setup: func(_ *State, sh *model.Ship, st *model.Star, _ *model.Planet) {
			sh.Resource, st.AP[0] = sh.MaxResource+1, 0
		}, want: "s77 is too overloaded to land.\n"},
		{name: "scope mismatch", setup: func(s *State, _ *model.Ship, _ *model.Star, _ *model.Planet) { s.dirs[0][1].PlanetNum++ }, want: "You have to cs to the planet it orbits.\n"},
		{name: "bad coordinates", cmd: "land #77 -1,0", want: "Illegal coordinates.\n"},
		{name: "distance before coordinates", cmd: "land #77 -1,0", setup: func(s *State, sh *model.Ship, _ *model.Star, _ *model.Planet) {
			sh.XPos += 2 * s.cfg.DistToLand
		}, want: "closer to the planet"},
		{name: "other owner", setup: func(_ *State, sh *model.Ship, _ *model.Star, _ *model.Planet) { sh.Owner = 2 }},
		{name: "occupied hold", setup: func(_ *State, sh *model.Ship, _ *model.Star, _ *model.Planet) { sh.Ships, sh.Hanger = 78, 1 }, want: "landed on planet.", lands: true},
		{name: "Shuttle already docked", setup: func(_ *State, sh *model.Ship, _ *model.Star, _ *model.Planet) {
			sh.Docked, sh.WhatDest = true, model.LevelPlan
		}, want: "s77 is docked.\n"},
		{name: "different hull", setup: func(_ *State, sh *model.Ship, _ *model.Star, _ *model.Planet) { sh.Type = model.OtypeAFV }, want: "This ship is not equipped to land.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := surfaceLandFixture(t, 5, 1)
			reg := &fakeRegistry{}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				sh, st, pl := s.ships[77], s.stars[f.star], s.planets[f.star][f.planet]
				if tc.setup != nil {
					tc.setup(s, sh, st, pl)
				}
				s.SetRegistry(reg)
				for _, e := range []error{f.store.PutShip(sh), f.store.PutStar(st), f.store.PutPlanet(pl)} {
					if e != nil {
						t.Error(e)
					}
				}
			})
			before, records := surfaceSaved(t, f), factoryBuildRecords(t, f)
			f.store.SetMetaFault(func(stage string) error {
				if strings.HasPrefix(stage, "surface-land.") {
					t.Error("out-of-scope command entered checked writer", stage)
				}
				return nil
			})
			cmd := tc.cmd
			if cmd == "" {
				cmd = "land #77 0,0"
			}
			resp := &recordingResponder{}
			issueSurfaceLandCommand(t, f, 1, cmd, resp)
			out := resp.text() + reg.all()
			after := surfaceSaved(t, f)
			if (tc.want == "" && out != "") || !strings.Contains(out, tc.want) ||
				(tc.name == "distance before coordinates" && strings.Contains(out, "Illegal coordinates")) ||
				f.state.Mode() != ModeServing {
				t.Fatalf("unexpected legacy result %q mode=%v", out, f.state.Mode())
			}
			switch {
			case tc.lands || tc.dies:
				if after.ship.Alive == tc.dies || after.ship.Docked != tc.lands || after.star.AP[0] != before.star.AP[0] {
					t.Fatal("legacy landing/crash behavior changed")
				}
			case tc.name == "active planetary defense":
				if after.planet.Info[1].Destruct != 0 || after.star.AP[0] != before.star.AP[0] {
					t.Fatal("legacy defense did not fire and persist separately")
				}
			default:
				if !reflect.DeepEqual(records, factoryBuildRecords(t, f)) {
					t.Fatal("refusal wrote records")
				}
			}
		})
	}
}

func TestCR17SurfaceLandAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"pending star", "pending diplomacy", "detached exterior", "missing list link", "duplicate root"} {
		t.Run(tc, func(t *testing.T) {
			f := surfaceLandFixture(t, 5, 1)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				sh, pl := s.ships[77], s.planets[f.star][f.planet]
				var err error
				switch tc {
				case "pending star":
					s.stars[f.star].AP[0]--
				case "pending diplomacy":
					s.races[1] = &model.Race{PlayerNum: 2}
					warlike := *s.races[1]
					warlike.AtWar = 1
					pl.Info[1].Popn, pl.Info[1].Guns, pl.Info[1].Destruct = 1, 1, 1
					if err = f.store.PutPlanet(pl); err == nil {
						err = f.store.PutRace(&warlike)
					}
				case "detached exterior":
					pl.Ships = sh.NextShip
					err = f.store.PutPlanet(pl)
				case "missing list link":
					sh.NextShip = 999
					err = f.store.PutShip(sh)
				case "duplicate root":
					st := s.stars[f.star]
					st.Ships = 77
					err = f.store.PutStar(st)
				}
				if err != nil {
					t.Error(err)
				}
			})
			want, actor := factoryBuildRecords(t, f), actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			f.store.SetMetaFault(func(op string) error {
				if strings.HasPrefix(op, "surface-land.") {
					t.Error("unsettled or inconsistent state entered the writer", op)
				}
				return nil
			})
			resp := &recordingResponder{}
			issueSurfaceLandCommand(t, f, 1, "land #77 0,0", resp)
			status, prefix := ModeServing, "Landing deferred:"
			if tc == "missing list link" || tc == "duplicate root" {
				status, prefix = ModeHalted, "Landing NOT_COMMITTED;"
			}
			if f.state.Mode() != status || !strings.HasPrefix(resp.text(), prefix) ||
				!reflect.DeepEqual(want, factoryBuildRecords(t, f)) || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
				t.Fatalf("out=%q mode=%v, actor/store must be unchanged", resp.text(), f.state.Mode())
			}
			if status == ModeHalted {
				assertStationNoFlush(t, f, want)
			}
		})
	}
}

func TestCR17SurfaceLandConflictsAndOutcomes(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"late planet", "late ship", "late absent defender", "late diplomacy", "late competing root",
		"write:1", "write:2", "commit-error", "after-commit", "failed install"} {
		t.Run(tc, func(t *testing.T) {
			f := surfaceLandFixture(t, 5, 1)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				if tc == "late diplomacy" {
					r := &model.Race{PlayerNum: 2}
					f.state.races[1] = r
					if err := f.store.PutRace(r); err != nil {
						t.Error(err)
					}
				}
				pl := f.state.planets[f.star][f.planet]
				pl.Info[1].Popn, pl.Info[1].Guns, pl.Info[1].Destruct = 1, 1, 1
				if err := f.store.PutPlanet(pl); err != nil {
					t.Error(err)
				}
				f.state.SetRegistry(&surfaceLaunchRegistry{at: func(_, _ int, msg string) {
					t.Error("unexpected notice after failure", msg)
				}})
			})
			before, want := surfaceSaved(t, f), factoryBuildRecords(t, f)
			actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			point := "surface-land." + tc
			if strings.HasPrefix(tc, "late ") {
				point = "surface-land.before"
			}
			fault := func() error { return errors.New("injected landing fault") }
			switch tc {
			case "late planet":
				pl := *before.planet
				pl.Explored = !pl.Explored
				want[fmt.Sprintf("%x/%x", db.BucketPlanets, db.PlanetKey(f.star, f.planet))] = factoryBuildJSON(t, &pl)
				fault = func() error { return f.store.PutPlanet(&pl) }
			case "late ship":
				sh := *before.ship
				sh.Name = "late writer"
				want[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(sh.Number))] = factoryBuildJSON(t, &sh)
				fault = func() error { return f.store.PutShip(&sh) }
			case "late absent defender", "late diplomacy":
				r := &model.Race{PlayerNum: 2, AtWar: 1}
				want[fmt.Sprintf("%x/%x", db.BucketRaces, db.RaceKey(2))] = factoryBuildJSON(t, r)
				fault = func() error { return f.store.PutRace(r) }
			case "late competing root":
				sh := &model.Ship{Number: 199, Owner: 1, Ships: 77}
				want[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(sh.Number))] = factoryBuildJSON(t, sh)
				fault = func() error { return f.store.PutShip(sh) }
			}
			hit := false
			if tc == "failed install" {
				onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
					f.state.testHooks.beforeCommandInstall = func() {
						hit = true
						f.state.dirs[0][1].ShipNo = 77
					}
				})
			} else {
				f.store.SetMetaFault(func(op string) error {
					if op == point {
						hit = true
						return fault()
					}
					return nil
				})
			}
			resp := &recordingResponder{}
			issueSurfaceLandCommand(t, f, 1, "land #77 0,0", resp)
			f.store.SetMetaFault(nil)
			if !hit || f.state.Mode() != ModeHalted || strings.Contains(resp.text(), "landed on planet") ||
				f.store.CommandWriteUncertain() != (tc == "commit-error") {
				t.Fatalf("wrong outcome at %q, reached=%v mode=%v out=%q", tc, hit, f.state.Mode(), resp.text())
			}
			if tc == "commit-error" || tc == "after-commit" || tc == "failed install" {
				landExpected(t, f, before, 0, 0, want)
			}
			if tc == "after-commit" {
				assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			} else if tc != "failed install" && actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
				t.Fatal("installed unconfirmed actor state")
			}
			if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatal("partial, stale or unrelated landing write")
			}
			assertStationNoFlush(t, f, want)
		})
	}
}

func TestCR17SurfaceLandCrash(t *testing.T) {
	t.Parallel()
	for _, kind := range []model.ShipType{model.StypeShuttle, model.OtypeProbe} {
		t.Run(model.ShipNames[kind], func(t *testing.T) {
			checkSurfaceLandCrash(t, kind)
		})
	}
}

func checkSurfaceLandCrash(t *testing.T, kind model.ShipType) {
	t.Helper()
	for _, point := range []string{"before", "write:1", "write:2", "before-commit", "after-commit", "preinstall", "installed"} {
		t.Run(point, func(t *testing.T) {
			f := surfaceLandHullFixture(t, kind, 5, 0)
			if err := f.state.Stop(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal(err)
			}
			schedule, err := f.store.GetSchedule()
			if err != nil || schedule == nil {
				t.Fatal(schedule, err)
			}
			before, want := surfaceSaved(t, f), factoryBuildRecords(t, f)
			killConstructionAt(t, f, "surface-land."+point, schedule.SavedAt)
			switch point {
			case "after-commit", "preinstall", "installed":
				landExpected(t, f, before, 0, 0, want)
			}
			if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatal("partial world on first cold open before actor repair")
			}
			f.open(t)
			if f.state.Mode() != ModeServing {
				t.Fatal(f.state.Mode())
			}
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			if point == "after-commit" {
				scheduledBuildTurnsAndRestart(t, f, func() {
					assertActorStoreAgreement(t, f.actorEnrollmentFixture)
					got := surfaceSaved(t, f)
					if got.star.AP[0] != 4 || !got.ship.Docked || got.ship.WhatOrbits != model.LevelPlan ||
						got.ship.StOrbits != f.star || got.ship.PNumOrbits != f.planet || got.planet.Ships != 77 ||
						f.state.Mode() != ModeServing {
						t.Fatalf("AP, location or mode changed after committed landing: AP=%d docked=%v", got.star.AP[0], got.ship.Docked)
					}
				})
				if out := f.command(t, "launch #77"); !strings.Contains(out, "launched from planet") || surfaceSaved(t, f).star.AP[0] != 3 {
					t.Fatal("committed landing did not support durable launch after restart", out)
				}
			}
		})
	}
}

func TestCR17SurfaceLandStoreScope(t *testing.T) {
	t.Parallel()
	f := surfaceLandFixture(t, 5, 1)
	before, want := surfaceSaved(t, f), factoryBuildRecords(t, f)
	race, err := f.store.GetRace(1)
	if err != nil {
		t.Fatal(err)
	}
	original := commandrules.SurfaceLand{
		Player: 1, Governor: 1, Selected: 77, Race: race, Star: before.star, Planet: before.planet,
		Orbit: []*model.Ship{before.ship}, Scope: model.Directory{Level: model.LevelPlan, StarNum: f.star, PlanetNum: f.planet},
	}
	for _, tc := range []struct {
		name string
		edit func(*commandrules.SurfaceLand, *model.Ship)
	}{
		{"unrecognized hull", func(_ *commandrules.SurfaceLand, sh *model.Ship) { sh.Type = model.StypeCargo }},
		{"damage", func(_ *commandrules.SurfaceLand, sh *model.Ship) { sh.Damage = 1 }},
		{"already landed", func(_ *commandrules.SurfaceLand, sh *model.Ship) { sh.Docked = true }},
		{"loaded hold", func(_ *commandrules.SurfaceLand, sh *model.Ship) { sh.Ships = 78 }},
		{"short fuel", func(_ *commandrules.SurfaceLand, sh *model.Ship) { sh.Fuel = 0 }},
		{"other scope", func(in *commandrules.SurfaceLand, _ *model.Ship) { in.Scope.Level = model.LevelStar }},
		{"wrong sector", func(in *commandrules.SurfaceLand, _ *model.Ship) { in.X = -1 }},
		{"live battery", func(in *commandrules.SurfaceLand, _ *model.Ship) {
			pl := *in.Planet
			pl.Info[1].Popn, pl.Info[1].Guns, pl.Info[1].Destruct = 1, 1, 1
			in.Planet = &pl
			in.Neighbors[1] = &model.Race{PlayerNum: 2, AtWar: 1}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, ship := original, *before.ship
			in.Orbit = []*model.Ship{&ship}
			tc.edit(&in, &ship)
			outcome, err := f.store.CommitSurfaceLand(in, f.cfg)
			var ce *db.CommandError
			if outcome != db.CommandNotCommitted || !errors.As(err, &ce) || ce.Code != db.CommandInvalid ||
				!reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatal("typed store writer failed to reject ineligible input", outcome, err)
			}
		})
	}
}
