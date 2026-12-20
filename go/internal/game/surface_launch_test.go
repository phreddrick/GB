package game

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func surfaceLaunchFixture(t *testing.T, explored, short, away bool, ap uint8) *factoryFixture {
	t.Helper()
	return surfaceLaunchHullFixture(t, model.StypeShuttle, explored, short, away, ap)
}

func surfaceLaunchHullFixture(t *testing.T, kind model.ShipType, explored, short, away bool, ap uint8) *factoryFixture {
	t.Helper()
	f := newFactoryBuildFixture(t, false)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		s := f.state
		sh, r := s.ships[77], s.races[0]
		old := *sh
		if away {
			// This uninhabited star and a crewless ship earn no AP on
			// update. No cap or random rounding can conceal a lost charge.
			oldPlanet := s.planets[f.star][f.planet]
			oldPlanet.Ships = old.NextShip
			if err := f.store.PutPlanet(oldPlanet); err != nil {
				t.Error(err)
			}
			f.star, f.planet = (f.star+1)%4, 0
		}
		st, pl := s.stars[f.star], s.planets[f.star][f.planet]
		s.getshipDefaults(sh, kind, r)
		sh.Number, sh.Owner, sh.Race = 77, 1, 1
		sh.Alive, sh.Active, sh.Docked, sh.Notified = true, true, true, true
		sh.WhatOrbits, sh.WhatDest = model.LevelPlan, model.LevelPlan
		sh.StOrbits, sh.DestStar, sh.PNumOrbits, sh.DestPNum = f.star, f.star, f.planet, f.planet
		sh.LandX, sh.LandY = old.LandX, old.LandY
		sh.NextShip, sh.Popn = old.NextShip, 2
		if away {
			sh.LandX, sh.LandY, sh.Popn, sh.NextShip = 0, 0, 0, pl.Ships
		}
		sh.XPos, sh.YPos = st.XPos+pl.XPos, st.YPos+pl.YPos
		sh.Fuel, sh.Mass = float64(sh.MaxFuel), 5
		if short {
			sh.Fuel = 0
		}
		pl.Ships, pl.Explored, st.AP[0] = 77, explored, ap
		s.dirs[0][0] = model.Directory{Level: model.LevelPlan, StarNum: f.star, PlanetNum: f.planet}
		for _, err := range []error{f.store.PutShip(sh), f.store.PutPlanet(pl), f.store.PutStar(st)} {
			if err != nil {
				t.Error(err)
			}
		}
	})
	return f
}

type surfaceSnapshot struct {
	ship   *model.Ship
	star   *model.Star
	planet *model.Planet
}

func surfaceSaved(t *testing.T, f *factoryFixture) surfaceSnapshot {
	t.Helper()
	sh, a := f.store.GetShip(f.factory)
	st, b := f.store.GetStar(f.star)
	pl, c := f.store.GetPlanet(f.star, f.planet)
	if a != nil || b != nil || c != nil || sh == nil || st == nil || pl == nil {
		t.Fatal("reading saved surface snapshot", a, b, c)
	}
	return surfaceSnapshot{sh, st, pl}
}

// Construct the expected records independently of PlanSurfaceLaunch.
// Random coordinates are the only sampled outcomes and must be in bounds.
func (before surfaceSnapshot) checkResult(t *testing.T, f *factoryFixture, short bool, records map[string]string) {
	t.Helper()
	got := surfaceSaved(t, f)
	sh, st, pl := *before.ship, *before.star, *before.planet
	st.AP[0]--
	if !short {
		grav := float64(pl.MaxX) * float64(pl.MaxY) * f.cfg.GravFactor
		fuel := grav * sh.Mass * f.cfg.LaunchGravMassFactor
		limit := f.cfg.DistToLand / 4
		if math.Abs(got.ship.XPos-(st.XPos+pl.XPos)) > limit || math.Abs(got.ship.YPos-(st.YPos+pl.YPos)) > limit {
			t.Error("launch coordinates outside existing Go bounds")
		}
		sh.XPos, sh.YPos = got.ship.XPos, got.ship.YPos
		sh.Fuel -= fuel
		sh.Mass -= fuel * f.cfg.MassFuel
		sh.Docked, sh.WhatDest, sh.Notified, pl.Explored = false, model.LevelUniv, false, true
	}
	if !reflect.DeepEqual(got, surfaceSnapshot{&sh, &st, &pl}) {
		t.Errorf("wrong ship, AP or exploration result: ship docked=%v fuel=%g mass=%g AP=%d explored=%v", got.ship.Docked, got.ship.Fuel, got.ship.Mass, got.star.AP[0], got.planet.Explored)
	}
	records[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(sh.Number))] = factoryBuildJSON(t, &sh)
	records[fmt.Sprintf("%x/%x", db.BucketStars, db.StarKey(st.Number))] = factoryBuildJSON(t, &st)
	records[fmt.Sprintf("%x/%x", db.BucketPlanets, db.PlanetKey(pl.StarNum, pl.PlanetNum))] = factoryBuildJSON(t, &pl)
}

