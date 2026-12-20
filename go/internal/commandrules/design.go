package commandrules

import (
	"math"

	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/model"
)

const (
	gunCost     = 1.00
	crewCost    = 0.05
	cargoCost   = 0.05
	fuelCostBld = 0.05 // building fuel cost per unit
	ammoCost    = 0.05
	speedCost   = 0.50
	cewCost     = 0.003
	armorCost   = 3.50
	hangerCost  = 0.50
)

func ComponentCost(ship *model.Ship, factor float64) float64 {
	factor += gunCost * float64(ship.Primary)
	factor += gunCost * float64(ship.Secondary)
	factor += crewCost * float64(ship.MaxCrew)
	factor += cargoCost * float64(ship.MaxResource)
	factor += fuelCostBld * float64(ship.MaxFuel)
	factor += ammoCost * float64(ship.MaxDestruct)
	factor += speedCost * float64(ship.MaxSpeed) * math.Sqrt(float64(ship.MaxSpeed))
	factor += hangerCost * float64(ship.MaxHanger)
	factor += armorCost * float64(ship.Armor) * math.Sqrt(float64(ship.Armor))
	factor += cewCost * float64(int(ship.CEW)*int(ship.CEWRange))

	advantage := 0.0
	if ship.HyperDrive.Has {
		advantage += 0.5
	}
	if ship.Laser != 0 {
		advantage += 0.5
	}
	if ship.Cloak != 0 {
		advantage += 0.5
	}
	if ship.Mount != 0 {
		advantage += 0.5
	}
	factor *= math.Sqrt(1.0 + advantage)
	return factor
}

// Shared default design for the closed Carrier and probe construction rules.
func constructionDesign(cfg *config.Config, r *model.Race, kind model.ShipType) (*model.Ship, error) {
	sd := model.Shipdata[kind]
	// Bounds-check the static design fields at their eventual storage widths.
	var small [model.NumAbils]uint8
	for _, i := range []model.Ability{model.AbilArmor, model.AbilGuns, model.AbilPrimary, model.AbilSecondary, model.AbilMount} {
		v := sd[i]
		if v < 0 || v > math.MaxUint8 {
			return nil, ErrFactoryBuildInput
		}
		small[i] = uint8(v)
	}
	var capacity [model.NumAbils]uint16
	for _, i := range []model.Ability{model.AbilCargo, model.AbilMaxCrew, model.AbilSpeed, model.AbilHanger, model.AbilDestCap, model.AbilFuelCap} {
		v := sd[i]
		if v < 0 || v > math.MaxUint16 {
			return nil, ErrFactoryBuildInput
		}
		capacity[i] = uint16(v)
	}
	sh := &model.Ship{
		Type: kind, BuildType: uint16(kind), Armor: small[model.AbilArmor],
		Primary: small[model.AbilGuns], Secondary: small[model.AbilGuns], PrimType: small[model.AbilPrimary], SecType: small[model.AbilSecondary],
		MaxCrew: capacity[model.AbilMaxCrew], MaxResource: capacity[model.AbilCargo], MaxHanger: capacity[model.AbilHanger],
		MaxDestruct: capacity[model.AbilDestCap], MaxFuel: capacity[model.AbilFuelCap], MaxSpeed: capacity[model.AbilSpeed],
	}
	if sh.PrimType != 0 {
		sh.Guns = model.GunPrimary
	}
	size := DesignSize(cfg, sh)
	if size < 0 || size < int(sh.MaxHanger) || size > 65535 {
		return nil, ErrFactoryBuildInput
	}
	sh.Size = uint16(size)
	sh.BaseMass = DesignMass(cfg, sh)
	if r.God {
		sh.Mount = small[model.AbilMount]
		sh.HyperDrive.Has = sd[model.AbilJump] != 0
		if sd[model.AbilLaser] != 0 {
			sh.Laser = 1
		}
	} else {
		cost := ComponentCost(sh, float64(sd[model.AbilCost]))
		if !(cost >= 0 && cost < 65536) {
			return nil, ErrFactoryBuildInput
		}
		sh.BuildCost = uint16(cost)
	}
	return sh, nil
}
func DesignMass(cfg *config.Config, ship *model.Ship) float64 {
	return 1.0 +
		cfg.MassArmor*float64(ship.Armor) +
		cfg.MassSize*float64((int(ship.Size)-int(ship.MaxHanger))) +
		cfg.MassHanger*float64(ship.MaxHanger) +
		cfg.MassGuns*float64(ship.Primary)*float64(ship.PrimType) +
		cfg.MassGuns*float64(ship.Secondary)*float64(ship.SecType)
}
func DesignSize(cfg *config.Config, ship *model.Ship) int {
	size := 1.0 +
		cfg.SizeGuns*float64(ship.Primary) +
		cfg.SizeGuns*float64(ship.Secondary) +
		cfg.SizeCrew*float64(ship.MaxCrew) +
		cfg.SizeResource*float64(ship.MaxResource) +
		cfg.SizeFuel*float64(ship.MaxFuel) +
		cfg.SizeDestruct*float64(ship.MaxDestruct) +
		float64(ship.MaxHanger)
	return int(size)
}

