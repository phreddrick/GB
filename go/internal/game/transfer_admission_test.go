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

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func waitTransferSegment(t *testing.T, f *actorEnrollmentFixture) {
	t.Helper()
	before := f.state.Status()
	onEnrollmentActor(t, f, func() {
		when := f.state.sched.nextSegment.Add(time.Nanosecond)
		f.state.now = func() time.Time { return when }
	})
	deadline := time.Now().Add(10 * time.Second)
	for f.state.Status().LastCommitSeq == before.LastCommitSeq {
		if time.Now().After(deadline) {
			t.Fatal("no persisted segment")
		}
		time.Sleep(time.Millisecond)
	}
	rec, e := f.store.GetCommitRecord()
	if e != nil || rec.Kind != db.CommitKindSegment || rec.CommitSeq != before.LastCommitSeq+1 {
		t.Fatal("wrong durable segment", rec, e)
	}
	assertActorStoreAgreement(t, f)
}

func transferDefers(t *testing.T, f *factoryFixture, command, kind string) {
	t.Helper()
	disk := factoryBuildRecords(t, f)
	actor := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
	reachedWriter := false
	f.store.SetMetaFault(func(op string) error {
		if op == "cargo.before" || op == "population.before" {
			reachedWriter = true
		}
		return nil
	})
	reply := f.command(t, command)
	f.store.SetMetaFault(nil)
	if reply != kind+" transfer deferred: ship or location records are unsettled; retry after the next persisted turn.\n" ||
		reachedWriter || f.state.Mode() != ModeServing || !reflect.DeepEqual(disk, factoryBuildRecords(t, f)) ||
		actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) {
		t.Fatalf("expected a write-free deferral, got %q", reply)
	}
}

func TestCargoTransferLegacyPreimageDeferral(t *testing.T) {
	for _, tc := range []struct {
		commodity string
		contained bool
		field     string
	}{
		{"r", false, "star AP"},
		{"x", false, "planet balance"},
		{"&", false, "ship mass"},
		{"r", true, "partner balance"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			f := newCargoFixture(t, tc.contained)
			// Model outstanding valid preimages directly, without a command or
			// timing dependency on a particular legacy writer.
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				switch tc.field {
				case "star AP":
					sh := f.state.ships[f.factory]
					sh.Type = model.OtypeFactory
					if err := f.store.PutShip(sh); err != nil {
						t.Fatal(err)
					}
					f.state.stars[f.star].AP[0] = 8
				case "planet balance":
					f.state.planets[f.star][f.planet].Info[0].Crystals++
				case "ship mass":
					f.state.ships[f.factory].Mass++
				case "partner balance":
					partner := f.state.ships[f.partner]
					// The baseline cargo fixture enlarges the hold without
					// changing the hull. Turn mass uses actual design size.
					size, err := strconv.ParseUint(strconv.Itoa(f.state.shipSize(partner)), 10, 16)
					if err != nil {
						t.Fatal("fixture design size is out of range", err)
					}
					partner.Size = uint16(size)
					partner.Mass = f.state.getMass(partner)
					if err := f.store.PutShip(partner); err != nil {
						t.Fatal(err)
					}
					partner.Resource++
					partner.Mass += f.cfg.MassResource
				}
			})
			cmd := fmt.Sprintf("load #%d %s", f.factory, tc.commodity)
			transferDefers(t, f.factoryFixture, cmd, "Cargo")
			waitTransferSegment(t, f.actorEnrollmentFixture)
			f.restart(t)
			repointTransferScope(t, f.factoryFixture)
			ap, err := f.store.GetStar(f.star)
			if err != nil {
				t.Fatal(err)
			}
			if reply := f.command(t, cmd); !strings.Contains(reply, "transferred.") || f.state.Mode() != ModeServing {
				t.Fatal("settled transfer failed", reply)
			}
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			after, err := f.store.GetStar(f.star)
			if err != nil || after.AP != ap.AP {
				t.Fatal("non-fuel transfer charged AP", err)
			}
		})
	}
}

func repointTransferScope(t *testing.T, f *factoryFixture) {
	t.Helper()
	var place string
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		place = fmt.Sprintf("/%s/%s", f.state.starName(int(f.star)), f.state.planetName(int(f.star), int(f.planet)))
	})
	f.command(t, "cs "+place)
}