type surfaceLaunchRegistry struct {
	fakeRegistry
	at func(int, int, string)
}

func (r *surfaceLaunchRegistry) Notify(p, g int, msg string) bool {
	r.at(p, g, msg)
	return r.fakeRegistry.Notify(p, g, msg)
}

func TestCR17SurfaceLaunchDispatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name             string
		kind             model.ShipType
		explored, short  bool
		issuer, assigned uint8
		spec             string
		writes           int
	}{
		{"new exploration", model.StypeShuttle, false, false, 0, 0, "#77", 3},
		{"known planet assigned governor", model.StypeShuttle, true, false, 1, 1, "77", 2},
		{"nonassigned governor", model.StypeShuttle, false, false, 1, 2, "#+77", 3},
		{"AP-only nonassigned governor", model.StypeShuttle, false, true, 1, 2, "#77", 1},
		{"Probe new exploration", model.OtypeProbe, false, false, 0, 0, "#77", 3},
		{"Probe exact fuel nonassigned governor", model.OtypeProbe, true, false, 1, 2, "77", 2},
		{"Probe AP-only", model.OtypeProbe, false, true, 1, 2, "#77", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := surfaceLaunchHullFixture(t, tc.kind, tc.explored, tc.short, false, 5)
			var actors surfaceSnapshot
			var events []string
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				actors = surfaceSnapshot{s.ships[77], s.stars[f.star], s.planets[f.star][f.planet]}
				actors.ship.Governor = tc.assigned
				// Witness exact issuing-governor routing and the absence of
				// any new current-directory or star assignment restriction.
				r := s.races[0]
				activateFixtureGovernor(r, int(tc.issuer))
				activateFixtureGovernor(r, int(tc.assigned))
				s.dirs[0][tc.issuer] = model.Directory{Level: model.LevelUniv}
				actors.star.Governor[0] = 2
				actors.planet.Info[1].NumSectsOwned = 1
				actors.star.Governor[1] = 3
				if tc.explored {
					// Keep a distinct predecessor and give the ship
					// exactly the computed fuel threshold.
					pred := &model.Ship{Number: 78, Owner: 1, WhatOrbits: model.LevelPlan, StOrbits: f.star, PNumOrbits: f.planet, NextShip: 77}
					s.ships[78], actors.planet.Ships = pred, 78
					actors.ship.Fuel = s.gravityOf(actors.planet) * actors.ship.Mass * s.cfg.LaunchGravMassFactor
					if err := f.store.PutShip(pred); err != nil {
						t.Error(err)
					}
				}
				for _, e := range []error{f.store.PutRace(r), f.store.PutShip(actors.ship), f.store.PutStar(actors.star), f.store.PutPlanet(actors.planet)} {
					if e != nil {
						t.Error(e)
					}
				}
			})
			before := surfaceSaved(t, f)
			records := factoryBuildRecords(t, f)
			check := func(msg string) {
				events = append(events, msg)
				before.checkResult(t, f, tc.short, maps.Clone(records))
				s := f.state
				if actors.ship != s.ships[77] || actors.star != s.stars[f.star] || actors.planet != s.planets[f.star][f.planet] ||
					!reflect.DeepEqual(surfaceSaved(t, f), actors) {
					t.Error("actor image or original identity missing at notice", msg)
				}
			}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				f.state.SetRegistry(&surfaceLaunchRegistry{at: func(p, g int, msg string) {
					if p != 2 || g != 3 {
						t.Errorf("observer delivered to %d/%d", p, g)
					}
					check(msg)
				}})
			})
			var writes int
			f.store.SetMetaFault(func(op string) error {
				if strings.HasPrefix(op, "surface-launch.write:") {
					writes++
				}
				return nil
			})
			resp := &probeLaunchResponder{at: check}
			if err := f.state.HandleCommand(ctxT(t, 10*time.Second), 1, int(tc.issuer), "launch "+tc.spec, resp); err != nil {
				t.Fatal(err)
			}
			grav := float64(before.planet.MaxX) * float64(before.planet.MaxY) * f.cfg.GravFactor
			fuel := grav * before.ship.Mass * f.cfg.LaunchGravMassFactor
			name := shipDisplayName(before.ship)
			star, planet := f.state.starName(int(f.star)), f.state.planetName(int(f.star), int(f.planet))
			want := []string{fmt.Sprintf("Planet /%s/%s has gravity field of %.2f\n", star, planet, grav)}
			if tc.short {
				want = append(want, fmt.Sprintf("%s does not have enough fuel! (%.1f)\n", name, fuel))
			} else {
				want = append(want, fmt.Sprintf("%s observed launching from planet /%s/%s.\n", name, star, planet),
					fmt.Sprintf("%s launched from planet, using %.1f fuel.\n", name, fuel))
			}
			if !reflect.DeepEqual(want, events) || writes != tc.writes || f.state.Mode() != ModeServing {
				t.Fatalf("events=%q, writes=%d, mode=%v", events, writes, f.state.Mode())
			}
			before.checkResult(t, f, tc.short, records)
			if !reflect.DeepEqual(records, factoryBuildRecords(t, f)) {
				t.Fatal("unexpected durable records")
			}
		})
	}
}

func TestCR17SurfaceLaunchRefusalOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		kind     model.ShipType
		overload bool
	}{
		{"Shuttle no AP", model.StypeShuttle, false},
		{"Shuttle overloaded", model.StypeShuttle, true},
		{"Probe no AP", model.OtypeProbe, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := surfaceLaunchHullFixture(t, tc.kind, false, true, false, 0)
			reg := &fakeRegistry{}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				sh, r := f.state.ships[77], f.state.races[0]
				sh.Governor = 2
				activateFixtureGovernor(r, 1)
				if tc.overload {
					sh.Resource = sh.MaxResource + 1
				}
				if err := f.store.PutShip(sh); err != nil {
					t.Error(err)
				}
				if err := f.store.PutRace(r); err != nil {
					t.Error(err)
				}
				f.state.SetRegistry(reg)
			})
			saved, actor := commandFixtureImage(t, f.actorEnrollmentFixture), actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			resp := &recordingResponder{}
			if err := f.state.HandleCommand(ctxT(t, 10*time.Second), 1, 1, "launch #77", resp); err != nil {
				t.Fatal(err)
			}
			if tc.overload {
				if resp.text() != "s77 is too overloaded to launch.\n" || reg.all() != "" {
					t.Fatal("overload must precede AP and fuel", resp.text(), reg.all())
				}
			} else if resp.text() != "" || reg.all() != "gov:1/1:You don't have 1 action points there.\n" {
				t.Fatal("insufficient AP must precede gravity/fuel and use caller's governor", resp.text(), reg.all())
			}
			if saved != commandFixtureImage(t, f.actorEnrollmentFixture) || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) || f.state.Mode() != ModeServing {
				t.Fatal("refusal changed actor/store or halted")
			}
		})
	}
}

func TestCR17SurfaceLaunchCrash(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		kind            model.ShipType
		explored, short bool
		stages          []string
	}{
		{"three records", model.StypeShuttle, false, false, []string{"before", "write:1", "write:2", "write:3", "before-commit", "after-commit", "preinstall", "installed"}},
		{"known planet", model.StypeShuttle, true, false, []string{"before", "write:1", "write:2", "after-commit"}},
		{"AP-only", model.StypeShuttle, false, true, []string{"before", "write:1", "before-commit", "after-commit", "preinstall"}},
		{"Probe three records", model.OtypeProbe, false, false, []string{"before", "write:1", "write:2", "write:3", "before-commit", "after-commit", "preinstall", "installed"}},
		{"Probe AP-only", model.OtypeProbe, false, true, []string{"write:1", "before-commit", "after-commit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, stage := range tc.stages {
				t.Run(stage, func(t *testing.T) {
					f := surfaceLaunchHullFixture(t, tc.kind, tc.explored, tc.short, true, 5)
					if err := f.state.Stop(ctxT(t, 10*time.Second)); err != nil {
						t.Fatal(err)
					}
					schedule, err := f.store.GetSchedule()
					if err != nil || schedule == nil {
						t.Fatal(schedule, err)
					}
					before, want := surfaceSaved(t, f), factoryBuildRecords(t, f)
					killConstructionAt(t, f, "surface-launch."+stage, schedule.SavedAt)
					switch stage {
					case "after-commit", "preinstall", "installed":
						before.checkResult(t, f, tc.short, want)
					}
					if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
						t.Fatal("partial result or unrelated records on first cold open")
					}
					f.open(t)
					if f.state.Mode() != ModeServing {
						t.Fatal(f.state.Mode())
					}
					assertActorStoreAgreement(t, f.actorEnrollmentFixture)
					if stage == "after-commit" {
						checkSurfaceTurns(t, f, tc.short)
					}
				})
			}
		})
	}
}

