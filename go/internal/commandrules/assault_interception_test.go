package commandrules

import (
	"errors"
	"reflect"
	"testing"

	"github.com/phreddrick/GB/go/internal/model"
)

func TestAssaultInterceptionShotBounds(t *testing.T) {
	for _, tc := range []struct {
		name         string
		tech         float64
		defense      float64
		wantDestruct uint16
		wantMass     float64
	}{
		{"C first volley", 6000, 120, 1, 299.85},
		{"C zero ammo cost", 400, 8, 2, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := assaultRuleFixture(true)
			in.Request.Quantity = 1
			in.Planet.Ships = 77
			in.Star.AP[0] = 2 // Exactly enough for the hypothetical ordinary move.
			in.Attacker.Tech = tc.tech
			in.MechAttack, in.MassDestruct = 3, .15
			sh := &model.Ship{Number: 77, Owner: 2, Type: model.OtypeAFV, Alive: true, Active: true,
				WhatOrbits: model.LevelPlan, WhatDest: model.LevelPlan, Docked: true, LandX: 1,
				Tech: 4000, Armor: 1, Popn: 1, Guns: model.GunSecondary, Secondary: 2,
				Retaliate: 7, Destruct: 2, Mass: 300}
			in.Ships = []*model.Ship{sh}
			c, tape, err := assaultRuleRun(in, true)
			if err != nil || c.Outcome != AssaultIntercepted || c.InterceptGuns != 2 || c.AttackStrength != 480 ||
				c.DefenseStrength != tc.defense || c.Interceptor.Destruct != tc.wantDestruct || c.Interceptor.Mass != tc.wantMass ||
				c.APCost != 0 || !reflect.DeepEqual(c.Star, in.Star) {
				t.Fatalf("incorrect secondary-gun interception: %+v %v", c, err)
			}
			if len(tape) != 3 || tape[0].Kind != "round" || tape[1].Kind != "round" ||
				tape[2].Bound != uint32(480/tc.defense) || tape[2].Kind != "integer" {
				t.Fatal("wrong rounding/casualty transcript", tape)
			}
			if _, err := PlanAssault(in, append(tape, AssaultDraw{Kind: "round"})); !errors.Is(err, ErrAssaultInput) {
				t.Fatal("accepted an extra draw", err)
			}
			in.Star.AP[0]--
			if _, err := PlanAssault(in, nil); !errors.Is(err, ErrAssaultInput) {
				t.Fatal("unaffordable command requested a random draw", err)
			}
		})
	}
}
