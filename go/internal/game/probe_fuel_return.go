package game

import (
	stdcmp "cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/phreddrick/GB/go/internal/model"
)

// Forecast only impulse flight between known engine locations. This bound also
// limits work on very slow, badly damaged, or malformed saved ships.
const maxProbeLegTicks = 4096

// A search shares a deterministic work budget across every candidate,
// including the orbital steps needed to set up each separate forecast.
const maxProbePlanningWork = 4 * maxProbeLegTicks

type probeFlight struct {
	ship model.Ship
	next int // movement ticks since the start of this turn's forecast
}

type probeOrbitForecast struct {
	star   *model.Star
	planet model.Planet // only the private orbital coordinates are used
	update int
}

func (o *probeOrbitForecast) advance(to int, remaining *int) (float64, float64, bool) {
	steps := max(0, to-o.update)
	if steps > *remaining {
		return 0, 0, false
	}
	*remaining -= steps
	var dx, dy float64
	// A planetary leg either uses a known stop or has a probe in its
	// system. Forecast from current coordinates, without querying whether
	// another race has separately explored the star.
	for ; o.update < to; o.update++ {
		x, y := planetOrbitDelta(o.star.Gravity, o.planet.XPos, o.planet.YPos)
		o.planet.XPos += x
		o.planet.YPos += y
		dx += x
		dy += y
	}
	return dx, dy, true
}

func probeAt(ship *model.Ship, at model.Place) bool {
	return ship.WhatOrbits == at.Level && ship.StOrbits == at.StarNum &&
		(at.Level != model.LevelPlan || ship.PNumOrbits == at.PlanetNum)
}

func orderProbeDestination(ship *model.Ship, at model.Place) {
	ship.WhatDest, ship.DestStar, ship.DestPNum, ship.DestShipNo = at.Level, at.StarNum, at.PlanetNum, 0
}

// forecastProbeLeg uses the same paid impulse step, orbit departure and
// Kepler motion as real movement. Forecast the scheduled cadence from the
// current (already advanced) turn. The second leg starts at the actual arrival
// coordinates on the following tick. Damage, radiation and cargo are held at
// current values except for fuel mass. Recheck on each real turn because
// later combat, repairs, schedule changes and stock movements are unknown.
func (s *State) forecastProbeLeg(start probeFlight, target model.Place, landingRange bool) (probeFlight, bool) {
	remaining := maxProbePlanningWork
	return s.forecastProbeLegWithin(start, target, landingRange, &remaining)
}

