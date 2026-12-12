package game

import (
	"fmt"
	"math"

	"github.com/phreddrick/GB/go/internal/model"
)

// moveExploringProbe runs at the existing movement boundary, after mass and
// ownership are refreshed. Orders and fuel estimates do not call it.
func (s *State) moveExploringProbe(ship *model.Ship, update bool) {
	order := ship.ProbeOrder
	race := s.raceByNum(int(ship.Owner))
	if order.Owner != ship.Owner || race == nil || race.PlayerNum != int(ship.Owner) || race.Dissolved ||
		(order.Mode != model.ProbeScout && order.Mode != model.ProbeSurvey) {
		ship.StopProbeExploration()
		return
	}
	if ship.Docked || ship.WhatOrbits == model.LevelShip || !ship.Active || ship.Speed == 0 {
		return
	}
	if ship.WhatOrbits > model.LevelPlan || int(ship.Speed) >= len(speedConsts) ||
		int(ship.StOrbits) >= len(s.stars) || ship.Navigate.On || ship.HyperDrive.On || ship.Merchant != 0 {
		s.finishProbeExploration(ship, "incompatible flight orders or orbit")
		return
	}
	if order.Mode == model.ProbeSurvey && (ship.WhatOrbits == model.LevelUniv || ship.StOrbits != order.Star) {
		s.finishProbeExploration(ship, "probe left the survey system")
		return
	}
	target, ok := s.probeTarget(ship, race)
	if !ok {
		s.finishProbeExploration(ship, "no unexplored targets")
		return
	}

	ship.WhatDest, ship.DestStar, ship.DestPNum, ship.DestShipNo = target.Level, target.StarNum, target.PlanetNum, 0
	outOfFuel := ship.Fuel < s.impulseFuel(ship)
	s.moveShip(ship, update, true, false)
	if outOfFuel {
		// The movement path already issued the normal fuel report and applied
		// any ordinary deep-space loss. Do not retry or notify every tick.
		ship.StopProbeExploration()
		return
	}
	if ship.WhatOrbits != target.Level || ship.StOrbits != target.StarNum {
		return
	}
	if target.Level == model.LevelPlan {
		p := s.planet(int(target.StarNum), int(target.PlanetNum))
		if ship.PNumOrbits != target.PlanetNum || p == nil || !p.Info[race.PlayerNum-1].Explored {
			return
		}
	} else if !s.stars[target.StarNum].IsExplored(race.PlayerNum) {
		return
	}
	// The normal mover reached and discovered this target. End this leg even
	// when still outside landing distance. Only a future tick can move again.
	ship.WhatDest, ship.DestStar, ship.DestPNum = model.LevelUniv, 0, 0
	if _, ok := s.probeTarget(ship, race); !ok {
		s.finishProbeExploration(ship, "no unexplored targets")
	}
}

func (s *State) finishProbeExploration(ship *model.Ship, reason string) {
	ship.StopProbeExploration()
	s.pushTelegram(int(ship.Owner), int(ship.Governor),
		fmt.Sprintf("Ship %d stopped automatic exploration: %s.", ship.Number, reason))
}

// probeTarget keeps a valid unexplored leg. If a different ship has revealed
// that target for this race, select again from the current turn's world.
func (s *State) probeTarget(ship *model.Ship, race *model.Race) (model.Place, bool) {
	if ship.ProbeOrder.Mode == model.ProbeScout {
		eligible := func(i int, st *model.Star) bool {
			return st != nil && int(st.Number) == i && !st.IsExplored(race.PlayerNum) &&
				(ship.WhatOrbits == model.LevelUniv || ship.StOrbits != st.Number)
		}
		if ship.WhatDest == model.LevelStar && int(ship.DestStar) < len(s.stars) &&
			eligible(int(ship.DestStar), s.stars[ship.DestStar]) {
			return model.Place{Level: model.LevelStar, StarNum: ship.DestStar}, true
		}
		var best *model.Star
		nearest := math.Inf(1)
		for i, st := range s.stars {
			if eligible(i, st) {
				d := distSq(ship.XPos, ship.YPos, st.XPos, st.YPos)
				// Slice order breaks equal distances by ascending star number.
				if d < nearest {
					best, nearest = st, d
				}
			}
		}
		if best == nil {
			return model.Place{}, false
		}
		return model.Place{Level: model.LevelStar, StarNum: best.Number}, true
	}

	starNum := ship.ProbeOrder.Star
	star := s.stars[starNum]
	if star == nil || star.Number != starNum {
		return model.Place{}, false
	}
	candidate := func(orbit uint8) *model.Planet {
		if orbit >= star.NumPlanets || (ship.WhatOrbits == model.LevelPlan && ship.PNumOrbits == orbit) {
			return nil
		}
		p := s.planet(int(starNum), int(orbit))
		if p == nil || p.StarNum != starNum || p.PlanetNum != orbit || p.Info[race.PlayerNum-1].Explored {
			return nil
		}
		return p
	}
	if ship.WhatDest == model.LevelPlan && ship.DestStar == starNum && candidate(ship.DestPNum) != nil {
		return model.Place{Level: model.LevelPlan, StarNum: starNum, PlanetNum: ship.DestPNum}, true
	}
	var best *model.Planet
	highest := math.Inf(-1)
	for orbit := uint8(0); orbit < star.NumPlanets; orbit++ {
		if p := candidate(orbit); p != nil {
			score := compatibility(p, race)
			// Ascending orbit number breaks equal compatibility scores.
			if score > highest {
				best, highest = p, score
			}
		}
	}
	if best == nil {
		return model.Place{}, false
	}
	return model.Place{Level: model.LevelPlan, StarNum: starNum, PlanetNum: best.PlanetNum}, true
}
