package commandrules

import (
	"fmt"
	"math"

	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/model"
)

// FactoryShuttleBuild is ordinary one- or two-Shuttle production from an
// eligible landed factory. The factory, star and orbit are read-only inputs.
type FactoryShuttleBuild struct {
	Player, Governor, Count int
	Scope                   model.Directory
	Race                    *model.Race
	Star                    *model.Star
	Planet                  *model.Planet
	Orbit                   []*model.Ship
}

type FactoryShuttleChange struct {
	Ships  []*model.Ship
	Planet *model.Planet
	Notice string
}

func (in FactoryShuttleBuild) design(cfg *config.Config) (*model.Ship, model.Ship, error) {
	var child model.Ship
	p, g, r := in.Player, in.Governor, in.Race
	if cfg == nil || p < 1 || p > model.MaxPlayers || g < 0 || g > model.MaxGovernors || in.Count < 1 || in.Count > 2 ||
		r == nil || r.PlayerNum != p || r.God || in.Scope.Level != model.LevelShip || FactoryBuildChain(in.Star, in.Planet, in.Orbit) != nil {
		return nil, child, ErrFactoryBuildInput
	}
	var f *model.Ship
	for _, sh := range in.Orbit {
		if sh.Number == in.Scope.ShipNo {
			f = sh
			break
		}
	}
	if f == nil || f.Type != model.OtypeFactory || f.BuildType != uint16(model.StypeShuttle) || !f.Docked ||
		f.WhatDest != model.LevelPlan || f.DestStar != f.StOrbits || f.DestPNum != f.PNumOrbits {
		return nil, child, ErrFactoryBuildInput
	}
	if int(f.Owner) != p || !f.Alive || !f.Active || !f.On || f.Popn == 0 || f.Damage != 0 || r.Dissolved || !r.Governor[g].Active {
		return nil, child, &FactoryBuildRefusal{"You can't build here.\n"}
	}
	// Factory production requires both C testship authority and the
	// can_build_at_planet site permissions.
	if g != 0 && int(f.Governor) != g {
		return nil, child, &FactoryBuildRefusal{"You don't govern this factory.\n"}
	}
	if in.Planet.SlavedTo != 0 && int(in.Planet.SlavedTo) != p {
		return nil, child, &FactoryBuildRefusal{fmt.Sprintf("This planet is enslaved by player %d.\n", in.Planet.SlavedTo)}
	}
	if g != 0 && int(in.Star.Governor[p-1]) != g {
		return nil, child, &FactoryBuildRefusal{"You are not authorized in this system.\n"}
	}
	sd := model.Shipdata[model.StypeShuttle]
	if sd[model.AbilBuild]&model.Shipdata[model.OtypeFactory][model.AbilConstruct] == 0 {
		return nil, child, &FactoryBuildRefusal{"This ship type cannot be built by a Factory.\n"}
	}
	tech := DesignComplexity(f, sd)
	if !finiteCargoMass(tech) || !finiteCargoMass(r.Tech) || !finiteCargoMass(r.Mass) || !finiteCargoMass(cfg.MassFuel) ||
		!finite(in.Star.XPos+in.Planet.XPos) || !finite(in.Star.YPos+in.Planet.YPos) {
		return nil, child, ErrFactoryBuildInput
	}
	if tech > r.Tech {
		return nil, child, &FactoryBuildRefusal{fmt.Sprintf("You are not advanced enough to build this ship.\n%.1f engineering technology needed. You have %.1f.\n", tech, r.Tech)}
	}
	sec := in.Planet.SectorAt(int(f.LandX), int(f.LandY))
	switch {
	case sec.Popn == 0:
		return nil, child, &FactoryBuildRefusal{"You have no more civs in the sector!\n"}
	case sec.Condition == model.SectorWasted:
		return nil, child, &FactoryBuildRefusal{"You can't build on wasted sectors.\n"}
	case int(sec.Owner) != p:
		return nil, child, &FactoryBuildRefusal{"You don't own that sector.\n"}
	}
	child = FactoryProductTemplate(f)
	child.Type = model.StypeShuttle
	size, damage := DesignSize(cfg, &child), sd[model.AbilDamage]
	if size < 0 || size < int(child.MaxHanger) || size > math.MaxUint16 || child.BuildCost == 0 ||
		child.MaxSpeed > math.MaxUint8 || damage < 0 || damage > math.MaxUint8 {
		return nil, child, ErrFactoryBuildInput
	}
	child.Size = uint16(size)
	child.BaseMass = DesignMass(cfg, &child)
	child.Mass = child.BaseMass
	if !finiteCargoMass(child.Mass) {
		return nil, child, ErrFactoryBuildInput
	}
	child.Owner, child.Governor = uint8(p), uint8(g)
	child.Speed, child.Damage = uint8(child.MaxSpeed), uint8(damage)
	return f, child, nil
}