func (s *State) forecastProbeLegWithin(start probeFlight, target model.Place, landingRange bool, remaining *int) (probeFlight, bool) {
	moves := s.cfg.MovesPerUpdate
	ship := &start.ship
	speed := ship.OrderedSpeed()
	if moves <= 0 || speed == 0 || int(speed) >= len(speedConsts) || int(ship.StOrbits) >= len(s.stars) ||
		ship.WhatOrbits > model.LevelPlan || ship.Damage >= 100 || ship.Rad >= 100 ||
		(target.Level != model.LevelStar && target.Level != model.LevelPlan) {
		return probeFlight{}, false
	}
	if int(target.StarNum) >= len(s.stars) {
		return probeFlight{}, false
	}
	star := s.stars[target.StarNum]
	if star == nil || star.Number != target.StarNum {
		return probeFlight{}, false
	}
	track := func(starNum, planetNum uint8) *probeOrbitForecast {
		st := s.stars[starNum]
		p := s.planet(int(starNum), int(planetNum))
		if st == nil || p == nil {
			return nil
		}
		o := &probeOrbitForecast{star: st, planet: model.Planet{XPos: p.XPos, YPos: p.YPos}}
		if _, _, ok := o.advance((s.sched.numSegments+max(0, start.next-1))/moves, remaining); !ok {
			return nil
		}
		return o
	}
	var origin, goal *probeOrbitForecast
	if ship.WhatOrbits == model.LevelPlan {
		origin = track(ship.StOrbits, ship.PNumOrbits)
		if origin == nil {
			return probeFlight{}, false
		}
	}
	if target.Level == model.LevelPlan {
		if probeAt(ship, target) {
			goal = origin
		} else {
			goal = track(target.StarNum, target.PlanetNum)
		}
		if goal == nil {
			return probeFlight{}, false
		}
	}
	size := s.shipSize(ship)
	if size < 0 || size > math.MaxUint16 {
		return probeFlight{}, false
	}
	for range maxProbeLegTicks {
		if *remaining <= 0 {
			return probeFlight{}, false
		}
		*remaining--
		if start.next > 0 && size != int(ship.Size) {
			// The real ship pass refreshes design size after movement, and
			// the following turn's mass prepass sees that new size.
			before := s.getMass(ship)
			ship.Size = uint16(size)
			ship.Mass += s.getMass(ship) - before
		}
		u := (s.sched.numSegments + start.next) / moves
		if origin != nil {
			dx, dy, ok := origin.advance(u, remaining)
			if !ok {
				return probeFlight{}, false
			}
			if ship.WhatOrbits == model.LevelPlan {
				ship.XPos += dx
				ship.YPos += dy
			}
		}
		if goal != nil {
			if _, _, ok := goal.advance(u, remaining); !ok {
				return probeFlight{}, false
			}
		}
		level := target.Level
		x, y := star.XPos, star.YPos
		if goal != nil {
			if ship.WhatOrbits == model.LevelUniv || ship.StOrbits != target.StarNum {
				level = model.LevelStar
			} else {
				x += goal.planet.XPos
				y += goal.planet.YPos
			}
		}
		distance := math.Hypot(ship.XPos-x, ship.YPos-y)
		if landingRange && probeAt(ship, target) && distance <= s.cfg.DistToLand {
			return start, true
		}
		fuel := s.impulseFuel(ship)
		if !probeCanPay(ship.Fuel, fuel) || math.IsNaN(distance) || math.IsInf(distance, 0) {
			return probeFlight{}, false
		}
		s.useFuel(ship, fuel)
		s.advanceImpulseDestination(ship, int(level), int(target.StarNum), x, y, distance)
		oldOrbit := s.stars[ship.StOrbits]
		if oldOrbit != nil {
			var oldPlanet *model.Planet
			if origin != nil {
				oldPlanet = &origin.planet
			}
			s.leaveImpulseOrbit(ship, oldOrbit, oldPlanet)
		}
		start.next++
		distance = math.Hypot(ship.XPos-x, ship.YPos-y)
		if level == model.LevelStar && distance <= s.cfg.SystemSize*1.5 {
			ship.WhatOrbits, ship.StOrbits, ship.Protect.Planet = model.LevelStar, target.StarNum, false
			if target.Level == model.LevelStar {
				return start, true
			}
		} else if level == model.LevelPlan && distance <= s.cfg.PLOrbitSize {
			ship.WhatOrbits, ship.PNumOrbits = model.LevelPlan, target.PlanetNum
			origin = goal
			if !landingRange || distance <= s.cfg.DistToLand {
				return start, true
			}
		}
	}
	return probeFlight{}, false
}

func probeCanPay(available, cost float64) bool {
	return cost >= 0 && available >= cost && !math.IsInf(available, 0) && !math.IsInf(cost, 0)
}

// A stop is an explored colony with an owned usable surface sector. AP and
// stock may recover while the probe is en route or waiting. Neither they nor
// unobserved defenses are a structural test for a return to landing range.
func (s *State) probeRefuelPlanet(ship *model.Ship, race *model.Race, at model.Place) *model.Planet {
	if at.Level != model.LevelPlan || int(at.StarNum) >= len(s.stars) {
		return nil
	}
	st := s.stars[at.StarNum]
	player := race.PlayerNum
	if st == nil || st.Number != at.StarNum || at.PlanetNum >= st.NumPlanets ||
		!st.IsExplored(player) || shipMaxFuel(ship) < 1 ||
		model.Shipdata[ship.Type][model.AbilCanLand] == 0 || !speedRating(ship) || overloaded(ship) {
		return nil
	}
	pl := s.planet(int(at.StarNum), int(at.PlanetNum))
	if pl == nil || pl.StarNum != at.StarNum || pl.PlanetNum != at.PlanetNum ||
		!pl.Info[player-1].Explored || pl.Info[player-1].NumSectsOwned == 0 {
		return nil
	}
	for _, sector := range pl.Sectors {
		if int(sector.Owner) == player && sector.Condition != model.SectorWasted {
			return pl
		}
	}
	return nil
}

