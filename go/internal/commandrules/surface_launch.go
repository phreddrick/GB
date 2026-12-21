package commandrules

import (
	"errors"
	"math"

	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/model"
)

var (
	ErrSurfaceLaunchInput = errors.New("inconsistent surface launch context")
	ErrSurfaceOverloaded  = errors.New("ship is too overloaded to launch")
	ErrSurfaceNoAP        = errors.New("not enough AP to launch")
)

// SurfaceLaunch describes one numeric Shuttle or Space Probe selection. The directory is
// witnessed by the caller, but does not constrain explicit-ID ship selection.
// Offsets are sampled once by the actor, and rechecked by the store planner.
type SurfaceLaunch struct {
	Player, Governor int
	Selected         uint32
	Race             *model.Race
	Star             *model.Star
	Planet           *model.Planet
	Orbit            []*model.Ship
	OffsetX, OffsetY float64
}

type SurfaceLaunchChange struct {
	Star          *model.Star
	Ship          *model.Ship // nil for an insufficient-fuel AP-only result
	Explore       bool
	Gravity, Fuel float64
}

// SupportsSurfaceLaunch reports which hulls share the checked surface launch.
func SupportsSurfaceLaunch(kind model.ShipType) bool {
	return kind == model.StypeShuttle || kind == model.OtypeProbe
}

func PlanSurfaceLaunch(in SurfaceLaunch, cfg *config.Config) (SurfaceLaunchChange, error) {
	var out SurfaceLaunchChange
	if cfg == nil || in.Player < 1 || in.Player > model.MaxPlayers || in.Governor < 0 || in.Governor > model.MaxGovernors ||
		in.Race == nil || in.Race.PlayerNum != in.Player || in.Race.God ||
		FactoryBuildChain(in.Star, in.Planet, in.Orbit) != nil {
		return out, ErrSurfaceLaunchInput
	}
	var sh *model.Ship
	for _, member := range in.Orbit {
		if member.Number == in.Selected {
			sh = member
			break
		}
	}
	// Numeric legacy selection checks race ownership but not assignment to
	// the issuing governor. A peer destination belongs to the old route.
	if sh == nil || !sh.Alive || int(sh.Owner) != in.Player || !SupportsSurfaceLaunch(sh.Type) ||
		!sh.Docked || sh.WhatDest >= model.LevelShip || sh.Ships != 0 || sh.Hanger != 0 {
		return out, ErrSurfaceLaunchInput
	}
	if sh.Resource > sh.MaxResource {
		return out, ErrSurfaceOverloaded
	}
	st := *in.Star
	if st.AP[in.Player-1] == 0 {
		return out, ErrSurfaceNoAP
	}
	gravity := float64(in.Planet.MaxX) * float64(in.Planet.MaxY) * cfg.GravFactor
	fuel := gravity * sh.Mass * cfg.LaunchGravMassFactor
	if !finiteCargoMass(gravity) || !finiteCargoMass(fuel) || !finiteCargoMass(sh.Fuel) ||
		!finiteCargoMass(sh.Mass) || !finiteCargoMass(cfg.MassFuel) {
		return out, ErrSurfaceLaunchInput
	}
	st.AP[in.Player-1]--
	out = SurfaceLaunchChange{Star: &st, Gravity: gravity, Fuel: fuel}
	if sh.Fuel < fuel {
		if in.OffsetX != 0 || in.OffsetY != 0 {
			return SurfaceLaunchChange{}, ErrSurfaceLaunchInput
		}
		return out, nil
	}
	limit := cfg.DistToLand / 4.0
	if !finiteCargoMass(limit) || !finiteCargoMass(limit-math.Abs(in.OffsetX)) || !finiteCargoMass(limit-math.Abs(in.OffsetY)) {
		return SurfaceLaunchChange{}, ErrSurfaceLaunchInput
	}
	next := *sh
	next.Fuel -= fuel
	next.Mass -= fuel * cfg.MassFuel
	next.Docked, next.WhatDest, next.Notified = false, model.LevelUniv, false
	next.XPos = in.Star.XPos + in.Planet.XPos + in.OffsetX
	next.YPos = in.Star.YPos + in.Planet.YPos + in.OffsetY
	if !finiteCargoMass(next.Mass) || !finiteCargoMass(math.Abs(next.XPos)) || !finiteCargoMass(math.Abs(next.YPos)) {
		return SurfaceLaunchChange{}, ErrSurfaceLaunchInput
	}
	out.Ship, out.Explore = &next, !in.Planet.Explored
	return out, nil
}

// ShipListRoot identifies the owner of one actual list. Advisory destinations
// do not own ships. Inspect inbound NextShip edges to find every root reaching
// the selection, including aliases entering before its immediate predecessor.
type ShipListRoot struct {
	Level, Star, Planet uint8
	Holder              uint32
}

// SurfaceMembership records both lists pointing to the selected ship and
// children declaring it as their physical container. A partial legacy save
// can persist a child before changing its parent's otherwise empty hold.
type SurfaceMembership struct {
	Roots             []ShipListRoot
	Children          []uint32
	SharedPredecessor bool
}

// ShipListMembership finds the union of roots reaching a checked set of
// ships. It also reports any member with more than one incoming ship link.
func ShipListMembership(selected map[uint32]bool, links map[uint32]uint32, heads map[ShipListRoot]uint32) ([]ShipListRoot, bool) {
	incoming := make(map[uint32][]uint32)
	for id, next := range links {
		if next != 0 {
			incoming[next] = append(incoming[next], id)
		}
	}
	reaches := make(map[uint32]bool, len(selected))
	queue := make([]uint32, 0, len(selected))
	shared := false
	for id := range selected {
		reaches[id] = true
		queue = append(queue, id)
		shared = shared || len(incoming[id]) > 1
	}
	for i := 0; i < len(queue); i++ {
		for _, n := range incoming[queue[i]] {
			if !reaches[n] {
				reaches[n] = true
				queue = append(queue, n)
			}
		}
	}
	var roots []ShipListRoot
	for root, head := range heads {
		if reaches[head] {
			roots = append(roots, root)
		}
	}
	return roots, shared
}