func checkSurfaceTurns(t *testing.T, f *factoryFixture, short bool) {
	t.Helper()
	check := func() {
		assertActorStoreAgreement(t, f.actorEnrollmentFixture)
		a := surfaceSaved(t, f)
		if a.star.AP[0] != 4 || a.ship.Docked != short || a.ship.WhatOrbits != model.LevelPlan ||
			a.ship.StOrbits != f.star || a.ship.PNumOrbits != f.planet || a.planet.Ships != 77 {
			t.Fatalf("turn/restart changed AP debit or orbit: AP=%d ship=%v planet head=%d", a.star.AP[0], a.ship.WhatOrbits, a.planet.Ships)
		}
	}
	scheduledBuildTurnsAndRestart(t, f, check)
	out := f.command(t, "launch #77")
	if short {
		if !strings.Contains(out, "does not have enough fuel!") || surfaceSaved(t, f).star.AP[0] != 3 {
			t.Fatal("a new attempt should charge exactly one AP", out)
		}
	} else if !strings.Contains(out, "is not landed or docked") || surfaceSaved(t, f).star.AP[0] != 4 {
		t.Fatal("successful launch replay should refuse without charging again", out)
	}
}

func TestCR17SurfaceLaunchLateOrUncertain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind  model.ShipType
		stage string
	}{
		{model.StypeShuttle, "late star"},
		{model.StypeShuttle, "late planet"},
		{model.StypeShuttle, "late sibling"},
		{model.StypeShuttle, "late race"},
		{model.StypeShuttle, "late competing root"},
		{model.StypeShuttle, "late unlinked child"},
		{model.StypeShuttle, "write:2"},
		{model.StypeShuttle, "commit-error"},
		{model.StypeShuttle, "after-commit"},
		{model.StypeShuttle, "failed install"},
		{model.StypeShuttle, "AP-only uncertainty"},
		{model.OtypeProbe, "late competing root"},
		{model.OtypeProbe, "write:2"},
		{model.OtypeProbe, "after-commit"},
		{model.OtypeProbe, "AP-only uncertainty"},
	} {
		t.Run(string(model.ShipLetters[tc.kind])+"/"+tc.stage, func(t *testing.T) {
			stage := tc.stage
			short := stage == "AP-only uncertainty"
			f := surfaceLaunchHullFixture(t, tc.kind, false, short, false, 5)
			before, want := surfaceSaved(t, f), factoryBuildRecords(t, f)
			actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			point := "surface-launch." + stage
			fault := func() error { return errors.New("injected failure") }
			late := strings.HasPrefix(stage, "late ")
			switch stage {
			case "late star":
				st := *before.star
				st.AP[0]++
				want[fmt.Sprintf("%x/%x", db.BucketStars, db.StarKey(f.star))] = factoryBuildJSON(t, &st)
				fault = func() error { return f.store.PutStar(&st) }
			case "late planet":
				pl := *before.planet
				pl.Explored = true
				want[fmt.Sprintf("%x/%x", db.BucketPlanets, db.PlanetKey(f.star, f.planet))] = factoryBuildJSON(t, &pl)
				fault = func() error { return f.store.PutPlanet(&pl) }
			case "late sibling":
				sh := landingShip(t, f, before.ship.NextShip)
				sh.Name += " late"
				want[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(sh.Number))] = factoryBuildJSON(t, sh)
				fault = func() error { return f.store.PutShip(sh) }
			case "late race":
				r, err := f.store.GetRace(1)
				if err != nil {
					t.Fatal(err)
				}
				r.Governor[0].Money++
				want[fmt.Sprintf("%x/%x", db.BucketRaces, db.RaceKey(1))] = factoryBuildJSON(t, r)
				fault = func() error { return f.store.PutRace(r) }
			case "late competing root":
				// None of the explicit preimages change. A new hold owns
				// the same selection, so only the in-transaction root check
				// catches this late conflict.
				sh := &model.Ship{Number: 199, Owner: 1, Ships: 77}
				want[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(sh.Number))] = factoryBuildJSON(t, sh)
				fault = func() error { return f.store.PutShip(sh) }
			case "late unlinked child":
				sh := &model.Ship{Number: 199, Owner: 1, Alive: true, Docked: true, Size: 1,
					WhatOrbits: model.LevelShip, WhatDest: model.LevelShip, DestShipNo: 77}
				want[fmt.Sprintf("%x/%x", db.BucketShips, db.ShipKey(sh.Number))] = factoryBuildJSON(t, sh)
				fault = func() error { return f.store.PutShip(sh) }
			case "AP-only uncertainty":
				point = "surface-launch.commit-error"
			}
			if late {
				point = "surface-launch.before"
			}
			hit := false
			if stage == "failed install" {
				onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
					f.state.testHooks.beforeCommandInstall = func() {
						hit = true
						f.state.dirs[0][0].ShipNo = 77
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
			out := f.command(t, "launch #77")
			f.store.SetMetaFault(nil)
			uncertain := stage == "commit-error" || short
			if !hit || f.state.Mode() != ModeHalted || strings.Contains(out, "launched from planet") ||
				strings.Contains(out, "does not have enough fuel") || f.store.CommandWriteUncertain() != uncertain {
				t.Fatal("wrong outcome", f.state.Mode(), hit, out)
			}
			switch {
			case stage == "after-commit":
				assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			case stage != "failed install":
				if actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
					t.Fatal("installed an unconfirmed result")
				}
			}
			if uncertain || stage == "after-commit" || stage == "failed install" {
				before.checkResult(t, f, short, want)
			}
			if !reflect.DeepEqual(factoryBuildRecords(t, f), want) {
				t.Fatal("launch wrote partial or unexpected records")
			}
			assertStationNoFlush(t, f, want)
		})
	}
}

