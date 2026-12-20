package commandrules

import (
	"fmt"
	"math"

	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/model"
)

// SurfaceProbeBuild is the bounded ordinary planet build. The star (including
// AP), race, and full existing orbit are read-only construction witnesses.
type SurfaceProbeBuild struct {
	Player, Governor, X, Y, Count int
	Scope                         model.Directory
	Race                          *model.Race
	Star                          *model.Star
	Planet                        *model.Planet
	Orbit                         []*model.Ship
}

type SurfaceProbeChange struct {
	Ships  []*model.Ship
	Planet *model.Planet
	Notice string
}

func (in SurfaceProbeBuild) design(cfg *config.Config) (*model.Ship, error) {
	p, g, r, st, pl := in.Player, in.Governor, in.Race, in.Star, in.Planet
	if cfg == nil || in.Count < 1 || in.Count > 2 || p < 1 || p > model.MaxPlayers || g < 0 || g > model.MaxGovernors ||
		r == nil || r.PlayerNum != p || r.God || FactoryBuildChain(st, pl, in.Orbit) != nil ||
		in.Scope.Level != model.LevelPlan || in.Scope.StarNum != pl.StarNum || in.Scope.PlanetNum != pl.PlanetNum {
		return nil, ErrFactoryBuildInput
	}
	if r.Dissolved || !r.Governor[g].Active {
		return nil, &FactoryBuildRefusal{"You are not authorized to build.\n"}
	}
	sd := model.Shipdata[model.OtypeProbe]
	if !finiteCargoMass(r.Tech) || !finiteCargoMass(cfg.MassFuel) || !finite(st.XPos+pl.XPos) || !finite(st.YPos+pl.YPos) {
		return nil, ErrFactoryBuildInput
	}
	if tech := float64(sd[model.AbilTech]); r.Tech < tech {
		return nil, &FactoryBuildRefusal{fmt.Sprintf("You are not advanced enough to build this ship.\n%.1f engineering technology needed. You have %.1f.\n", tech, r.Tech)}
	}
	if pl.SlavedTo != 0 && int(pl.SlavedTo) != p {
		return nil, &FactoryBuildRefusal{fmt.Sprintf("This planet is enslaved by player %d.\n", pl.SlavedTo)}
	}
	if g != 0 && int(st.Governor[p-1]) != g {
		return nil, &FactoryBuildRefusal{"You are not authorized in this system.\n"}
	}
	if in.X < 0 || in.Y < 0 || in.X > math.MaxUint8 || in.Y > math.MaxUint8 || in.X >= int(pl.MaxX) || in.Y >= int(pl.MaxY) {
		return nil, &FactoryBuildRefusal{"Illegal sector.\n"}
	}
	sec := pl.SectorAt(in.X, in.Y)
	switch {
	case sec.Popn == 0:
		return nil, &FactoryBuildRefusal{"You have no more civs in the sector!\n"}
	case sec.Condition == model.SectorWasted:
		return nil, &FactoryBuildRefusal{"You can't build on wasted sectors.\n"}
	case int(sec.Owner) != p:
		return nil, &FactoryBuildRefusal{"You don't own that sector.\n"}
	}
	sh, err := constructionDesign(cfg, r, model.OtypeProbe)
	// This rule is closed to the programmed, ordinary, robotic surface Probe.
	if err != nil || sd[model.AbilProgrammd] == 0 || sd[model.AbilGod] != 0 || sd[model.AbilBuild]&1 == 0 ||
		sh.BuildCost == 0 || sh.MaxCrew != 0 || !finiteCargoMass(sh.BaseMass) {
		return nil, ErrFactoryBuildInput
	}
	damage := sd[model.AbilDamage]
	if sh.MaxSpeed > math.MaxUint8 || damage < 0 || damage > math.MaxUint8 {
		return nil, ErrFactoryBuildInput
	}
	sh.Owner, sh.Governor = uint8(p), uint8(g)
	sh.LandX, sh.LandY = uint8(in.X), uint8(in.Y)
	sh.Speed, sh.Damage = uint8(sh.MaxSpeed), uint8(damage)
	return sh, nil
}

func (in SurfaceProbeBuild) affordable(design *model.Ship) int {
	return min(in.Count, int(in.Planet.Info[in.Player-1].Resource/design.BuildCost))
}

func (in SurfaceProbeBuild) Affordable(cfg *config.Config) (int, error) {
	design, err := in.design(cfg)
	if err != nil {
		return 0, err
	}
	return in.affordable(design), nil
}

// PlanSurfaceProbeBuild derives the complete affordable prefix as one change.
// Legacy autoload takes remaining fuel in build order. Probes have no crew
// capacity, so the required inhabited sector and its population stay intact.
func PlanSurfaceProbeBuild(in SurfaceProbeBuild, numbers []uint32, cfg *config.Config) (SurfaceProbeChange, error) {
	var out SurfaceProbeChange
	design, err := in.design(cfg)
	if err != nil {
		return out, err
	}
	count := in.affordable(design)
	if len(numbers) != count {
		return out, ErrFactoryBuildInput
	}
	if count < in.Count {
		out.Notice = fmt.Sprintf("You need %dr to construct this ship.\n", design.BuildCost)
	}
	if count == 0 {
		return out, nil
	}
	planet := *in.Planet
	planet.Sectors = append([]model.Sector(nil), in.Planet.Sectors...)
	stock := &planet.Info[in.Player-1]
	used := map[uint32]bool{0: true}
	for _, sh := range in.Orbit {
		used[sh.Number] = true
	}
	for _, id := range numbers {
		if used[id] {
			return SurfaceProbeChange{}, ErrFactoryBuildInput
		}
		used[id] = true
		child := *design
		child.Number = id
		child.Tech, child.Class = in.Race.Tech, "Standard"
		child.Alive, child.Active, child.Docked = true, true, true
		child.WhatOrbits, child.WhatDest = model.LevelPlan, model.LevelPlan
		child.StOrbits, child.DestStar = planet.StarNum, planet.StarNum
		child.PNumOrbits, child.DestPNum = planet.PlanetNum, planet.PlanetNum
		child.XPos, child.YPos = in.Star.XPos+planet.XPos, in.Star.YPos+planet.YPos
		child.Protect.Self, child.Retaliate = child.Guns != 0, child.Primary
		if in.Race.Governor[in.Governor].Toggle.AutoLoad {
			fuel := min(child.MaxFuel, stock.Fuel)
			child.Fuel = float64(fuel)
			stock.Fuel -= fuel
		}
		child.Mass = child.BaseMass + child.Fuel*cfg.MassFuel
		if !finiteCargoMass(child.Mass) {
			return SurfaceProbeChange{}, ErrFactoryBuildInput
		}
		stock.Resource -= child.BuildCost
		child.NextShip, planet.Ships = planet.Ships, id
		out.Ships = append(out.Ships, &child)
	}
	out.Planet = &planet
	return out, nil
}