func reopenTransferStoreUnflushed(t *testing.T, f *actorEnrollmentFixture) {
	t.Helper()
	onEnrollmentActor(t, f, func() { f.state.halt("fixture closes without a shutdown write", "") })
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
	f.open(t)
}

func TestPopulationTransferFactoryAfterColdOpen(t *testing.T) {
	for _, scenario := range []string{"healthy", "linked wreck", "omitted prepend"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFactoryBuildFixture(t, false)
			id := factoryBuildInput(t, f).Input.Number
			if reply := f.command(t, "build F 0,0"); reply != "" {
				t.Fatal(reply)
			}
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				sh := f.state.ships[id]
				p := f.state.planets[f.star][f.planet]
				if sh == nil || sh.Popn != 0 || p.Ships != id || sh.NextShip == 0 {
					t.Fatal("expected an uncrewed factory at a nonempty orbit head")
				}
				sector := p.SectorAt(int(sh.LandX), int(sh.LandY))
				sector.Owner, sector.Popn, sector.Troops = 1, 30, 2
				populationTotals(p)
				f.state.races[0].BirthRate = 0
				if err := f.store.PutRace(f.state.races[0]); err != nil {
					t.Fatal(err)
				}
				switch scenario {
				case "linked wreck":
					// Agreed dead sibling, still on the existing orbit list.
					peer := f.state.ships[sh.NextShip]
					peer.Alive = false
					peer.WhoKilled = int16(peer.Owner)
					if err := f.store.PutShip(peer); err != nil {
						t.Fatal(err)
					}
				case "omitted prepend":
					// Model the persisted cut between the legacy hull save
					// and the planet head save. Both views will reopen it.
					p.Ships = sh.NextShip
				}
				if err := f.store.PutPlanet(p); err != nil {
					t.Fatal(err)
				}
			})
			reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
			repointTransferScope(t, f)
			if reply := f.command(t, fmt.Sprintf("order #%d on", id)); !strings.Contains(reply, "This factory has no crew") {
				t.Fatal(reply)
			}
			cmd := fmt.Sprintf("load %d c", id)
			if scenario != "healthy" {
				transferDefers(t, f, cmd, "Population")
				waitTransferSegment(t, f.actorEnrollmentFixture)
			}
			sh, err := f.store.GetShip(id)
			if err != nil {
				t.Fatal(err)
			}
			pl, err := f.store.GetPlanet(f.star, f.planet)
			if err != nil {
				t.Fatal(err)
			}
			sector := pl.SectorAt(int(sh.LandX), int(sh.LandY))
			want := min(int(sh.MaxCrew), int(sector.Popn))
			if sh.Popn != 0 || want < 1 {
				t.Fatal("crew control lacks eligible population")
			}
			mass, err := f.store.GetRace(1)
			if err != nil {
				t.Fatal(err)
			}
			star, err := f.store.GetStar(f.star)
			if err != nil {
				t.Fatal(err)
			}
			if reply := f.command(t, cmd); !strings.Contains(reply, fmt.Sprintf("is now %d.", want)) {
				t.Fatal(reply)
			}
			f.restart(t)
			got, err := f.store.GetShip(id)
			if err != nil || int(got.Popn) != want || math.Abs(got.Mass-sh.Mass-float64(want)*mass.Mass) > 1e-9 || f.state.Mode() != ModeServing {
				t.Fatal("crew result did not survive restart", err)
			}
			settledPlanet, err := f.store.GetPlanet(f.star, f.planet)
			if err != nil || int(settledPlanet.SectorAt(int(sh.LandX), int(sh.LandY)).Popn)+want != int(sector.Popn) {
				t.Fatal("incorrect crew source debit", err)
			}
			settledStar, err := f.store.GetStar(f.star)
			if err != nil || settledStar.AP != star.AP {
				t.Fatal("crew transfer changed AP", err)
			}
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
		})
	}
}

