package game

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

const interceptCommand = "deploy 0,0 6 1"

// The original C oracle returns two near-one rounding fractions and a
// casualty integer of 1 from int_rand(0,4).
func cProbeAssaultDraw(d commandrules.AssaultDraw) (commandrules.AssaultDraw, error) {
	if d.Kind == "round" {
		d.Fraction = 2147483647.0 / 2147483648.0
	} else {
		d.Integer = 1
	}
	return d, nil
}

func newAFVAssaultFixture(t *testing.T, armed bool) *factoryFixture {
	t.Helper()
	f := newGroundAssaultFixture(t, true)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		a := f.state.races[0]
		a.Tech = 6000
		sh := f.state.ships[f.factory]
		sh.Type, sh.Owner, sh.Race = model.OtypeAFV, 2, 2
		sh.LandX, sh.LandY, sh.Tech, sh.Armor, sh.Popn = 1, 0, 4000, 1, 1
		sh.WhatDest, sh.WhatOrbits, sh.Docked, sh.Active = model.LevelPlan, model.LevelPlan, true, true
		sh.DestStar, sh.DestPNum = f.star, f.planet
		sh.Primary, sh.Guns, sh.Retaliate = 2, model.GunPrimary, 2
		sh.Destruct, sh.Mass = 0, 300
		if armed {
			sh.Destruct = 2
			f.state.assaultRandom = cProbeAssaultDraw
		}
		if e := f.store.PutShip(sh); e != nil {
			t.Error(e)
		}
		if e := f.store.PutRace(a); e != nil {
			t.Error(e)
		}
	})
	return f
}

func afvPrepared(t *testing.T, f *factoryFixture) db.GroundAssault {
	t.Helper()
	var want db.GroundAssault
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		_, in, refusal, err := f.state.groundAssaultStage(1, 0, commandrules.AssaultRequest{
			Direction: '6', Quantity: 1, Military: true, MoveFactor: f.state.cfg.MoveFactor,
		})
		if err != nil || refusal != "" {
			t.Errorf("AFV staging failed: %q %v", refusal, err)
		}
		want = in
	})
	return want
}

func assertAFVInterception(t *testing.T, f *factoryFixture) {
	t.Helper()
	sh, err := f.store.GetShip(f.factory)
	if err != nil || sh == nil || sh.Destruct != 1 || math.Abs(sh.Mass-299.85) > 1e-9 {
		t.Fatalf("incorrect AFV debit: %+v %v", sh, err)
	}
	p, err := f.store.GetPlanet(f.star, f.planet)
	if err != nil || p.Sectors[0].Troops != 999 || p.Sectors[0].Owner != 1 ||
		p.Sectors[1].Owner != 2 || p.Sectors[1].Popn != 1 || p.Sectors[1].Troops != 0 ||
		p.Troops != 999 || p.Info[0].Troops != 999 || p.Popn != 1 ||
		p.Info[0].NumSectsOwned != 1 || p.Info[1].NumSectsOwned != 1 {
		t.Fatalf("incorrect casualty, ownership or aggregate result: %+v %v", p, err)
	}
	st, err := f.store.GetStar(f.star)
	if err != nil || st.AP[0] != 100 {
		t.Fatal("interception charged AP", err)
	}
}

// Separate real actor preparation and dispatch can straddle a second under
// -race. Compare every raw row against complete proposals within that bounded
// timestamp window. The subprocess test uses a fixed clock for exact bytes.
func checkLiveAFVRecords(t *testing.T, f *factoryFixture, before map[string]string, want db.GroundAssault) map[string]string {
	t.Helper()
	observed := assaultRecords(t, f)
	end := time.Now().UTC().Truncate(time.Second)
	for at := want.At.UTC().Truncate(time.Second); !at.After(end); at = at.Add(time.Second) {
		want.At = at
		if reflect.DeepEqual(observed, assaultExpectedRecords(t, before, want)) {
			return observed
		}
	}
	t.Fatal("interception changed unrelated durable data or lacked one of its effects")
	return nil
}

