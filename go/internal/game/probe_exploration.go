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
	if order.Owner != ship.Owner || (order.Mode != model.ProbeScout && order.Mode != model.ProbeSurvey) {
		ship.StopProbeExploration()
		return
	}
	race := s.commandPrincipal(int(ship.Owner), int(ship.Governor))
	if race == nil {
		ship.StopProbeExploration()
		// Only the active race leader can act for a revoked governor.
		// Commit this single inbox entry together with clearing the order.
		if s.commandPrincipal(int(ship.Owner), 0) != nil {
			_ = s.deliverTurnTelegram(int(ship.Owner), 0,
				fmt.Sprintf("Ship %d stopped automatic exploration because its governor is no longer authorized.", ship.Number))
		}
		return
	}
	speed := ship.OrderedSpeed()
	ship.SetOrderedSpeed(speed)
	if ship.Docked || ship.WhatOrbits == model.LevelShip || !ship.Active || speed == 0 {
		return
	}
	if ship.WhatOrbits > model.LevelPlan || int(speed) >= len(speedConsts) ||
		int(ship.StOrbits) >= len(s.stars) || ship.Navigate.On || ship.HyperDrive.On || ship.Merchant != 0 {
		s.finishProbeExploration(ship, "incompatible flight orders or orbit")
		return
	}
	switch order.FuelState {
	case model.ProbeReturning, model.ProbeStranded:
		s.returnExploringProbe(ship, race, update)
		return
	case model.ProbeRefueling:
		at := probeFuelPlace(ship)
		if !s.probeAtRefuelStop(ship, at) || s.probeRefuelPlanet(ship, race, at) == nil {
			s.returnExploringProbe(ship, race, update)
		}
		return
	case "":
		// Existing or newly issued exploration order.
	default:
		s.finishProbeExploration(ship, "invalid refueling state")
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

	arrival, reachesTarget := s.forecastProbeLeg(probeFlight{ship: *ship}, target, false)
	canReturn := false
	if reachesTarget {
		_, canReturn = s.findProbeRefuelStop(arrival, race)
	}
	if !canReturn {
		s.returnExploringProbe(ship, race, update)
		return
	}
	orderProbeDestination(ship, target)
	s.moveShip(ship, update, true, false)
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