func TestTransferAdmissionRejectsBrokenRecords(t *testing.T) {
	for _, commodity := range []string{"r", "c"} {
		for _, scenario := range []string{"missing link", "cycle", "unproven orphan", "nonreciprocal dock", "free linked wreck", "conflicting identity"} {
			t.Run(commodity+"/"+scenario, func(t *testing.T) {
				f := newPopulationFixture(t, scenario == "nonreciprocal dock")
				onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
					sh := f.state.ships[f.factory]
					pl := f.state.planets[f.star][f.planet]
					switch scenario {
					case "missing link":
						sh.NextShip = 99999
					case "cycle":
						sh.NextShip = sh.Number
					case "unproven orphan":
						pl.Ships = 0
					case "nonreciprocal dock":
						peer := f.state.ships[f.partner]
						sh.WhatOrbits, sh.NextShip = model.LevelPlan, peer.NextShip
						peer.Ships, peer.NextShip = 0, sh.Number
					case "free linked wreck":
						peer := f.state.ships[sh.NextShip]
						peer.Alive = false
						if e := f.store.DeleteShip(peer.Number); e != nil {
							t.Fatal(e)
						}
					case "conflicting identity":
						saved := *sh
						saved.Type = model.OtypeFactory
						if e := f.store.PutShip(&saved); e != nil {
							t.Fatal(e)
						}
						return
					}
					persistCargo(t, f)
				})
				before := factoryBuildRecords(t, f.factoryFixture)
				reply := f.command(t, fmt.Sprintf("load %d %s", f.factory, commodity))
				if !strings.Contains(reply, "inconsistent world") || f.state.Mode() != ModeHalted ||
					!reflect.DeepEqual(before, factoryBuildRecords(t, f.factoryFixture)) {
					t.Fatal("invalid fixture was not rejected fail closed", reply, f.state.Mode())
				}
			})
		}
	}
}

func newTransferReviewFactory(t *testing.T) (*factoryFixture, uint32) {
	t.Helper()
	f := newFactoryBuildFixture(t, false)
	id := factoryBuildInput(t, f).Input.Number
	if reply := f.command(t, "build F 0,0"); reply != "" {
		t.Fatal(reply)
	}
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		sh := f.state.ships[id]
		pl := f.state.planets[f.star][f.planet]
		sector := pl.SectorAt(int(sh.LandX), int(sh.LandY))
		sector.Owner, sector.Popn, sector.Troops = 1, 30, 2
		populationTotals(pl)
		f.state.races[0].BirthRate = 0
		if err := f.store.PutRace(f.state.races[0]); err != nil {
			t.Fatal(err)
		}
		if err := f.store.PutPlanet(pl); err != nil {
			t.Fatal(err)
		}
	})
	return f, id
}

// Seed the agreed hull and separate preimages at their persistence boundary,
// independent of the command that previously changed the location or life flag.
func seedTransferReviewSibling(t *testing.T, f *factoryFixture, id uint32, prepend bool) uint32 {
	t.Helper()
	var sibling uint32
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		sh := f.state.ships[id]
		if !prepend {
			peer := f.state.ships[sh.NextShip]
			sibling = peer.Number
			peer.Alive, peer.Notified, peer.Damage, peer.WhoKilled = false, false, 100, 1
			return
		}
		race := f.state.races[0]
		hull := &model.Ship{}
		f.state.getshipDefaults(hull, model.OtypePlow, race)
		num, err := f.state.allocShipNum()
		if err != nil {
			t.Fatal(err)
		}
		sibling = num
		hull.Number, hull.Owner, hull.Race = num, sh.Owner, sh.Race
		hull.Active, hull.Alive, hull.Docked = true, true, true
		hull.WhatOrbits, hull.WhatDest = model.LevelPlan, model.LevelPlan
		hull.StOrbits, hull.PNumOrbits = sh.StOrbits, sh.PNumOrbits
		hull.DestStar, hull.DestPNum = sh.StOrbits, sh.PNumOrbits
		hull.LandX, hull.LandY, hull.XPos, hull.YPos = sh.LandX, sh.LandY, sh.XPos, sh.YPos
		hull.Mass = f.state.getMass(hull)
		f.state.ships[num] = hull
		f.state.insertShipPlan(f.state.planets[f.star][f.planet], hull)
		if err := f.store.PutShip(hull); err != nil {
			t.Fatal(err)
		}
	})
	return sibling
}

