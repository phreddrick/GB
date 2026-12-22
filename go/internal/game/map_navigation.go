package game

import (
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"
	"weak"

	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

// Ship numbers can be reused. Bind a read to this actor-owned record. A turn
// reload or replacement expires the reference; ordinary in-place orders do not.
type mapOrderRef struct {
	ship weak.Pointer[model.Ship]
	key  string
}

func (s *State) mapOrderKey(ship *model.Ship) string {
	if ref := s.mapOrderRefs[ship.Number]; ref.ship.Value() == ship {
		return ref.key
	}
	if s.mapOrderRefs == nil {
		s.mapOrderRefs = make(map[uint32]mapOrderRef)
	}
	// Bound retained records even if the live fleet shrinks between reads.
	if len(s.mapOrderRefs) > len(s.ships)+64 {
		for n, ref := range s.mapOrderRefs {
			if s.ships[n] == nil || s.ships[n] != ref.ship.Value() {
				delete(s.mapOrderRefs, n)
			}
		}
	}
	key := rand.Text()
	s.mapOrderRefs[ship.Number] = mapOrderRef{ship: weak.Make(ship), key: key}
	return key
}

func orderNeedsCrew(ship *model.Ship) bool {
	return ship.Type != model.OtypeTransDev && ship.Popn == 0 && shipMaxCrew(ship) > 0
}

func mapOrderEligible(ship *model.Ship) bool {
	return int(ship.Type) < len(model.Shipdata) && ship.Active && !ship.Docked && speedRating(ship) && !orderNeedsCrew(ship)
}

func setPlaceDestination(ship *model.Ship, place model.Place) {
	ship.StopProbeExploration()
	ship.WhatDest, ship.DestStar, ship.DestPNum = place.Level, place.StarNum, place.PlanetNum
}

// Map targets use the chart's zero-based star ID and optional one-based orbit.
// Never resolve a display name with the terminal's prefix matcher.
func (s *State) mapDestination(player int, target string) (model.Place, bool) {
	system, orbit, planetary := strings.Cut(target, "/")
	i, err := strconv.Atoi(system)
	if err != nil || strconv.Itoa(i) != system || i < 0 || i >= len(s.stars) {
		return model.Place{}, false
	}
	star := s.stars[i]
	if star == nil || int(star.Number) != i || !star.IsExplored(player) {
		return model.Place{}, false
	}
	place := model.Place{Level: model.LevelStar, StarNum: star.Number}
	if planetary {
		n, err := strconv.Atoi(orbit)
		if err != nil || strconv.Itoa(n) != orbit || n < 1 || n > model.MaxPlanets || s.planetAtOrbit(star, n-1) == nil {
			return model.Place{}, false
		}
		place.Level, place.PlanetNum = model.LevelPlan, uint8(n-1)
	}
	return place, true
}

// Scope, build and ship-origin checks require an explored planet. A flight
// destination only requires a valid orbit in an explored system.
func (s *State) exploredMapPlace(player int, target string) (model.Place, bool) {
	place, ok := s.mapDestination(player, target)
	if ok && place.Level == model.LevelPlan {
		ok = s.exploredPlanet(player, s.stars[place.StarNum], int(place.PlanetNum)) != nil
	}
	return place, ok
}

// Actor command, admitted on the ordinary browser command session. Match the
// selected exterior location again because the view can be older than a turn.
func (s *State) mapNavigationOrder(p, g int, args []string, sess gbnet.Responder) {
	if len(args) != 6 || (args[3] != "destination" && args[3] != "start" && args[3] != "explore") {
		_ = sess.Send("Invalid map navigation order.\n")
		return
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(args[0], "#"), 10, 32)
	ship := s.ships[uint32(n)]
	if err != nil || args[0] != fmt.Sprintf("#%d", n) ||
		!visibleMapShip(gbnet.Identity{PlayerNum: p, Governor: g}, uint32(n), ship, s.heldMapShips()) || !mapOrderEligible(ship) {
		_ = sess.Send("Ship unavailable for map orders. Refresh the map.\n")
		return
	}
	ref := s.mapOrderRefs[ship.Number]
	if ref.ship.Value() != ship || ref.key != args[5] {
		_ = sess.Send("Ship selection expired. Refresh and select the ship again.\n")
		return
	}
	origin := args[2]
	inSpace := origin == "space" && ship.WhatOrbits == model.LevelUniv
	if !inSpace {
		place, ok := s.exploredMapPlace(p, origin)
		if !ok || ship.WhatOrbits != place.Level || ship.StOrbits != place.StarNum ||
			(place.Level == model.LevelPlan && ship.PNumOrbits != place.PlanetNum) {
			_ = sess.Send("Ship unavailable at the selected location. Refresh the map.\n")
			return
		}
	}
	if args[3] == "explore" {
		mode, ok := parseProbeMode(args[4])
		if !ok {
			_ = sess.Send("Invalid map exploration mode.\n")
			return
		}
		s.setProbeExploration(p, g, ship.Number, mode, sess)
		return
	}
	dest, ok := s.mapDestination(p, args[4])
	if !ok {
		_ = sess.Send("Destination unavailable. Refresh the map.\n")
		return
	}
	next := *ship
	if args[3] == "start" {
		if ship.ProbeOrder.Mode != model.ProbeOff {
			_ = sess.Send("Set a manual destination or turn probe exploration off first.\n")
			return
		}
		if ship.Speed != 0 || ship.WhatDest != dest.Level || ship.DestStar != dest.StarNum || (dest.Level == model.LevelPlan && ship.DestPNum != dest.PlanetNum) {
			_ = sess.Send("Speed unchanged. Starting requires speed zero and the selected destination already set.\n")
			return
		}
		next.Speed = 1
	} else {
		setPlaceDestination(&next, dest)
	}
	next.Notified = false
	if err := s.store.PutShip(&next); err != nil {
		_ = sess.Send("Could not save the map order.\n")
		return
	}
	*ship = next
	sendf(sess, "#%d destination %s (map %s); speed %d.\n", n, s.dispplace(dest), args[4], ship.Speed)
	switch {
	case ship.HyperDrive.On:
		_ = sess.Send("Hyperdrive orders remain active.\n")
	case ship.Navigate.On:
		_ = sess.Send("Bearing navigation remains active and takes precedence over this destination.\n")
	}
}