func TestGroundAssaultAFVInterception(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"armed", "unarmed"} {
		t.Run(name, func(t *testing.T) {
			armed := name == "armed"
			f := newAFVAssaultFixture(t, armed)
			before := assaultRecords(t, f)
			if !armed {
				out := f.command(t, interceptCommand)
				st, e := f.store.GetStar(f.star)
				p, pe := f.store.GetPlanet(f.star, f.planet)
				if !strings.Contains(out, "VICTORY!") || e != nil || pe != nil || st.AP[0] != 98 ||
					p.Sectors[0].Troops != 999 || p.Sectors[1].Owner != 1 || p.Sectors[1].Troops != 1 {
					t.Fatalf("unarmed normal capture changed: %q %v %v", out, e, pe)
				}
				after := assaultRecords(t, f)
				for k, v := range before {
					if strings.HasPrefix(k, fmt.Sprintf("%x/", db.BucketShips)) && after[k] != v {
						t.Fatal("unarmed capture changed a ship")
					}
				}
				return
			}
			want := afvPrepared(t, f)
			c := want.Proposed
			if c.Outcome != commandrules.AssaultIntercepted || c.AttackStrength != 480 || c.DefenseStrength != 120 ||
				c.InterceptGuns != 2 || c.APCost != 0 || c.AttackerLoss != 1 ||
				!reflect.DeepEqual(want.Draws, []commandrules.AssaultDraw{
					{Kind: "round", Fraction: 2147483647.0 / 2147483648.0},
					{Kind: "round", Fraction: 2147483647.0 / 2147483648.0},
					{Kind: "integer", Bound: 4, Integer: 1},
				}) {
				t.Fatalf("diverged from the executed C shot: %v %v", c, want.Draws)
			}

			var original *model.Ship
			draws, installed := 0, false
			var writes []string
			resp := &recordingResponder{}
			f.store.SetMetaFault(func(op string) error {
				if strings.HasPrefix(op, "assault.write:") {
					writes = append(writes, op)
				}
				return nil
			})
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				original = f.state.ships[f.factory]
				f.state.assaultRandom = func(d commandrules.AssaultDraw) (commandrules.AssaultDraw, error) {
					draws++
					return cProbeAssaultDraw(d)
				}
				f.state.testHooks = &testHooks{
					beforeCommandInstall: func() {
						diskShip, shipErr := f.store.GetShip(f.factory)
						diskPlanet, planetErr := f.store.GetPlanet(f.star, f.planet)
						if shipErr != nil || planetErr != nil || diskShip.Destruct != 1 || diskPlanet.Sectors[0].Troops != 999 {
							t.Error("durable state was incomplete before actor install")
						}
						if resp.text() != "" || original.Destruct != 2 || f.state.planets[f.star][f.planet].Sectors[0].Troops != 1000 {
							t.Error("uninstalled result escaped to actor memory or response")
						}
					},
					afterCommandInstall: func() {
						installed = f.state.ships[f.factory] == original && original.Destruct == 1 &&
							f.state.planets[f.star][f.planet].Sectors[0].Troops == 999 && resp.text() == ""
					},
				}
			})
			if err := f.state.HandleCommand(ctxT(t, 10*time.Second), 1, 0, interceptCommand, resp); err != nil {
				t.Fatal(err)
			}
			f.store.SetMetaFault(nil)
			if !reflect.DeepEqual(writes, []string{"assault.write:1", "assault.write:2"}) {
				t.Fatalf("wanted only planet and AFV writes, got %v", writes)
			}
			if !installed || draws != 3 || !strings.Contains(resp.text(), "0 civ/1 mil killed. Attack aborted. AP: 0.") ||
				strings.Contains(resp.text(), "VICTORY") || f.state.Mode() != ModeServing {
				t.Fatalf("bad response or publication: %q draws=%d installed=%t mode=%s", resp.text(), draws, installed, f.state.Mode())
			}
			assertAssaultActorAndEffects(t, f, want)
			assertAFVInterception(t, f)
			checkLiveAFVRecords(t, f, before, want)
		})
	}
}