func (in FactoryShuttleBuild) affordable(design model.Ship) int {
	return min(in.Count, int(in.Planet.Info[in.Player-1].Resource/design.BuildCost))
}

func (in FactoryShuttleBuild) Affordable(cfg *config.Config) (int, error) {
	_, design, err := in.design(cfg)
	if err != nil {
		return 0, err
	}
	return in.affordable(design), nil
}

// PlanFactoryShuttleBuild preserves the affordable prefix and one initial
// site check. Later hulls load only what is left after previous hulls.
func PlanFactoryShuttleBuild(in FactoryShuttleBuild, ids []uint32, cfg *config.Config) (FactoryShuttleChange, error) {
	var out FactoryShuttleChange
	f, design, err := in.design(cfg)
	if err != nil {
		return out, err
	}
	count := in.affordable(design)
	if len(ids) != count {
		return out, ErrFactoryBuildInput
	}
	if count < in.Count {
		out.Notice = fmt.Sprintf("You need %dr to construct this ship.\n", design.BuildCost)
	}
	if count == 0 {
		return out, nil
	}
	pl := *in.Planet
	pl.Sectors = append([]model.Sector(nil), in.Planet.Sectors...)
	stock := &pl.Info[in.Player-1]
	autoload := in.Race.Governor[in.Governor].Toggle.AutoLoad
	if autoload {
		// Use the same coherent population precondition as checked direct
		// factory construction. Do not reconcile unrelated old totals.
		totals, population, _, err := assaultTotals(in.Planet)
		if err != nil {
			return out, err
		}
		counted := totals[in.Player-1]
		if pl.Popn != population || stock.Popn != counted.Popn || stock.NumSectsOwned != counted.NumSectsOwned || stock.MobPoints != counted.MobPoints {
			return out, &FactoryBuildRefusal{"Factory autoload refused: planet population or ownership totals disagree with its sectors.\n"}
		}
	}
	used := map[uint32]bool{0: true}
	for _, sh := range in.Orbit {
		used[sh.Number] = true
	}
	for _, id := range ids {
		if used[id] {
			return FactoryShuttleChange{}, ErrFactoryBuildInput
		}
		used[id] = true
		child := design
		child.Number, child.Tech, child.Class = id, in.Race.Tech, "Standard"
		child.Alive, child.Active, child.Docked = true, true, true
		child.WhatOrbits, child.WhatDest = model.LevelPlan, model.LevelPlan
		child.StOrbits, child.DestStar = pl.StarNum, pl.StarNum
		child.PNumOrbits, child.DestPNum = pl.PlanetNum, pl.PlanetNum
		child.LandX, child.LandY = f.LandX, f.LandY
		child.XPos, child.YPos = in.Star.XPos+pl.XPos, in.Star.YPos+pl.YPos
		child.Protect.Self, child.Retaliate = child.Guns != 0, child.Primary
		if autoload {
			load, err := PlanPopulation(&child, nil, &pl, in.Race, PopulationRequest{Commodity: 'c'})
			if err != nil {
				return FactoryShuttleChange{}, err
			}
			child.Popn, child.Mass = load.Selected, load.SelectedMass
			*pl.SectorAt(int(f.LandX), int(f.LandY)) = load.Sector
			*stock, pl.Popn = load.Info, load.PlanetPopn
			fuel := min(child.MaxFuel, stock.Fuel)
			child.Fuel = float64(fuel)
			child.Mass += child.Fuel * cfg.MassFuel
			stock.Fuel -= fuel
		}
		if !finiteCargoMass(child.Mass) {
			return FactoryShuttleChange{}, ErrFactoryBuildInput
		}
		stock.Resource -= child.BuildCost
		child.NextShip, pl.Ships = pl.Ships, id
		out.Ships = append(out.Ships, &child)
	}
	out.Planet = &pl
	return out, nil
}
