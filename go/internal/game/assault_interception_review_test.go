package game

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func assertPrivateAFVReport(t *testing.T, f *factoryFixture) {
	t.Helper()
	lines, _, err := f.store.ReadNewsFrom(model.NewsCombat, 0)
	if err != nil || len(lines) != 0 {
		t.Fatalf("interception published combat news: %d %v", len(lines), err)
	}
	has, err := f.store.HasTelegrams(2, 0)
	if err != nil || !has {
		t.Fatal("defender inbox missing", err)
	}
}

func assertAFVDefenderInbox(t *testing.T, f *factoryFixture, before map[string]string) {
	t.Helper()
	// Later turns may legitimately send their own telegrams. Compare the
	// original AFV telegram's exact key and count only this report.
	prefix := fmt.Sprintf("%x/", db.BucketTelegrams)
	current := assaultRecords(t, f)
	reports := 0
	for k, v := range current {
		if strings.HasPrefix(k, prefix) && strings.Contains(v, "Attack aborted.") {
			reports++
			if before[k] != v {
				t.Fatal("interception report was rewritten or sent to another inbox")
			}
		}
	}
	if reports != 1 {
		t.Fatal("interception defender report lost or duplicated", reports)
	}
}

func TestGroundAssaultAFVAsymmetricCOracle(t *testing.T) {
	t.Parallel()
	f := newAFVAssaultFixture(t, true)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		a, d := f.state.races[0], f.state.races[1]
		a.Morale, d.Morale = 3500, -2500
		a.Tech = 4500
		a.Likes[1], a.Likes[2] = .65, .25
		d.Likes[1], d.Likes[2] = .55, .8
		p := f.state.planets[f.star][f.planet]
		p.Sectors[1].Condition, p.Sectors[1].Type = 2, 2
		sh := f.state.ships[f.factory]
		sh.Tech, sh.Armor, sh.Damage, sh.Guns = 3000, 4, 35, model.GunSecondary
		sh.Primary, sh.Secondary, sh.Retaliate, sh.Destruct = 1, 3, 4, 5
		for _, err := range []error{f.store.PutRace(a), f.store.PutRace(d), f.store.PutPlanet(p), f.store.PutShip(sh)} {
			if err != nil {
				t.Error(err)
			}
		}
	})
	want := afvPrepared(t, f)
	out := f.command(t, interceptCommand)
	// Unchanged original move.c with its actual C helpers reports these
	// strengths to three decimal places for this asymmetric volley.
	if !strings.Contains(out, "Attack: 518.043   Defense: 151.205.") {
		t.Fatalf("asymmetric C oracle strength mismatch: %q", out)
	}
	if !strings.Contains(out, "with 3 guns.") || !strings.Contains(out, "0 civ/1 mil killed. Attack aborted. AP: 0.") {
		t.Fatal("incorrect original-C firing outcome", out)
	}
	if len(want.Draws) != 3 || want.Draws[0].Kind != "round" || want.Draws[1].Kind != "round" ||
		want.Draws[2] != (commandrules.AssaultDraw{Kind: "integer", Bound: 3, Integer: 1}) {
		t.Fatal("incorrect original-C rounding and integer bounds", want.Draws)
	}
	if want.Proposed.Interceptor.Destruct != 4 || want.Proposed.Interceptor.Mass != 299.85 ||
		want.Proposed.Planet.Sectors[0].Troops != 999 || want.Proposed.Planet.Sectors[1].Owner != 2 || want.Proposed.Star.AP[0] != 100 {
		t.Fatal("incorrect original-C ammo, mass, or full-interception accounting")
	}
	assertAssaultActorAndEffects(t, f, want)
	assertPrivateAFVReport(t, f)
}