func TestCR17SurfaceLaunchAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reply string
		mode        Mode
	}{
		{"pending star AP", "Launch deferred", ModeServing},
		{"pending saved orbit", "Launch deferred", ModeServing},
		{"actor cycle", "NOT_COMMITTED", ModeHalted},
		{"broken saved tail", "NOT_COMMITTED", ModeHalted},
		{"saved competing hold", "NOT_COMMITTED", ModeHalted},
		{"saved competing root at predecessor", "NOT_COMMITTED", ModeHalted},
		{"moved row in wrong root", "NOT_COMMITTED", ModeHalted},
		{"invalid landing coordinates", "NOT_COMMITTED", ModeHalted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := surfaceLaunchFixture(t, false, false, false, 5)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				sh, st, pl := s.ships[77], s.stars[f.star], s.planets[f.star][f.planet]
				var err error
				switch tc.name {
				case "pending star AP":
					st.AP[0]++
				case "pending saved orbit", "moved row in wrong root":
					// Storage has an independently linked later orbit. Leave
					// the actor's earlier surface path intact.
					savedShip, savedStar, savedPlanet := *sh, *st, *pl
					savedPlanet.Ships = savedShip.NextShip
					savedShip.WhatOrbits, savedShip.Docked = model.LevelStar, false
					savedShip.NextShip, savedStar.Ships = savedStar.Ships, 77
					if tc.name == "moved row in wrong root" {
						savedShip.StOrbits = (f.star + 1) % 4
					}
					for _, e := range []error{f.store.PutShip(&savedShip), f.store.PutPlanet(&savedPlanet), f.store.PutStar(&savedStar)} {
						if e != nil {
							t.Error(e)
						}
					}
				case "actor cycle":
					sh.NextShip = sh.Number
				case "broken saved tail":
					saved := landingShip(t, f, sh.NextShip)
					saved.NextShip = 199
					err = f.store.PutShip(saved)
				case "saved competing hold":
					err = f.store.PutShip(&model.Ship{Number: 199, Owner: 1, Ships: 77})
				case "saved competing root at predecessor":
					pred := &model.Ship{Number: 78, Owner: 1, WhatOrbits: model.LevelPlan, StOrbits: f.star, PNumOrbits: f.planet, NextShip: 77}
					s.ships[78], pl.Ships = pred, 78
					for _, e := range []error{f.store.PutShip(pred), f.store.PutPlanet(pl)} {
						if e != nil {
							t.Error(e)
						}
					}
					saved := *st
					saved.Ships = 78
					err = f.store.PutStar(&saved)
				case "invalid landing coordinates":
					sh.LandX = pl.MaxX
				}
				if err != nil {
					t.Error(err)
				}
			})
			expectSurfaceLaunchNoWrite(t, f, tc.reply, tc.mode)
		})
	}
}

func TestCR17LandedProbeLaunchHistoricalAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		predecessor bool
		corrupt     bool
	}{
		{name: "detached Probe with actor-only damage and notification"},
		{name: "saved predecessor skips the linked Probe", predecessor: true},
		{name: "malformed saved predecessor", predecessor: true, corrupt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := surfaceLaunchHullFixture(t, model.OtypeProbe, false, false, true, 5)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				sh := f.state.ships[77]
				pl := f.state.planets[f.star][f.planet]
				if tc.predecessor {
					// Both views have the same valid head. Only the saved
					// predecessor omits the selected Probe.
					pred := *sh
					pred.Number, pred.NextShip = 78, sh.Number
					f.state.ships[pred.Number], pl.Ships = &pred, pred.Number
					saved := pred
					saved.NextShip = sh.NextShip
					if tc.corrupt {
						saved.NextShip = saved.Number
					}
					if err := f.store.PutShip(&saved); err != nil {
						t.Error(err)
					}
				} else {
					// Both lists omit the Probe, but its complete saved
					// suffix is intact and actor-only fields have drifted.
					pl.Ships = sh.NextShip
					sh.Damage++
					sh.Notified = false
				}
				if err := f.store.PutPlanet(pl); err != nil {
					t.Error(err)
				}
			})
			if tc.corrupt {
				expectSurfaceLaunchNoWrite(t, f, "NOT_COMMITTED", ModeHalted)
				return
			}
			expectSurfaceLaunchNoWrite(t, f, "Launch deferred: surface records are unsettled; retry after the next persisted turn.\n", ModeServing)

			waitTransferSegment(t, f.actorEnrollmentFixture)
			reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
			before, want := surfaceSaved(t, f), factoryBuildRecords(t, f)
			if !before.ship.Docked || before.star.AP[0] != 5 {
				t.Fatal("segment must settle the list without launching or spending AP")
			}
			if out := f.command(t, "launch #77"); !strings.Contains(out, ":77 launched from planet") || f.state.Mode() != ModeServing {
				t.Fatal("launch should succeed after the persisted segment and reopen", out)
			}
			before.checkResult(t, f, false, want)
			reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
			if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
				t.Fatal("cold reopen did not preserve the complete checked launch")
			}
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
		})
	}
}