func (s *State) probeRefuelShortage(ship *model.Ship, at model.Place) string {
	star := s.stars[at.StarNum]
	planet := s.planet(int(at.StarNum), int(at.PlanetNum))
	info := planet.Info[ship.Owner-1]
	var shortages []string
	ap := uint16(2) // one to land, one to load fuel
	if ship.Docked {
		ap = 1
	} else {
		land := ship.Mass * s.gravityOf(planet) * s.cfg.LandGravMassFactor
		if !probeCanPay(ship.Fuel, land) {
			shortages = append(shortages, "insufficient fuel for landing")
		}
	}
	if uint16(star.AP[ship.Owner-1]) < ap {
		shortages = append(shortages, "waiting for stellar AP")
	}
	if info.Fuel == 0 {
		shortages = append(shortages, "waiting for owned fuel stock")
	}
	return strings.Join(shortages, ", ")
}

// A return proof reaches manual landing range with the landing fuel reserved.
// It does not promise a successful landing or make any fuel available.
func (s *State) probeReturnReserve(start probeFlight, at model.Place, pl *model.Planet, remaining *int) bool {
	end, ok := s.forecastProbeLegWithin(start, at, true, remaining)
	if !ok {
		return false
	}
	land := end.ship.Mass * s.gravityOf(pl) * s.cfg.LandGravMassFactor
	return probeCanPay(end.ship.Fuel, land)
}

type probeRefuelCandidate struct {
	at       model.Place
	planet   *model.Planet
	distance float64
	service  bool
	here     bool
}

func (s *State) findProbeRefuelStop(start probeFlight, race *model.Race) (model.Place, bool) {
	remaining := maxProbePlanningWork
	return s.findProbeRefuelStopWithin(start, race, &remaining)
}

func (s *State) findProbeRefuelStopWithin(start probeFlight, race *model.Race, remaining *int) (model.Place, bool) {
	sh := &start.ship
	speed := sh.OrderedSpeed()
	if speed == 0 || int(speed) >= len(speedConsts) || s.cfg.MovesPerUpdate <= 0 {
		return model.Place{}, false
	}
	// A deep-space leg can't reach a system outside this generous
	// envelope even with unlimited fuel and no orbit braking. The
	// actual planner still checks paid steps and landing reserve.
	envelope := s.cfg.SystemSize*1.5 + s.cfg.DistToLand +
		s.cfg.ShipMoveScale*(1-0.01*float64(sh.Rad))*(1-0.01*float64(sh.Damage))*
			speedConsts[speed]*moveConsts[model.LevelUniv]*maxProbeLegTicks/float64(s.cfg.MovesPerUpdate)
	var candidates []probeRefuelCandidate
	for _, st := range s.stars {
		if st == nil || !st.IsExplored(race.PlayerNum) {
			continue
		}
		d := math.Hypot(sh.XPos-st.XPos, sh.YPos-st.YPos)
		if !(d <= math.MaxFloat64) || (sh.WhatOrbits == model.LevelUniv && d > envelope) {
			continue
		}
		for n := uint8(0); n < st.NumPlanets; n++ {
			at := model.Place{Level: model.LevelPlan, StarNum: st.Number, PlanetNum: n}
			pl := s.probeRefuelPlanet(sh, race, at)
			if pl == nil {
				continue
			}
			distance := d
			if sh.WhatOrbits != model.LevelUniv && sh.StOrbits == st.Number {
				distance = math.Hypot(sh.XPos-(st.XPos+pl.XPos), sh.YPos-(st.YPos+pl.YPos))
			}
			candidates = append(candidates, probeRefuelCandidate{
				at: at, planet: pl, distance: distance,
				service: st.AP[race.PlayerNum-1] >= 2 && pl.Info[race.PlayerNum-1].Fuel > 0,
				here:    s.probeAtRefuelStop(sh, at),
			})
		}
	}
	// Prefer an already reached stop, then stocked stops with enough AP.
	// Nearest first is a search priority, not a fuel estimate. Stable order
	// breaks ties by star and orbit, even when available stock is zero.
	slices.SortStableFunc(candidates, func(a, b probeRefuelCandidate) int {
		if a.here != b.here {
			if a.here {
				return -1
			}
			return 1
		}
		if a.service != b.service {
			if a.service {
				return -1
			}
			return 1
		}
		return stdcmp.Compare(a.distance, b.distance)
	})
	for _, c := range candidates {
		if *remaining <= 0 {
			break
		}
		if s.probeReturnReserve(start, c.at, c.planet, remaining) {
			return c.at, true
		}
	}
	return model.Place{}, false
}

