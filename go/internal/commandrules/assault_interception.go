package commandrules

import (
	"math"

	"github.com/phreddrick/GB/go/internal/model"
)

// Mirrors retal_strength for a living, landed AFV. Its guns are not
// capped by crew count, but it needs at least one crew member.
func assaultAFVStrength(ship *model.Ship) int {
	if ship.Popn == 0 {
		return 0
	}
	var guns uint8
	switch ship.Guns {
	case model.GunPrimary:
		guns = ship.Primary
	case model.GunSecondary:
		guns = ship.Secondary
	}
	return min(int(guns), int(ship.Retaliate), int(ship.Destruct))
}

func planAssaultInterception(in AssaultInput, afv *model.Ship, draws []AssaultDraw) (AssaultChange, error) {
	var out AssaultChange
	x, y, _ := AssaultDestination(in.Planet, in.Request)
	condition := in.Planet.SectorAt(x, y).Condition
	attacker, defender := in.Attacker, in.Defender
	if (defender.Morale > 0 && attacker.Morale < math.MinInt64+defender.Morale) ||
		(defender.Morale < 0 && attacker.Morale > math.MaxInt64+defender.Morale) {
		return out, ErrAssaultInput
	}
	diff := attacker.Morale - defender.Morale
	if diff == math.MinInt64 {
		return out, ErrAssaultInput
	}
	morale := func(v int64) float64 { return math.Atan(float64(v)/10000)/3.14159565 + 0.5 }
	terrain := [...]int{1, 1, 3, 2, 2, 3, 2, 4, 0}
	guns := assaultAFVStrength(afv)
	party := int(in.Request.Quantity)
	if !finite(defender.Likes[condition]) || defender.Likes[condition] < 0 || defender.Likes[condition] > 1 ||
		!finite(attacker.Likes[condition]) || attacker.Likes[condition] < 0 || attacker.Likes[condition] > 1 ||
		!finite(in.MassDestruct) || in.MassDestruct < 0 || !finite(afv.Mass) || afv.Mass <= 0 {
		return out, ErrAssaultInput
	}
	if !finite(in.MechAttack) || in.MechAttack <= 0 || !finite(afv.Tech) || afv.Tech <= 0 ||
		!finite(attacker.Tech) || attacker.Tech <= 0 {
		return out, ErrAssaultMechanical
	}
	// move.c mech_attack_people(ignore=1). The troop group's cover uses
	// the destination terrain, not the origin. No ground round follows.
	attack := in.MechAttack * afv.Tech * float64(guns) * (float64(afv.Armor) + 1) *
		0.01 * (100 - float64(afv.Damage)) * 0.01 * (defender.Likes[condition] + 1) * morale(-diff)
	defense := float64(10*party*int(attacker.Fighters)) * 0.01 * attacker.Tech *
		0.01 * (attacker.Likes[condition] + 1) * float64(terrain[condition]+1) * morale(diff)
	if !finite(attack) || !finite(defense) || attack <= 0 || defense <= 0 {
		return out, ErrAssaultMechanical
	}
	ammo, err := cargoWord(int64(min(max(int(math.Log10(defense+1))-1, 0), guns)))
	if err != nil {
		return out, ErrAssaultInput
	}
	next := *afv
	next.Destruct -= ammo
	next.Mass -= float64(ammo) * in.MassDestruct
	if !finite(next.Mass) || next.Mass <= 0 {
		return out, ErrAssaultInput
	}

	tape := assaultTape{draws: draws}
	// C rounds civilian casualties first even for an all-troop party.
	// The integer draw is skipped when the rounded bound is zero.
	if _, err := tape.casualty(0, 0); err != nil {
		return out, err
	}
	dead, err := tape.casualty(float64(party)*attack/defense, party)
	if err != nil {
		return out, err
	}
	if dead != party {
		return out, ErrAssaultMechanical
	}
	if tape.used != len(draws) {
		return out, ErrAssaultInput
	}
	loss, err := cargoWord(int64(dead))
	if err != nil {
		return out, ErrAssaultInput
	}
	p := *in.Planet
	p.Sectors = append([]model.Sector(nil), p.Sectors...)
	p.SectorAt(in.Request.X, in.Request.Y).Troops -= loss
	p.Troops -= uint64(loss)
	p.Info[in.Player-1].Troops -= uint32(loss)
	star, a, d := *in.Star, *attacker, *defender
	return AssaultChange{
		Planet: &p, Star: &star, Attacker: &a, Defender: &d,
		Interceptor: &next, InterceptGuns: guns, Outcome: AssaultIntercepted,
		AttackerLoss: dead, AttackStrength: attack, DefenseStrength: defense,
	}, nil
}