func expectSurfaceLaunchNoWrite(t *testing.T, f *factoryFixture, reply string, mode Mode) {
	t.Helper()
	actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
	before := factoryBuildRecords(t, f)
	raw := commandFixtureImage(t, f.actorEnrollmentFixture)
	f.store.SetMetaFault(func(op string) error {
		if strings.HasPrefix(op, "surface-launch.") {
			t.Error("read-only admission entered the writer", op)
		}
		return nil
	})
	out := f.command(t, "launch #77")
	f.store.SetMetaFault(nil)
	if !strings.Contains(out, reply) || strings.Contains(out, "launched from planet") ||
		f.state.Mode() != mode || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) ||
		raw != commandFixtureImage(t, f.actorEnrollmentFixture) || !reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
		t.Fatalf("wanted %s in %v without writes; got %q in %v", reply, mode, out, f.state.Mode())
	}
	if mode == ModeHalted {
		assertStationNoFlush(t, f, before)
	}
}

func TestCR17SurfaceLaunchAfterLegacyLanding(t *testing.T) {
	t.Parallel()
	f := surfaceLaunchFixture(t, false, false, true, 5)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		sh := f.state.ships[77]
		sh.Docked, sh.WhatDest = false, model.LevelUniv
		if err := f.store.PutShip(sh); err != nil {
			t.Error(err)
		}
	})
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
	orbiting := surfaceSaved(t, f)
	if orbiting.ship.Docked || orbiting.ship.WhatOrbits != model.LevelPlan || orbiting.planet.Ships != 77 || orbiting.star.AP[0] != 5 {
		t.Fatal("fixture must start settled in planet orbit with five AP")
	}
	// Bare numeric selection still reaches the real legacy surface writer.
	if out := f.command(t, "land 77 0,0"); !strings.Contains(out, "s77 landed on planet.") {
		t.Fatal("legacy land did not complete", out)
	}
	landed := surfaceSaved(t, f)
	if !landed.ship.Docked || landed.ship.Fuel >= orbiting.ship.Fuel || landed.planet.Ships != 77 ||
		!reflect.DeepEqual(landed.star, orbiting.star) {
		t.Fatal("legacy land must save the landed ship while leaving the saved star unchanged")
	}
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		wantStar := *landed.star
		wantStar.AP[0] = 4
		if !reflect.DeepEqual(f.state.stars[f.star], &wantStar) ||
			!reflect.DeepEqual(f.state.ships[77], landed.ship) ||
			!reflect.DeepEqual(f.state.planets[f.star][f.planet], landed.planet) {
			t.Error("the landing AP debit must be the only actor/store difference at the launch site")
		}
	})
	expectSurfaceLaunchNoWrite(t, f, "Launch deferred: surface records are unsettled; retry after the next persisted turn.\n", ModeServing)

	before := f.state.Status()
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		when := f.state.sched.nextSegment.Add(time.Nanosecond)
		f.state.now = func() time.Time { return when }
	})
	deadline := time.Now().Add(10 * time.Second)
	for f.state.Status().NumSegments == before.NumSegments || f.state.Mode() != ModeServing {
		if time.Now().After(deadline) {
			t.Fatal("scheduled segment did not settle the landing", f.state.Status())
		}
		time.Sleep(time.Millisecond)
	}
	schedule, err := f.store.GetSchedule()
	if err != nil || schedule == nil || schedule.NumSegments != before.NumSegments+1 || schedule.NumUpdates != before.NumUpdates {
		t.Fatal("expected exactly one persisted movement segment", schedule, err)
	}
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
	settled, want := surfaceSaved(t, f), factoryBuildRecords(t, f)
	if !settled.ship.Docked || settled.planet.Ships != 77 || settled.star.AP[0] != 4 {
		t.Fatal("the persisted segment must settle just the landing debit before retry")
	}
	if out := f.command(t, "launch #77"); !strings.Contains(out, "s77 launched from planet") || f.state.Mode() != ModeServing {
		t.Fatal("launch should succeed after the landing debit settles", out)
	}
	settled.checkResult(t, f, false, want)
	assertActorStoreAgreement(t, f.actorEnrollmentFixture)
	if got := surfaceSaved(t, f).star.AP[0]; got != 3 || !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
		t.Fatal("successful retry must spend exactly one launch AP without unrelated writes", got)
	}
}