func (s *State) probeRefuelName(race int, at model.Place) string {
	if race < 1 || race > model.MaxPlayers || int(at.StarNum) >= len(s.stars) {
		return ""
	}
	st := s.stars[at.StarNum]
	if st == nil || st.Number != at.StarNum || at.PlanetNum >= st.NumPlanets || !st.IsExplored(race) {
		return ""
	}
	p := s.planet(int(at.StarNum), int(at.PlanetNum))
	if p == nil || !p.Info[race-1].Explored {
		return ""
	}
	return fmt.Sprintf("/%s/%s", st.Name, st.PlanetNames[at.PlanetNum])
}

func probeFuelPlace(ship *model.Ship) model.Place {
	if ship.ProbeOrder.Returning() {
		return model.Place{Level: model.LevelPlan, StarNum: ship.DestStar, PlanetNum: ship.DestPNum}
	}
	return model.Place{Level: model.LevelPlan, StarNum: ship.StOrbits, PlanetNum: ship.PNumOrbits}
}

func (s *State) probeAtRefuelStop(ship *model.Ship, at model.Place) bool {
	if int(at.StarNum) >= len(s.stars) || !probeAt(ship, at) {
		return false
	}
	st, p := s.stars[at.StarNum], s.planet(int(at.StarNum), int(at.PlanetNum))
	return st != nil && p != nil &&
		math.Hypot(ship.XPos-(st.XPos+p.XPos), ship.YPos-(st.YPos+p.YPos)) <= s.cfg.DistToLand
}

func (s *State) pauseProbeFuel(ship *model.Ship, at model.Place, waiting bool) {
	old := ship.ProbeOrder.FuelState
	orderProbeDestination(ship, model.Place{})
	ship.ProbeOrder.FuelState = model.ProbeStranded
	message := "paused automatic exploration: no reachable explored refueling stop could be confirmed. Checking for a safe hold on later turns."
	if waiting {
		ship.ProbeOrder.FuelState = model.ProbeRefueling
		message = fmt.Sprintf("waiting at %s. Land manually when safe. Loading fuel spends 1 stellar AP. If the load is deferred, retry after the next persisted turn. Reissue the exploration order after refueling.", s.probeRefuelName(int(ship.Owner), at))
	}
	if old != ship.ProbeOrder.FuelState {
		s.pushTelegram(int(ship.Owner), int(ship.Governor), fmt.Sprintf("Ship %d %s", ship.Number, message))
	}
}

func (s *State) returnExploringProbe(ship *model.Ship, race *model.Race, update bool) {
	start := probeFlight{ship: *ship}
	at := probeFuelPlace(ship)
	remaining := maxProbePlanningWork
	stable := false
	if ship.ProbeOrder.Returning() {
		if pl := s.probeRefuelPlanet(ship, race, at); pl != nil {
			stable = s.probeReturnReserve(start, at, pl, &remaining)
		}
	}
	if !stable {
		next, ok := s.findProbeRefuelStopWithin(start, race, &remaining)
		if !ok {
			s.pauseProbeFuel(ship, at, false)
			return
		}
		at = next
		if !s.probeAtRefuelStop(ship, at) {
			s.pushTelegram(int(ship.Owner), int(ship.Governor), fmt.Sprintf(
				"Ship %d returning to %s for manual refueling. Check owned stock and stellar AP before landing. Normal landing defenses apply.",
				ship.Number, s.probeRefuelName(race.PlayerNum, at)))
		}
	}
	if s.probeAtRefuelStop(ship, at) {
		s.pauseProbeFuel(ship, at, true)
		return
	}
	ship.ProbeOrder.FuelState = model.ProbeReturning
	orderProbeDestination(ship, at)
	s.moveShip(ship, update, true, false)
	if s.probeAtRefuelStop(ship, at) {
		s.pauseProbeFuel(ship, at, true)
	}
}