func buildTransferReviewPlow(t *testing.T, f *factoryFixture, id uint32) {
	t.Helper()
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		race := f.state.races[0]
		race.God, race.Tech = false, 50
		if err := f.store.PutRace(race); err != nil {
			t.Fatal(err)
		}
	})
	selected, err := f.store.GetShip(id)
	if err != nil || selected == nil {
		t.Fatal("missing factory before build", err)
	}
	old, err := f.store.GetPlanet(f.star, f.planet)
	if err != nil || old == nil || old.Ships != id {
		t.Fatal("expected factory at saved planet head", err)
	}
	command := fmt.Sprintf("build %c %d,%d", model.ShipLetters[model.OtypePlow], selected.LandX, selected.LandY)
	if reply := f.command(t, command); reply != "" {
		t.Fatal("Plow build refused", reply)
	}
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		actor := f.state.planets[f.star][f.planet]
		saved, err := f.store.GetPlanet(f.star, f.planet)
		if err != nil || saved == nil || saved.Ships != id || actor.Ships == id {
			t.Fatal("build did not leave a pending planet head", err)
		}
		hull := f.state.ships[actor.Ships]
		disk, err := f.store.GetShip(actor.Ships)
		if err != nil || hull == nil || hull.Type != model.OtypePlow || hull.NextShip != id || !reflect.DeepEqual(hull, disk) {
			t.Fatal("build did not prepend a persisted Plow", err)
		}
	})
}

func fireTransferReviewWreck(t *testing.T, f *factoryFixture, id uint32) {
	t.Helper()
	if reply := f.command(t, "build F 0,0"); reply != "" {
		t.Fatal("sibling factory build refused", reply)
	}
	var victimID uint32
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		planet := f.state.planets[f.star][f.planet]
		victimID = planet.Ships
		if victimID == id {
			t.Fatal("sibling factory was not built")
		}
		shooter := f.state.ships[id]
		victim := f.state.ships[victimID]
		shooter.On, shooter.Active = true, true
		shooter.Popn, shooter.Tech, shooter.Damage = 1, 50, 0
		shooter.Guns, shooter.PrimType = model.GunPrimary, caliberHeavy
		shooter.Primary, shooter.Retaliate, shooter.Destruct = 1, 1, 1
		victim.XPos, victim.YPos = shooter.XPos, shooter.YPos
		victim.Docked, victim.Damage, victim.Armor = false, 0, 0
		f.state.cfg.ShipDamage = 1_000
		star := f.state.stars[f.star]
		star.AP[0] = 5
		if err := f.store.PutStar(star); err != nil {
			t.Fatal(err)
		}
		for _, ship := range []*model.Ship{shooter, victim} {
			ship.Mass = f.state.getMass(ship)
			if err := f.store.PutShip(ship); err != nil {
				t.Fatal(err)
			}
		}
	})
	reply := f.command(t, fmt.Sprintf("fire #%d #%d 1", id, victimID))
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		victim := f.state.ships[victimID]
		disk, err := f.store.GetShip(victimID)
		if err != nil || disk == nil || !disk.Alive || victim.Alive || victim.Damage != 100 {
			t.Errorf("fire did not leave a pending wreck: reply=%q err=%v victim=%d alive=%v damage=%d", reply, err, victimID, victim.Alive, victim.Damage)
		}
	})
}

