package commandrules

import (
	"errors"
	"math"

	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/model"
)

var ErrSurfaceLandInput = errors.New("inconsistent or ineligible surface landing")

// SurfaceLand is one ordinary, undamaged Shuttle or Space Probe landing
// without defensive fire or a crash. Race slots relevant to defense or the sector warning are
// supplied as witnesses, including nil for an absent race.
type SurfaceLand struct {
	Player, Governor int
	Selected         uint32
	Scope            model.Directory
	X, Y             int
	Race             *model.Race
	Star             *model.Star
	Planet           *model.Planet
	Orbit            []*model.Ship
	Neighbors        [model.MaxPlayers]*model.Race
}

type SurfaceLandChange struct {
	Star              *model.Star
	Ship              *model.Ship
	Gravity, Distance float64
}

func LandingBatteryReady(info model.PlInfo) bool {
	return info.Popn != 0 && info.Guns != 0 && info.Destruct != 0
}

// LandingRaceIDs returns all foreign race rows relevant to this safe landing.
// The planet and coordinates must already have been validated.
func LandingRaceIDs(in SurfaceLand, defense bool) []int {
	sector := in.Planet.SectorAt(in.X, in.Y)
	var ids []int
	for i, info := range in.Planet.Info {
		id := i + 1
		if id != in.Player && ((defense && LandingBatteryReady(info)) ||
			(int(sector.Owner) == id && sector.Condition != model.SectorWasted)) {
			ids = append(ids, id)
		}
	}
	return ids
}

// SupportsSurfaceLand reports which hulls share the checked surface landing.
func SupportsSurfaceLand(kind model.ShipType) bool {
	return kind == model.StypeShuttle || kind == model.OtypeProbe
}

func PlanSurfaceLand(in SurfaceLand, cfg *config.Config) (SurfaceLandChange, error) {
	bad := ErrSurfaceLandInput
	var out SurfaceLandChange
	st, pl, race := in.Star, in.Planet, in.Race
	if cfg == nil || in.Player < 1 || in.Player > model.MaxPlayers || in.Governor < 0 || in.Governor > model.MaxGovernors ||
		race == nil || race.PlayerNum != in.Player || race.God || FactoryBuildChain(st, pl, in.Orbit) != nil {
		return out, bad
	}
	if in.Scope.Level != model.LevelPlan || in.Scope.StarNum != st.Number || in.Scope.PlanetNum != pl.PlanetNum ||
		in.X < 0 || in.X >= int(pl.MaxX) || in.Y < 0 || in.Y >= int(pl.MaxY) || st.AP[in.Player-1] == 0 {
		return out, bad
	}
	var sh *model.Ship
	for _, member := range in.Orbit {
		if member.Number == in.Selected {
			sh = member
			break
		}
	}
	if sh == nil || !sh.Alive || int(sh.Owner) != in.Player || !SupportsSurfaceLand(sh.Type) ||
		sh.Docked || sh.Ships != 0 || sh.Hanger != 0 || sh.Damage != 0 || sh.WhatDest > model.LevelShip ||
		model.Shipdata[sh.Type][model.AbilCanLand] == 0 || model.Shipdata[sh.Type][model.AbilSpeed] == 0 ||
		sh.Resource > sh.MaxResource || sh.Destruct > sh.MaxDestruct || sh.Fuel > float64(sh.MaxFuel) ||
		int(sh.Popn)+int(sh.Troops) > int(sh.MaxCrew) {
		return out, bad
	}
	for _, id := range LandingRaceIDs(in, cfg.Defense) {
		other := in.Neighbors[id-1]
		if other != nil && (other.PlayerNum != id ||
			(cfg.Defense && LandingBatteryReady(pl.Info[id-1]) && other.IsAtWar(in.Player))) {
			return out, bad
		}
	}
	gravity := float64(pl.MaxX) * float64(pl.MaxY) * cfg.GravFactor
	fuel := sh.Mass * gravity * cfg.LandGravMassFactor
	x, y := st.XPos+pl.XPos, st.YPos+pl.YPos
	dx, dy := sh.XPos-x, sh.YPos-y
	distance := math.Sqrt(dx*dx + dy*dy)
	if !finiteCargoMass(gravity) || !finiteCargoMass(fuel) || !finiteCargoMass(sh.Fuel) ||
		!finiteCargoMass(sh.Mass) || !finiteCargoMass(cfg.MassFuel) || !finiteCargoMass(distance) ||
		!finiteCargoMass(cfg.DistToLand) || distance > cfg.DistToLand || sh.Fuel < fuel {
		return out, bad
	}

	nextShip, nextStar := *sh, *st
	nextShip.LandX, nextShip.LandY = uint8(in.X), uint8(in.Y) //nolint:gosec // Checked against uint8 planet dimensions.
	nextShip.XPos, nextShip.YPos = x, y
	nextShip.Fuel -= fuel
	nextShip.Mass -= fuel * cfg.MassFuel
	if !finiteCargoMass(nextShip.Mass) {
		return out, bad
	}
	nextShip.Docked = true
	nextShip.WhatDest, nextShip.DestStar, nextShip.DestPNum = model.LevelPlan, sh.StOrbits, sh.PNumOrbits
	nextStar.AP[in.Player-1]--
	return SurfaceLandChange{Star: &nextStar, Ship: &nextShip, Gravity: gravity, Distance: distance}, nil
}
