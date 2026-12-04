package game

import (
	"slices"

	"github.com/phreddrick/GB/go/internal/model"
)

// shipPinsBeforeReload preserves in-memory references that the legacy ship
// reload would otherwise discard. Current durable links are checked after
// rebuilding the proposed world, when an obsolete orbit link may be gone.
func (s *State) shipPinsBeforeReload(loaded map[uint32]*model.Ship) map[uint32]bool {
	pins := make(map[uint32]bool)
	for _, governors := range s.dirs {
		for _, dir := range governors {
			if dir.ShipNo != 0 {
				pins[dir.ShipNo] = true
			}
		}
	}
	for n, old := range s.ships {
		if old == nil {
			continue
		}
		refs := old.ShipNumberReferences()
		if current := loaded[n]; current != nil && slices.Equal(refs, current.ShipNumberReferences()) {
			continue
		}
		for _, ref := range refs {
			if ref != 0 {
				pins[ref] = true
			}
		}
	}
	return pins
}

func (s *State) liveShipNumberPinned(n uint32) bool {
	_, cached := s.ships[n]
	if cached || s.turnAlloc.shipPins[n] || s.sdata != nil && s.sdata.Ships == n {
		return true
	}
	for _, governors := range s.dirs {
		for _, dir := range governors {
			if dir.ShipNo == n {
				return true
			}
		}
	}
	for _, ship := range s.ships {
		if ship != nil && slices.Contains(ship.ShipNumberReferences(), n) {
			return true
		}
	}
	for _, star := range s.stars {
		if star != nil && star.Ships == n {
			return true
		}
	}
	for _, local := range s.planets {
		for _, planet := range local {
			if planet != nil && planet.Ships == n {
				return true
			}
		}
	}
	for _, race := range s.races {
		if race != nil && race.GovShip == n {
			return true
		}
	}
	return false
}