func TestTransferReviewDefersLegacySibling(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepend bool
	}{
		{"surface prepend", true},
		{"pending death", false},
	} {
		for _, commodity := range []string{"r", "c"} {
			t.Run(tc.name+"/"+commodity, func(t *testing.T) {
				f, id := newTransferReviewFactory(t)
				if tc.prepend {
					buildTransferReviewPlow(t, f, id)
				} else {
					fireTransferReviewWreck(t, f, id)
				}
				cmd, message := fmt.Sprintf("load #%d r", id), "Cargo"
				if commodity == "c" {
					cmd, message = fmt.Sprintf("load %d c", id), "Population"
				}
				transferDefers(t, f, cmd, message)
				waitTransferSegment(t, f.actorEnrollmentFixture)
				f.restart(t)
				repointTransferScope(t, f)
				sh, err := f.store.GetShip(id)
				if err != nil {
					t.Fatal(err)
				}
				pl, err := f.store.GetPlanet(f.star, f.planet)
				if err != nil {
					t.Fatal(err)
				}
				star, err := f.store.GetStar(f.star)
				if err != nil {
					t.Fatal(err)
				}
				race, err := f.store.GetRace(1)
				if err != nil {
					t.Fatal(err)
				}
				sector := *pl.SectorAt(int(sh.LandX), int(sh.LandY))
				want := min(int(pl.Info[0].Resource), int(model.Shipdata[model.OtypeFactory][model.AbilCargo])-int(sh.Resource))
				wantMass := f.cfg.MassResource
				if commodity == "c" {
					want = min(int(sector.Popn), int(model.Shipdata[model.OtypeFactory][model.AbilMaxCrew])-int(sh.Popn)-int(sh.Troops))
					wantMass = race.Mass
				}
				if want <= 2 {
					t.Fatal("fixture does not distinguish omitted amount from a small explicit load")
				}
				reply := f.command(t, cmd)
				result := fmt.Sprintf("%d resources transferred.", want)
				if commodity == "c" {
					result = fmt.Sprintf("is now %d.", int(sh.Popn)+want)
				}
				if !strings.Contains(reply, result) || f.state.Mode() != ModeServing {
					t.Fatal("settled transfer failed", reply)
				}
				got, err := f.store.GetShip(id)
				if err != nil || math.Abs(got.Mass-sh.Mass-float64(want)*wantMass) > 1e-9 {
					t.Fatal("invalid mass delta", err)
				}
				after, err := f.store.GetPlanet(f.star, f.planet)
				if err != nil {
					t.Fatal(err)
				}
				if commodity == "r" {
					if int(got.Resource)-int(sh.Resource) != want || int(pl.Info[0].Resource)-int(after.Info[0].Resource) != want {
						t.Fatal("resource delta does not conserve stock")
					}
				} else if int(got.Popn)-int(sh.Popn) != want ||
					int(sector.Popn)-int(after.SectorAt(int(sh.LandX), int(sh.LandY)).Popn) != want {
					t.Fatal("crew delta does not conserve population")
				}
				afterStar, err := f.store.GetStar(f.star)
				if err != nil || star.AP != afterStar.AP {
					t.Fatal("transfer spent AP", err)
				}
				assertActorStoreAgreement(t, f.actorEnrollmentFixture)
			})
		}
	}
}