func TestCR17SurfaceLaunchLegacyLocation(t *testing.T) {
	t.Parallel()
	t.Run("detached exterior landing then turn repair", func(t *testing.T) {
		f := surfaceLaunchFixture(t, false, false, true, 5)
		// Seed an exterior row from a legacy split save with its intact
		// NextShip suffix. The original surface landing still runs for real.
		onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
			sh, pl := f.state.ships[77], f.state.planets[f.star][f.planet]
			sh.Docked = false
			pl.Ships = sh.NextShip
			for _, e := range []error{f.store.PutShip(sh), f.store.PutPlanet(pl)} {
				if e != nil {
					t.Error(e)
				}
			}
		})
		if out := f.command(t, "land 77 0,0"); !strings.Contains(out, "landed on planet.") {
			t.Fatal(out)
		}
		expectSurfaceLaunchNoWrite(t, f, "Launch deferred", ModeServing)
		scheduledBuildTurnsAndRestart(t, f, func() {
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			if saved := surfaceSaved(t, f); !saved.ship.Docked || saved.planet.Ships != 77 {
				t.Fatal("turn did not restore the landed ship's chain", saved.planet.Ships)
			}
		})
		saved, want := surfaceSaved(t, f), factoryBuildRecords(t, f)
		if out := f.command(t, "launch #77"); !strings.Contains(out, "launched from planet") {
			t.Fatal(out)
		}
		saved.checkResult(t, f, false, want)
		if !reflect.DeepEqual(want, factoryBuildRecords(t, f)) {
			t.Fatal("repair retry changed unexpected state")
		}
	})
	t.Run("cold reopen between legacy child and parent saves", func(t *testing.T) {
		f := surfaceLaunchFixture(t, false, false, false, 5)
		hit := false
		onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
			s := f.state
			parent, pl := s.ships[77], s.planets[f.star][f.planet]
			child := &model.Ship{Number: 78, Type: model.StypePod, Owner: 1, Alive: true, Active: true, Docked: true, Size: 1,
				WhatOrbits: model.LevelPlan, WhatDest: model.LevelPlan, StOrbits: f.star, PNumOrbits: f.planet,
				LandX: parent.LandX, LandY: parent.LandY, Mass: 1, NextShip: 77}
			s.ships[78], pl.Ships = child, 78
			for _, e := range []error{f.store.PutShip(child), f.store.PutPlanet(pl)} {
				if e != nil {
					t.Error(e)
				}
			}
			// Let the actual legacy land save its selected child. The same
			// boundary can be interrupted before it saves the parent.
			s.testHooks.afterLegacyShipWrite = func(id uint32) {
				if id == 78 {
					hit = true
					f.store.SetWriteFence(true)
				}
			}
		})
		if out := f.command(t, "land #78 #77"); !hit || !strings.Contains(out, "loaded onto") {
			t.Fatal("legacy split did not occur", out)
		}
		f.store.SetWriteFence(false)
		onEnrollmentActor(t, f.actorEnrollmentFixture, func() { f.state.halt("simulated stop before a flush", "") })
		if err := f.state.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
			t.Fatal(err)
		}
		if err := f.store.Close(); err != nil {
			t.Fatal(err)
		}
		store, err := db.Open(f.path)
		if err != nil {
			t.Fatal(err)
		}
		f.store = store
		parent, child := landingShip(t, f, 77), landingShip(t, f, 78)
		if parent.Ships != 0 || parent.Hanger != 0 || child.WhatOrbits != model.LevelShip || child.DestShipNo != 77 {
			t.Fatal("missing saved child / unsaved parent split")
		}
		f.open(t)
		expectSurfaceLaunchNoWrite(t, f, "Launch deferred", ModeServing)
	})
	t.Run("historical landed fields in a hold", func(t *testing.T) {
		f := surfaceLaunchFixture(t, false, false, false, 5)
		onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
			// The old landed-to-hold producer left surface orbit/destination
			// fields in the child. Use the actual hold insertion accounting,
			// then retain just those historical fields.
			addSurfaceFixtureHolder(t, f)
			sh, parent := f.state.ships[77], f.state.ships[78]
			sh.WhatOrbits, sh.WhatDest = model.LevelPlan, model.LevelPlan
			for _, e := range []error{f.store.PutShip(sh), f.store.PutShip(parent)} {
				if e != nil {
					t.Error(e)
				}
			}
		})
		expectSurfaceLaunchNoWrite(t, f, "Launch deferred", ModeServing)
	})
}