func TestGroundAssaultAFVRefusals(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ap", "partial", "civilian", "inactive", "authority", "multistep", "empty-origin", "aliased-root", "third-party", "second-afv"} {
		t.Run(name, func(t *testing.T) {
			f := newAFVAssaultFixture(t, true)
			command := interceptCommand
			draws := 0
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				st, planet := f.state.stars[f.star], f.state.planets[f.star][f.planet]
				sh := f.state.ships[f.factory]
				switch name {
				case "ap":
					st.AP[0] = 1
				case "partial":
					command = "deploy 0,0 6 2"
				case "civilian":
					command = "move 0,0 6 1"
					planet.Sectors[0].Popn = 1
					populationTotals(planet)
				case "inactive":
					sh.Active = false
				case "authority":
					sh.Governor = 1
					f.state.races[1].Governor[1].Active = false
				case "multistep":
					command = "deploy 0,0 66 1"
				case "empty-origin":
					planet.Sectors[0].Troops = 1
					populationTotals(planet)
				case "aliased-root":
					st.Ships = sh.Number
				case "third-party":
					race := *f.state.races[1]
					race.PlayerNum = 3
					f.state.races[2] = &race
					sh.Owner, sh.Race = 3, 3
					if err := f.store.PutRace(&race); err != nil {
						t.Error(err)
					}
				case "second-afv":
					other := *sh
					other.Number, other.NextShip = sh.NextShip, f.state.ships[sh.NextShip].NextShip
					*f.state.ships[other.Number] = other
					if err := f.store.PutShip(&other); err != nil {
						t.Error(err)
					}
				}
				for _, e := range []error{f.store.PutStar(st), f.store.PutPlanet(planet), f.store.PutShip(sh), f.store.PutRace(f.state.races[1])} {
					if e != nil {
						t.Error(e)
					}
				}
				f.state.assaultRandom = func(d commandrules.AssaultDraw) (commandrules.AssaultDraw, error) {
					draws++
					return cProbeAssaultDraw(d)
				}
			})
			before := assaultRecords(t, f)
			actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			out := f.command(t, command)
			mode, wantDraws, marker := ModeServing, 0, "deferred"
			switch name {
			case "ap":
				marker = "insufficient AP"
			case "partial":
				wantDraws = 3
			case "aliased-root":
				mode, marker = ModeHalted, "inconsistent world"
			}
			if f.state.Mode() != mode || draws != wantDraws || !strings.Contains(out, marker) ||
				!reflect.DeepEqual(before, assaultRecords(t, f)) || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
				t.Fatalf("refusal changed state or used wrong path: %q mode=%s draws=%d", out, f.state.Mode(), draws)
			}
		})
	}
}

func TestGroundAssaultAFVAtomicFailure(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"assault.write:2", "assault.telegram", "assault.commit-error", "late-ship", "late-root", "late-ap"} {
		t.Run(stage, func(t *testing.T) {
			f := newAFVAssaultFixture(t, true)
			want := afvPrepared(t, f)
			before := assaultRecords(t, f)
			actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			resp := &recordingResponder{}
			var reached bool
			f.store.SetMetaFault(func(op string) error {
				switch {
				case op == stage:
					reached = true
					if resp.text() != "" {
						t.Error("precommit effect leaked")
					}
					return errors.New("private AFV assault injection")
				case op == "assault.before" && stage == "late-ship":
					reached = true
					newer := *want.Input.Ships[0]
					newer.Resource++
					if e := f.store.PutShip(&newer); e != nil {
						t.Error(e)
					}
					assaultExpectedRecord(t, before, db.BucketShips, db.ShipKey(newer.Number), &newer)
				case op == "assault.before" && stage == "late-ap":
					reached = true
					newer := *want.Input.Star
					newer.AP[0]--
					if e := f.store.PutStar(&newer); e != nil {
						t.Error(e)
					}
					assaultExpectedRecord(t, before, db.BucketStars, db.StarKey(newer.Number), &newer)
				case op == "assault.before" && stage == "late-root":
					reached = true
					// The competing root is outside the assault's direct star
					// and planet witnesses. Only the reverse membership check
					// in the write transaction can catch it.
					other, e := f.store.GetStar(f.star + 1)
					if e != nil || other == nil {
						t.Error("late alias fixture", e)
						return e
					}
					other.Ships = want.Proposed.Interceptor.Number
					if e = f.store.PutStar(other); e != nil {
						t.Error(e)
					}
					assaultExpectedRecord(t, before, db.BucketStars, db.StarKey(other.Number), other)
				}
				return nil
			})
			if e := f.state.HandleCommand(ctxT(t, 10*time.Second), 1, 0, interceptCommand, resp); e != nil {
				t.Fatal(e)
			}
			f.store.SetMetaFault(nil)
			if !reached || f.state.Mode() != ModeHalted || strings.Contains(resp.text(), "Attack aborted") ||
				actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
				t.Fatalf("failed AFV assault escaped recovery: %s %q", f.state.Mode(), resp.text())
			}
			uncertain := stage == "assault.commit-error"
			if f.store.CommandWriteUncertain() != uncertain || strings.Contains(resp.text(), "UNCERTAIN") != uncertain {
				t.Fatal("incorrect commit classification", resp.text())
			}
			if uncertain {
				before = checkLiveAFVRecords(t, f, before, want)
			}
			if e := f.state.Stop(ctxT(t, 10*time.Second)); !errors.Is(e, ErrHaltedNotFlushed) {
				t.Fatal("HALTED shutdown must refuse stale flush", e)
			}
			if !reflect.DeepEqual(assaultRecords(t, f), before) {
				t.Fatal("post-HALT shutdown changed the exact recovered image")
			}
		})
	}
}

