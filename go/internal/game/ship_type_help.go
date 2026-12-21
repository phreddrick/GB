package game

import (
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
)

// Use the canonical build catalog rather than the options of a particular
// race or builder. A sector supplies bit 1, while playable construction hulls
// supply the other build paths through their AbilConstruct masks.
func browserShipTypes(planetOnly bool) []engine.ShipTypeHelp {
	var buildMask int64 = 1
	if !planetOnly {
		for _, design := range model.Shipdata {
			if design[model.AbilProgrammd] != 0 && design[model.AbilGod] == 0 {
				buildMask |= design[model.AbilConstruct]
			}
		}
	}
	var catalog []engine.ShipTypeHelp
	for kind, letter := range model.ShipLetters {
		design := model.Shipdata[kind]
		if design[model.AbilProgrammd] == 0 || design[model.AbilGod] != 0 || design[model.AbilBuild]&buildMask == 0 {
			continue
		}
		catalog = append(catalog, engine.ShipTypeHelp{
			Letter: string(letter), Name: model.ShipNames[kind], Details: shipTypeDetails[kind],
		})
	}
	return catalog
}

// Read the role as implemented by the Go engine. The hull tables supply
// stats and equipment for standard ships. Specialized effects come from
// construction, commands and the ship and planet phases of a turn.
var shipTypeDetails = [model.NumShipTypes]string{
	model.StypePod:      "A living seed ship for metamorphic races that can make spores. In star orbit it can warm up and burst, with a chance of founding a colony on a planet in that system. Pods decay in planet orbit.",
	model.StypeShuttle:  "A small transport for short trips to and from a planet surface. It can carry people and supplies, and a flying Shuttle can construct compatible ships outside its hull.",
	model.StypeCarrier:  "A fleet transport with a large hangar for other ships. It carries supplies and ammunition, and can construct Space Probes.",
	model.StypeDreadnt:  "A heavily armored warship with the largest standard gun battery among the ordinary combat hulls. It can engage ships or bombard from planet orbit when armed and in range.",
	model.StypeBattle:   "A heavy warship with strong armor and large primary and secondary batteries. It carries the ammunition needed for ship combat and planetary bombardment.",
	model.StypeIntcpt:   "A fast combat ship with a fuel reserve and lighter armor than a Cruiser. Use its standard weapons to engage other ships.",
	model.StypeCruiser:  "A general-purpose warship with heavy primary guns, secondary guns, and room for supplies and ammunition.",
	model.StypeDestroyr: "A lighter warship with medium guns and less armor and ammunition capacity than a Cruiser. It uses the ordinary ship combat and bombardment rules.",
	model.StypeFighter:  "A very fast, compact fighter unit with one crew berth and a small fuel tank. Its gun strength is not capped by the number of crew aboard, though it still needs crew and ammunition to retaliate.",
	model.StypeExplorer: "A light scouting ship that can land and haul a small payload. Its crew can explore systems and planets by reaching them.",
	model.StypeHabitat:  "A mobile home with room for many people and supplies. When switched on, it can grow its population, turn fuel into resources, and collect ammunition made by Weapons Plants in its hold.",
	model.StypeStation:  "An orbital base with large supply stores and a small hangar. It can build compatible hulls, provides free repairs to ships in its hold, and qualifies as a port for the enabled market.",
	model.StypeOAP:      "An armed Orbital Assault Platform with construction and storage capacity. In planet orbit it intimidates the planet, which can make a revolt under enslavement more destructive.",
	model.StypeCargo:    "A freighter with space for bulk supplies and fuel. It can load and unload cargo and construct certain hulls outside the ship while flying.",
	model.StypeTanker:   "A fuel hauler with a large tank. It collects fuel in gas giant orbit and can transfer fuel through normal cargo operations.",
	model.StypeMine:     "An armed proximity charge. When switched on it can trigger as an enemy comes within its set radius at the same orbit level. The blast can hit other nearby ships, including friendly ships.",
	model.StypeMirror:   "An aimable solar mirror. It can heat a planet or damage a ship in the same system during a full update. The effect depends on aim, intensity and distance.",
	model.OtypeStele:    "A mobile Space Telescope. Aiming it at a star or planet within range records the discovery for your race. Aiming uses maneuvering fuel.",
	model.OtypeGtele:    "A stationary Ground Telescope. Aim it at a star or planet to record an in-range discovery for your race.",
	model.OtypeAP:       "A landed atmosphere processor. With crew and fuel, it gradually adjusts atmospheric gases toward the preferences of its owning race when switched on.",
	model.OtypeCanist:   "A temporary climate device. It cools the planet below on full updates while in planet orbit and is removed when the dust dissipates.",
	model.OtypeGreen:    "A temporary climate device. It warms the planet below on full updates while in planet orbit and is removed when the gases dissipate.",
	model.OtypeVN:       "An autonomous mining and replication machine available after the VN discovery. It can land, mine and build descendants. The Go engine assigns its descendants to race number 1 and can spawn Berserkers.",
	model.OtypeGov:      "A Government Center. Each new race starts with one. The designated capital supports action point income when landed or held in a qualifying Habitat. Players can construct a replacement.",
	model.OtypeToxWC:    "A container that removes toxins from a planet's atmosphere and stores them aboard when built. It can be built directly or automatically at a configured toxicity threshold. Scrapping it at a planet risks releasing the stored toxins.",
	model.OtypeProbe:    "An uncrewed scout that explores by reaching a system or planet. Once flying, it can automatically scout unexplored stars or survey unexplored planets in its current system; see Help for order. It has a small fuel tank and no cargo capacity.",
	model.OtypeGR:       "A stationary weapons platform with ordinary guns. Go accepts explosive and radiative settings for it. There is no separate automatic gamma-ray attack.",
	model.OtypeFactory:  "A landed production site. Set a compatible design while the factory is offline, then switch it on to build that design when you have the required crew, technology and supplies.",
	model.OtypeTerra:    "A landed Terraform Device that follows surface move orders when switched on. With crew and fuel it can convert non-gas terrain to your race's preferred terrain. A conversion clears the sector's population, ownership and development.",
	model.OtypeTransDev: "A landed device for beaming cargo to another landed, switched-on transporter. Both devices must be undamaged. Building an AVPM Transporter requires the AVPM discovery.",
	model.StypeMissile:  "A one-use weapon that can home in on a ship or strike a planet when switched on and flying. A target world's defense network can draw the missile to itself.",
	model.OtypePlanDef:  "A Planetary Defense Network. Its presence can divert arriving planet-targeted missiles and prevent hostile ships from bombarding the planet directly.",
	model.OtypeQuarry:   "A landed strip mine that generates resources when switched on with workers and fuel. It wastes the sector, reduces fertility and can increase toxicity.",
	model.OtypePlow:     "A landed machine that follows surface move orders when switched on. With enough fuel, it can improve the fertility of terrain your race likes.",
	model.OtypeDome:     "A landed efficiency booster. When switched on and supplied with resources, its crew can improve the sector where the Dome is built.",
	model.OtypeWPlant:   "A factory for ammunition, called destruct in the game. With crew, resources and fuel, it produces ammunition on a planet or for the Habitat that holds it.",
	model.OtypePort:     "A ground port that can qualify a planet for market listings and deliveries when the market is enabled. The port must be intact and belong to your race.",
	model.OtypeABM:      "An anti-missile battery that can fire at hostile missiles and mines in the planet's ship list. It must be landed, switched on, supplied with ammunition and set to retaliate.",
	model.OtypeAFV:      "A crewed ground combat vehicle. On the surface it can move between sectors and attack with fuel and ammunition, and can fire on hostile troops entering a defended sector.",
	model.OtypeBunker:   "A stationary armored shelter with space for people and supplies. The standard design carries no guns of its own.",
	model.StypeLander:   "A slow transport with room for large landing parties. It can carry people, troops and supplies to a planet surface and unload under the ordinary rules.",
}
