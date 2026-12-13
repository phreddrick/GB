package commandrules

import (
	"errors"

	"github.com/phreddrick/GB/go/internal/model"
)

var ErrProbeExploration = errors.New("invalid probe exploration order")

// ProbeExploration checks the issuing governor and derives a single ship
// update. A survey stores the current system, not a caller-supplied target.
type ProbeExploration struct {
	Player, Governor int
	Mode             model.ProbeMode
	Ship             *model.Ship
	Race             *model.Race
	Star             *model.Star // current system, required for a survey
}

func PlanProbeExploration(in ProbeExploration) (*model.Ship, error) {
	b, r := in.Ship, in.Race
	if b == nil || r == nil || in.Player < 1 || in.Player > model.MaxPlayers ||
		r.PlayerNum != in.Player || r.Dissolved || in.Governor < 0 || in.Governor > model.MaxGovernors ||
		in.Governor > int(r.Governors) || !r.Governor[in.Governor].Active ||
		b.Number == 0 || b.Type != model.OtypeProbe || !b.Alive || int(b.Owner) != in.Player ||
		(in.Governor != 0 && int(b.Governor) != in.Governor) {
		return nil, ErrProbeExploration
	}
	a := *b
	if in.Mode == model.ProbeOff {
		a.StopProbeExploration()
		return &a, nil
	}
	if int(b.Governor) > int(r.Governors) || int(b.Governor) >= len(r.Governor) ||
		!r.Governor[b.Governor].Active || !CanStartProbeExploration(b, in.Mode, in.Star) {
		return nil, ErrProbeExploration
	}
	order := model.ProbeOrder{Mode: in.Mode, Owner: b.Owner, Speed: max(1, b.OrderedSpeed())}
	if in.Mode == model.ProbeSurvey {
		order.Star = in.Star.Number
	}
	if a.ProbeOrder != order {
		a.WhatDest, a.DestStar, a.DestPNum, a.DestShipNo = model.LevelUniv, 0, 0, 0
	}
	a.ProbeOrder = order
	a.SetOrderedSpeed(order.Speed)
	a.Navigate.On, a.HyperDrive.On = false, false
	return &a, nil
}

// CanStartProbeExploration checks flight and location prerequisites after
// ownership and governor admission.
func CanStartProbeExploration(ship *model.Ship, mode model.ProbeMode, star *model.Star) bool {
	return (mode == model.ProbeScout || mode == model.ProbeSurvey) && ship.Active &&
		!ship.Docked && ship.WhatOrbits <= model.LevelPlan && ship.Merchant == 0 && ship.OrderedSpeed() <= 9 &&
		(mode != model.ProbeSurvey ||
			(ship.WhatOrbits != model.LevelUniv && star != nil && star.Number == ship.StOrbits))
}