func addSurfaceFixtureHolder(t *testing.T, f *factoryFixture) {
	t.Helper()
	s := f.state
	sh, pl := s.ships[77], s.planets[f.star][f.planet]
	parent := &model.Ship{}
	s.getshipDefaults(parent, model.StypeCarrier, s.races[0])
	parent.Number, parent.Owner, parent.Alive, parent.Active = 78, 1, true, true
	parent.Docked, parent.WhatOrbits, parent.WhatDest = true, model.LevelPlan, model.LevelPlan
	parent.StOrbits, parent.PNumOrbits, parent.DestStar, parent.DestPNum = f.star, f.planet, f.star, f.planet
	parent.XPos, parent.YPos, parent.LandX, parent.LandY = sh.XPos, sh.YPos, sh.LandX, sh.LandY
	parent.NextShip, pl.Ships = sh.NextShip, parent.Number
	s.ships[78] = parent
	s.insertShipInShip(sh, parent)
	parent.Mass += sh.Mass
	for _, e := range []error{f.store.PutPlanet(pl), f.store.PutShip(sh), f.store.PutShip(parent)} {
		if e != nil {
			t.Error(e)
		}
	}
}

func TestCR17SurfaceLaunchExistingRoutes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, command, reply string }{
		{"type selector", "launch s", "launched from planet"},
		{"extra argument", "launch #77 ignored", "launched from planet"},
		{"other hull", "launch #77", "launched from planet"},
		{"occupied surface shuttle", "launch #77", "launched from planet"},
		{"God", "launch #77", "launched from planet"},
		{"held shuttle", "launch #77", "Landed on"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := surfaceLaunchFixture(t, false, false, false, 5)
			var legacy bool
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				s := f.state
				s.testHooks.afterLegacyShipWrite = func(n uint32) { legacy = legacy || n == 77 }
				sh, r := s.ships[77], s.races[0]
				switch tc.name {
				case "other hull":
					sh.Type = model.StypeCargo
				case "occupied surface shuttle":
					child := &model.Ship{Number: 78, Owner: 1, Alive: true, Active: true, Size: 1, Docked: true}
					s.insertShipInShip(child, sh)
					s.ships[78] = child
					if err := f.store.PutShip(child); err != nil {
						t.Error(err)
					}
				case "God":
					r.God = true
					if err := f.store.PutRace(r); err != nil {
						t.Error(err)
					}
				case "held shuttle":
					addSurfaceFixtureHolder(t, f)
				}
				if err := f.store.PutShip(sh); err != nil {
					t.Error(err)
				}
			})
			f.store.SetMetaFault(func(op string) error {
				if strings.HasPrefix(op, "surface-launch.") {
					t.Error("out-of-scope command entered the surface writer", tc.name, op)
				}
				return nil
			})
			if out := f.command(t, tc.command); !strings.Contains(out, tc.reply) || !legacy || f.state.Mode() != ModeServing {
				t.Fatal("legacy route did not run as before", tc.command, out, f.state.Mode())
			}
			if surfaceSaved(t, f).star.AP[0] != 5 {
				t.Fatal("existing route began saving a durable AP debit")
			}
			if tc.name == "held shuttle" {
				// The real hold launch places the Shuttle on a valid surface.
				// A second explicit launch now uses the checked writer.
				f.store.SetMetaFault(nil)
				if out := f.command(t, "launch #77"); !strings.Contains(out, "launched from planet") || surfaceSaved(t, f).star.AP[0] != 4 {
					t.Fatal("surface launch after legacy hold launch", out, f.state.Mode())
				}
			}
		})
	}
}

func TestCR17SurfaceLaunchForeignSelector(t *testing.T) {
	t.Parallel()
	for _, kind := range []model.ShipType{model.StypeShuttle, model.OtypeProbe} {
		t.Run(string(model.ShipLetters[kind]), func(t *testing.T) {
			f := surfaceLaunchHullFixture(t, kind, false, false, false, 5)
			other := fixtureRace(t, 2, "Foreign", "fixture-password")
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				f.state.races[1] = other
				if err := f.store.PutRace(other); err != nil {
					t.Error(err)
				}
			})
			before := commandFixtureImage(t, f.actorEnrollmentFixture)
			r := &recordingResponder{}
			if err := f.state.HandleCommand(ctxT(t, 10*time.Second), 2, 0, "launch #77", r); err != nil || r.text() != "" {
				t.Fatal("foreign numeric launch changed dispatch", err, r.text())
			}
			if before != commandFixtureImage(t, f.actorEnrollmentFixture) || f.state.Mode() != ModeServing {
				t.Fatal("foreign numeric launch changed durable state or halted")
			}
		})
	}
}