func TestGroundAssaultAFVRealProcessCrash(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"assault.before", "assault.write:2", "assault.after-commit"} {
		t.Run(stage, func(t *testing.T) {
			f := newAFVAssaultFixture(t, true)
			want := afvPrepared(t, f)
			if err := f.state.Stop(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal(err)
			}
			sch, err := f.store.GetSchedule()
			if err != nil || sch == nil {
				t.Fatal("missing schedule", err)
			}
			want.At = sch.SavedAt
			before := assaultRecords(t, f)
			after := assaultExpectedRecords(t, before, want)
			if err = f.store.Close(); err != nil {
				t.Fatal(err)
			}
			killAssaultChild(t, f.path, stage, want.At, true, true)
			f.store, err = db.Open(f.path)
			if err != nil {
				t.Fatal(err)
			}
			committed := stage == "assault.after-commit"
			expected := before
			if committed {
				expected = after
				assertAFVInterception(t, f)
			}
			if !reflect.DeepEqual(assaultRecords(t, f), expected) {
				t.Fatal("first cold open has incomplete or unrelated durable effects")
			}
			f.open(t)
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			if !committed {
				return
			}
			for _, turn := range []string{"segment", "update", "restart"} {
				switch turn {
				case "segment":
					err = f.state.TriggerSegment(ctxT(t, 10*time.Second))
				case "update":
					err = f.state.TriggerUpdate(ctxT(t, 10*time.Second))
				default:
					f.restart(t)
				}
				if err != nil || f.state.Mode() != ModeServing {
					t.Fatal(turn, err, f.state.Mode())
				}
				assertActorStoreAgreement(t, f.actorEnrollmentFixture)
				p, err := f.store.GetPlanet(f.star, f.planet)
				if err != nil || p.Sectors[0].Troops != 999 || p.Sectors[1].Owner != 2 {
					t.Fatal(turn, "casualty or ownership did not survive", err)
				}
				saved, err := f.store.GetShip(f.factory)
				if err != nil || saved.Destruct != 1 {
					t.Fatal(turn, "AFV ammo debit did not survive", err)
				}
				assertPrivateAFVReport(t, f)
				assertAFVDefenderInbox(t, f, expected)
			}
		})
	}
}

func TestGroundAssaultAFVRejectsForgedProposal(t *testing.T) {
	t.Parallel()
	f := newAFVAssaultFixture(t, true)
	before := assaultRecords(t, f)
	for _, name := range []string{"ammo", "mass", "ap", "target", "troops"} {
		t.Run(name, func(t *testing.T) {
			in := afvPrepared(t, f)
			switch name {
			case "ammo":
				in.Proposed.Interceptor.Destruct--
			case "mass":
				in.Proposed.Interceptor.Mass = 300
			case "ap":
				in.Proposed.Star.AP[0]--
			case "target":
				in.Proposed.Planet.Sectors[1].Owner = 1
			case "troops":
				in.Proposed.Planet.Sectors[0].Troops--
			}
			outcome, err := f.store.CommitGroundAssault(in)
			var refusal *db.CommandError
			if outcome != db.CommandNotCommitted || !errors.As(err, &refusal) || refusal.Code != db.CommandInvalid ||
				!reflect.DeepEqual(assaultRecords(t, f), before) {
				t.Fatalf("forged modification %s was not rejected: %s %v", name, outcome, err)
			}
		})
	}
}