func TestTransferReviewFirstSurfaceBuild(t *testing.T) {
	// The Plow carries crew but has no resource hold. Exercise the same legacy
	// build path with a Dome to also witness a positive resource transfer.
	for _, kind := range []model.ShipType{model.OtypePlow, model.OtypeDome} {
		t.Run(model.ShipNames[kind], func(t *testing.T) {
			f := newFactoryBuildFixture(t, false)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				for planet := uint8(0); planet < f.state.stars[f.star].NumPlanets; planet++ {
					p := f.state.planets[f.star][planet]
					if p == nil || p.Ships != 0 {
						continue
					}
					f.planet = planet
					sector := p.SectorAt(0, 0)
					sector.Owner, sector.Popn = 1, 30
					populationTotals(p)
					p.Info[0].Resource = 500
					p.Info[0].Explored = true
					if err := f.store.PutPlanet(p); err != nil {
						t.Fatal(err)
					}
					return
				}
				t.Fatal("fixture needs a planet without ships")
			})
			repointTransferScope(t, f)
			if reply := f.command(t, fmt.Sprintf("build %c 0,0", model.ShipLetters[kind])); reply != "" {
				t.Fatal("surface build refused", reply)
			}
			var id uint32
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				actor := f.state.planets[f.star][f.planet]
				id = actor.Ships
				hull := f.state.ships[id]
				saved, err := f.store.GetPlanet(f.star, f.planet)
				if err != nil || saved == nil || saved.Ships != 0 || id == 0 || hull == nil ||
					hull.Type != kind || hull.NextShip != 0 || f.state.races[0].God {
					t.Fatal("ordinary surface build did not prepend the first member", err)
				}
				disk, err := f.store.GetShip(id)
				if err != nil || !reflect.DeepEqual(hull, disk) {
					t.Fatal("new hull was not already saved", err)
				}
			})

			resource := fmt.Sprintf("load #%d r", id)
			crew := fmt.Sprintf("load %d c", id)
			transferDefers(t, f, resource, "Cargo")
			transferDefers(t, f, crew, "Population")

			reopenTransferStoreUnflushed(t, f.actorEnrollmentFixture)
			repointTransferScope(t, f)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				hull := f.state.ships[id]
				if hull == nil || hull.NextShip != 0 || f.state.planets[f.star][f.planet].Ships != 0 {
					t.Fatal("expected the saved hull with an empty planet head on reopen")
				}
			})
			transferDefers(t, f, resource, "Cargo")
			transferDefers(t, f, crew, "Population")

			waitTransferSegment(t, f.actorEnrollmentFixture)
			f.restart(t)
			repointTransferScope(t, f)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				if f.state.planets[f.star][f.planet].Ships != id {
					t.Fatal("scheduled segment did not restore membership")
				}
			})
			f.factory = id
			before := f.snapshot(t)
			wantResource := min(int(before.StoredPlanet.Info[0].Resource), int(before.StoredShip.MaxResource)-int(before.StoredShip.Resource))
			sector := before.StoredPlanet.SectorAt(0, 0)
			wantCrew := min(int(sector.Popn), int(before.StoredShip.MaxCrew)-int(before.StoredShip.Popn)-int(before.StoredShip.Troops))
			if wantCrew == 0 || kind == model.OtypeDome && wantResource == 0 {
				t.Fatal("settled fixture lacks transferable supplies")
			}
			if reply := f.command(t, resource); !strings.Contains(reply, fmt.Sprintf("%d resources transferred.", wantResource)) {
				t.Fatal("settled resource load", reply)
			}
			if reply := f.command(t, crew); !strings.Contains(reply, fmt.Sprintf("is now %d.", int(before.StoredShip.Popn)+wantCrew)) {
				t.Fatal("settled crew load", reply)
			}
			after := f.snapshot(t)
			race, err := f.store.GetRace(1)
			if err != nil {
				t.Fatal(err)
			}
			wantMass := float64(wantResource)*f.cfg.MassResource + float64(wantCrew)*race.Mass
			if int(after.StoredShip.Resource)-int(before.StoredShip.Resource) != wantResource ||
				int(before.StoredPlanet.Info[0].Resource)-int(after.StoredPlanet.Info[0].Resource) != wantResource ||
				int(after.StoredShip.Popn)-int(before.StoredShip.Popn) != wantCrew ||
				int(sector.Popn)-int(after.StoredPlanet.SectorAt(0, 0).Popn) != wantCrew ||
				math.Abs(after.StoredShip.Mass-before.StoredShip.Mass-wantMass) > 1e-9 ||
				after.Star.AP != before.Star.AP || f.state.Mode() != ModeServing {
				t.Fatal("settled transfers did not conserve resources, crew, mass or AP")
			}
			assertActorStoreAgreement(t, f.actorEnrollmentFixture)
		})
	}
}

func TestTransferReviewRejectsConflictingSibling(t *testing.T) {
	for _, scenario := range []string{"opposite life transition", "nonlethal death", "unknown killer", "reused ID", "wrong orbit", "cycle", "alternate root"} {
		t.Run(scenario, func(t *testing.T) {
			f, id := newTransferReviewFactory(t)
			peerID := seedTransferReviewSibling(t, f, id, scenario == "alternate root")
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				peer := f.state.ships[peerID]
				if scenario == "alternate root" {
					f.state.stars[f.star].Ships = peerID
					return
				}
				saved, err := f.store.GetShip(peerID)
				if err != nil {
					t.Fatal(err)
				}
				switch scenario {
				case "opposite life transition":
					*peer = *saved
					saved.Alive = false
					err = f.store.PutShip(saved)
				case "nonlethal death":
					peer.Damage = 50
				case "unknown killer":
					peer.WhoKilled = model.MaxPlayers
				case "reused ID":
					if err = f.store.DeleteShip(peerID); err == nil {
						err = f.store.PutShip(saved)
					}
				case "wrong orbit":
					peer.PNumOrbits ^= 1
				case "cycle":
					peer.NextShip = id
				}
				if err != nil {
					t.Fatal(err)
				}
			})
			before := factoryBuildRecords(t, f)
			reply := f.command(t, fmt.Sprintf("load %d c", id))
			if !strings.Contains(reply, "inconsistent world") || f.state.Mode() != ModeHalted ||
				!reflect.DeepEqual(before, factoryBuildRecords(t, f)) {
				t.Fatal("conflicting sibling failed to halt before a write", reply, f.state.Mode())
			}
		})
	}
}