func TestGroundAssaultAFVPendingBeforeAdmission(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ap", "ship", "planet", "saved-prepend", "actor-only-head"} {
		t.Run(name, func(t *testing.T) {
			f := newAFVAssaultFixture(t, true)
			draws := 0
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				p, sh := f.state.planets[f.star][f.planet], f.state.ships[f.factory]
				switch name {
				case "ap":
					f.state.deductAPs(1, 0, 1, int(f.star), false)
				case "ship":
					sh.Resource++
				case "planet":
					p.Info[0].Resource++
				case "saved-prepend":
					saved := planetEdit(p)
					saved.Ships = sh.NextShip
					if err := f.store.PutPlanet(saved); err != nil {
						t.Error(err)
					}
				case "actor-only-head":
					addAFVAssaultActorHead(f)
				}
				f.state.assaultRandom = func(d commandrules.AssaultDraw) (commandrules.AssaultDraw, error) {
					draws++
					return cProbeAssaultDraw(d)
				}
			})
			actor, disk := actorEnrollmentSnapshot(t, f.actorEnrollmentFixture), assaultRecords(t, f)
			writes := 0
			f.store.SetMetaFault(func(op string) error {
				if op == "assault.before" {
					writes++
				}
				return nil
			})
			out := f.command(t, interceptCommand)
			f.store.SetMetaFault(nil)
			if f.state.Mode() != ModeServing || draws != 0 || writes != 0 || !strings.Contains(out, "assault records are unsettled") ||
				strings.Contains(out, "Attack aborted") || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) ||
				!reflect.DeepEqual(disk, assaultRecords(t, f)) {
				t.Fatalf("pending admission must defer without mutations or a halt: %q mode=%s draws=%d writes=%d", out, f.state.Mode(), draws, writes)
			}

			if err := f.state.TriggerSegment(ctxT(t, 10*time.Second)); err != nil {
				t.Fatal("settle through ordinary turn commit", err)
			}
			settled := assaultRecords(t, f)
			want := afvPrepared(t, f)
			draws = 0 // staging the independent expected result consumed its own transcript
			out = f.command(t, interceptCommand)
			if f.state.Mode() != ModeServing || draws != 3 || !strings.Contains(out, "Attack aborted. AP: 0.") {
				t.Fatalf("settled admission did not intercept: %q mode=%s draws=%d", out, f.state.Mode(), draws)
			}
			star, err := f.store.GetStar(f.star)
			if err != nil || star.AP[0] != want.Input.Star.AP[0] {
				t.Fatal("retry charged AP", err)
			}
			checkLiveAFVRecords(t, f, settled, want)
			assertPrivateAFVReport(t, f)
		})
	}
}

func addAFVAssaultActorHead(f *factoryFixture) {
	p := f.state.planets[f.star][f.planet]
	copy := *f.state.ships[f.factory]
	copy.Number, copy.Owner, copy.Race, copy.Destruct = 88, 1, 1, 0
	copy.NextShip = p.Ships
	p.Ships = copy.Number
	f.state.ships[copy.Number] = &copy
}

func TestGroundAssaultAFVSavedMembershipCorruption(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"saved-root-to-missing-actor-only-ship", "saved-tail-cycle", "saved-alias"} {
		t.Run(name, func(t *testing.T) {
			f := newAFVAssaultFixture(t, true)
			onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
				p := planetEdit(f.state.planets[f.star][f.planet])
				sh := *f.state.ships[f.factory]
				switch name {
				case "saved-root-to-missing-actor-only-ship":
					addAFVAssaultActorHead(f)
					p.Ships = f.state.planets[f.star][f.planet].Ships
				case "saved-tail-cycle":
					p.Ships, sh.NextShip = sh.NextShip, sh.Number
					if err := f.store.PutShip(&sh); err != nil {
						t.Error(err)
					}
				case "saved-alias":
					st := *f.state.stars[f.star]
					st.Ships = sh.Number
					if err := f.store.PutStar(&st); err != nil {
						t.Error(err)
					}
				}
				if err := f.store.PutPlanet(p); err != nil {
					t.Error(err)
				}
			})
			before, actor := assaultRecords(t, f), actorEnrollmentSnapshot(t, f.actorEnrollmentFixture)
			out := f.command(t, interceptCommand)
			if f.state.Mode() != ModeHalted || !strings.Contains(out, "inconsistent world") ||
				strings.Contains(out, "Attack aborted") || actor != actorEnrollmentSnapshot(t, f.actorEnrollmentFixture) ||
				!reflect.DeepEqual(before, assaultRecords(t, f)) {
				t.Fatalf("structural corruption was not halted without writes: %q mode=%s", out, f.state.Mode())
			}
		})
	}
}

func TestGroundAssaultOrdinaryAdmissionUnchanged(t *testing.T) {
	t.Parallel()
	f := newGroundAssaultFixture(t, true)
	onEnrollmentActor(t, f.actorEnrollmentFixture, func() {
		// Ordinary staged combat still uses its existing strict persisted AP
		// check. Pending-state relief applies only to the new AFV branch.
		f.state.deductAPs(1, 0, 1, int(f.star), false)
	})
	before := assaultRecords(t, f)
	out := f.command(t, interceptCommand)
	if f.state.Mode() != ModeHalted || strings.Contains(out, "unsettled") || !reflect.DeepEqual(before, assaultRecords(t, f)) {
		t.Fatalf("ordinary assault's existing stale AP behavior changed: %q mode=%s", out, f.state.Mode())
	}
}
