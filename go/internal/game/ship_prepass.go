package game

import (
	"fmt"
	"math"
	"slices"

	"github.com/phreddrick/GB/go/internal/model"
)

// prepareShipMassAndOwnership mirrors the ascending-ID domass/doown loop in
// doturn.c. The calculations use the turn's ship array and perform no writes.
func (s *State) prepareShipMassAndOwnership() error {
	numbers := make([]uint32, 0, len(s.ships))
	for n, ship := range s.ships {
		if ship != nil {
			numbers = append(numbers, n)
		}
	}
	slices.Sort(numbers)

	holds := make(map[uint32][]*model.Ship)
	linked := make(map[uint32]bool)
	for _, n := range numbers {
		for id := s.ships[n].Ships; id != 0; {
			child := s.ships[id]
			// A stale pointer can refer to an exterior ship or a recycled
			// number. Only a matching containment record establishes a
			// hold link. The existing orbit rebuild still repairs lists.
			if child == nil || child.WhatOrbits != model.LevelShip || child.DestShipNo != n {
				break
			}
			if linked[id] {
				return fmt.Errorf("cyclic hold list on ship %d at ship %d", n, id)
			}
			linked[id] = true
			holds[n] = append(holds[n], child)
			id = child.NextShip
		}
	}

	path := make(map[uint32]bool)
	for _, n := range numbers {
		ship := s.ships[n]
		if !ship.Alive {
			continue
		}
		if err := s.doMass(ship, holds, path); err != nil {
			return err
		}
		doOwn(ship, holds)
	}
	return nil
}

// doMass computes loaded mass recursively in list order, with hangar usage
// counting only each immediate child's size. Each ship contributes the mass
// of its then-current owner, as in domass in doship.c.
func (s *State) doMass(ship *model.Ship, holds map[uint32][]*model.Ship, path map[uint32]bool) error {
	if path[ship.Number] {
		return fmt.Errorf("cyclic containment at ship %d", ship.Number)
	}
	path[ship.Number] = true
	var occupied uint64
	ship.Mass = 0
	for _, child := range holds[ship.Number] {
		if err := s.doMass(child, holds, path); err != nil {
			return err
		}
		ship.Mass += child.Mass
		occupied += uint64(child.Size)
	}
	// Preserve an overloaded hold when the stored size cannot represent
	// its contents. The later orbit rebuild likewise avoids wrapping it.
	ship.Hanger = math.MaxUint16
	if occupied <= math.MaxUint16 {
		ship.Hanger = uint16(occupied)
	}
	ship.Mass += s.getMass(ship)
	if race := s.raceByNum(int(ship.Owner)); race != nil {
		ship.Mass += (float64(ship.Popn) + float64(ship.Troops)) * race.Mass
	}
	ship.Mass += float64(ship.Destruct) * s.cfg.MassDestruct
	ship.Mass += ship.Fuel * s.cfg.MassFuel
	ship.Mass += float64(ship.Resource) * s.cfg.MassResource
	delete(path, ship.Number)
	return nil
}

// doOwn follows the original C post-order transfer. A nested carrier's
// descendants can retain their prior authority until that carrier's own
// visit, which also depends on its ship number relative to its holder.
func doOwn(ship *model.Ship, holds map[uint32][]*model.Ship) {
	for _, child := range holds[ship.Number] {
		doOwn(child, holds)
		child.Owner = ship.Owner
		child.Governor = ship.Governor
	}
}