// systemCost computes the fractional advantage/disadvantage for one ship
// characteristic relative to its design base. Mirrors system_cost() in build.c.
func systemCost(advantage, disadvantage *float64, value, base int) {
	factor := (float64(value)+1.0)/(float64(base)+1.0) - 1.0
	if factor >= 0.0 {
		*advantage += factor
	} else {
		*disadvantage -= factor
	}
}

// DesignComplexity evaluates the original factory or ship blueprint against
// the selected type's ability table.
func DesignComplexity(ship *model.Ship, sd [model.NumAbils]int64) float64 {
	advantage := 0.0
	disadvantage := 0.0

	systemCost(&advantage, &disadvantage, int(ship.Primary), int(sd[model.AbilGuns]))
	systemCost(&advantage, &disadvantage, int(ship.Secondary), int(sd[model.AbilGuns]))
	systemCost(&advantage, &disadvantage, int(ship.MaxCrew), int(sd[model.AbilMaxCrew]))
	systemCost(&advantage, &disadvantage, int(ship.MaxResource), int(sd[model.AbilCargo]))
	systemCost(&advantage, &disadvantage, int(ship.MaxFuel), int(sd[model.AbilFuelCap]))
	systemCost(&advantage, &disadvantage, int(ship.MaxDestruct), int(sd[model.AbilDestCap]))
	systemCost(&advantage, &disadvantage, int(ship.MaxSpeed), int(sd[model.AbilSpeed]))
	systemCost(&advantage, &disadvantage, int(ship.MaxHanger), int(sd[model.AbilHanger]))
	systemCost(&advantage, &disadvantage, int(ship.Armor), int(sd[model.AbilArmor]))

	factor := math.Sqrt((1.0 + advantage) * math.Exp(-disadvantage/10.0))
	tech := float64(sd[model.AbilTech])
	// COMPLEXITY_FACTOR = 10.0 from tweakables.h
	temp := 10.0*(factor-1.0)/math.Sqrt(tech+1.0) + 1.0
	factor = temp * temp
	return factor * tech
}

// FactoryProductTemplate copies design fields without choosing or narrowing
// the product type or computing its size and initial mass.
func FactoryProductTemplate(factory *model.Ship) model.Ship {
	var newship model.Ship
	newship.Armor = factory.Armor
	newship.Primary = factory.Primary
	newship.PrimType = factory.PrimType
	newship.Secondary = factory.Secondary
	newship.SecType = factory.SecType
	if factory.Primary > 0 {
		newship.Guns = model.GunPrimary
	}
	newship.MaxCrew = factory.MaxCrew
	newship.MaxResource = factory.MaxResource
	newship.MaxHanger = factory.MaxHanger
	newship.MaxDestruct = factory.MaxDestruct
	newship.MaxFuel = factory.MaxFuel
	newship.MaxSpeed = factory.MaxSpeed
	newship.BuildType = factory.BuildType
	newship.BuildCost = factory.BuildCost
	newship.Mount = factory.Mount
	newship.HyperDrive.Has = factory.HyperDrive.Has
	newship.Laser = factory.Laser
	newship.CEW = factory.CEW
	newship.CEWRange = factory.CEWRange
	return newship
}
