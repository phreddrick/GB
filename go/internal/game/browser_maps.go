package game

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

// Follow actual hold lists too: legacy transfers can temporarily leave a
// contained ship with exterior location fields. Each link is visited once.
func (s *State) heldMapShips() map[uint32]bool {
	held := make(map[uint32]bool)
	for _, parent := range s.ships {
		if parent == nil {
			continue
		}
		for n := parent.Ships; n != 0 && !held[n]; {
			held[n] = true
			child := s.ships[n]
			if child == nil {
				break
			}
			n = child.NextShip
		}
	}
	return held
}

func visibleMapShip(id gbnet.Identity, number uint32, sh *model.Ship, held map[uint32]bool) bool {
	return sh != nil && number != 0 && sh.Number == number && sh.Alive && !sh.Cloaked &&
		int(sh.Owner) == id.PlayerNum && authorized(id.Governor, sh) && !held[number]
}

func mapShip(sh *model.Ship, details bool) engine.MapShip {
	kind := "Unknown"
	if int(sh.Type) < len(model.ShipNames) {
		kind = model.ShipNames[sh.Type]
	}
	v := engine.MapShip{Number: sh.Number, Name: sh.Name, Type: kind}
	if details && !math.IsNaN(sh.Fuel) && !math.IsInf(sh.Fuel, 0) && !math.IsNaN(sh.Mass) && !math.IsInf(sh.Mass, 0) {
		v.Details = &engine.ShipDetails{
			Fuel: sh.Fuel, MaxFuel: sh.MaxFuel, Resources: sh.Resource, MaxResources: shipMaxResource(sh),
			Destruct: sh.Destruct, MaxDestruct: shipMaxDestruct(sh), Crew: sh.Popn, MaxCrew: sh.MaxCrew,
			Troops: sh.Troops, Hangar: sh.Hanger, MaxHangar: sh.MaxHanger, Speed: sh.OrderedSpeed(), MaxSpeed: sh.MaxSpeed,
			Damage: sh.Damage, Mass: sh.Mass, Crystals: sh.Crystals, MountedCrystal: sh.Mounted,
		}
	}
	return v
}

// Only opted-in charts offer orders. Copy speed out of actor-owned state.
func (s *State) chartShip(sh *model.Ship, opts engine.MapOptions) engine.MapShip {
	v := mapShip(sh, opts.ShipDetails)
	if opts.Orders && mapOrderEligible(sh) {
		v.Navigation = &engine.MapNavigation{Key: s.mapOrderKey(sh), Speed: sh.OrderedSpeed()}
		if opts.ProbeOrders && sh.Type == model.OtypeProbe {
			canAutomate := s.commandPrincipal(int(sh.Owner), int(sh.Governor)) != nil
			v.Navigation.Probe = &engine.MapProbeNavigation{
				Mode:      probeModeValue(sh),
				CanScout:  canAutomate && commandrules.CanStartProbeExploration(sh, model.ProbeScout, nil),
				CanSurvey: canAutomate && commandrules.CanStartProbeExploration(sh, model.ProbeSurvey, s.probeSystem(sh)),
			}
			if opts.ProbeFuel && v.Navigation.Probe.Mode != "off" {
				stage := sh.ProbeOrder.FuelState
				switch stage {
				case model.ProbeReturning, model.ProbeRefueling:
					v.Navigation.Probe.RefuelAt = s.probeRefuelName(int(sh.Owner), probeFuelPlace(sh))
					fallthrough
				case model.ProbeStranded:
					v.Navigation.Probe.FuelState = string(stage)
				}
			}
		}
	}
	return v
}

// The turn census can lag a transfer. Match Survey's current sector ownership
// and civilian count, stopping at the first settlement visible to this race.
func (s *State) hasSettlement(star *model.Star, player int) bool {
	for orbit := 0; orbit < int(star.NumPlanets); orbit++ {
		planet := s.exploredPlanet(player, star, orbit)
		if planet == nil {
			continue
		}
		for i := range planet.Sectors {
			sec := &planet.Sectors[i]
			if int(sec.Owner) == player && sec.Popn > 0 {
				return true
			}
		}
	}
	return false
}

func (s *State) SystemChart(ctx context.Context, id gbnet.Identity, opts engine.MapOptions) (engine.SystemChart, error) {
	return call(s, ctx, opBrowserMaps, func() (engine.SystemChart, error) {
		if err := s.authorizeBrowserRead(id); err != nil {
			return engine.SystemChart{}, err
		}
		v := engine.SystemChart{Stars: []engine.ChartStar{}}
		if opts.Unexplored {
			v.Unexplored = []engine.UnexploredStar{}
		}
		for number, star := range s.stars {
			if star == nil || int(star.Number) != number {
				continue
			}
			if star.IsExplored(id.PlayerNum) {
				entry := engine.ChartStar{KnownStar: engine.KnownStar{Name: star.Name, X: star.XPos, Y: star.YPos}, ID: number}
				if opts.Settlements {
					settled := s.hasSettlement(star, id.PlayerNum)
					entry.Settled = &settled
				}
				v.Stars = append(v.Stars, entry)
			} else if opts.Unexplored {
				point := engine.UnexploredStar{StarPosition: engine.StarPosition{X: star.XPos, Y: star.YPos}}
				if opts.StarNames && strings.TrimSpace(star.Name) != "" {
					point.Name = star.Name
				}
				v.Unexplored = append(v.Unexplored, point)
			}
		}
		// Sort chart points independently of their numbered star slots.
		sort.Slice(v.Unexplored, func(i, j int) bool {
			a, b := v.Unexplored[i], v.Unexplored[j]
			if a.X == b.X {
				return a.Y < b.Y
			}
			return a.X < b.X
		})
		if opts.Ships {
			held := s.heldMapShips()
			for n, sh := range s.ships {
				if visibleMapShip(id, n, sh, held) && !sh.Docked && sh.WhatOrbits == model.LevelUniv {
					ship := engine.InterstellarShip{MapShip: s.chartShip(sh, opts), StarPosition: engine.StarPosition{X: sh.XPos, Y: sh.YPos}}
					if opts.ShipRoutes {
						ship.Destination = s.interstellarDestination(id, sh, opts, held)
					}
					v.Interstellar = append(v.Interstellar, ship)
				}
			}
			sort.Slice(v.Interstellar, func(i, j int) bool { return v.Interstellar[i].Number < v.Interstellar[j].Number })
		}
		return v, nil
	})
}

// Read the assigned leg, including one chosen by probe automation. Never run
// a movement planner during a chart read or expose a followed ship by its order alone.
func (s *State) interstellarDestination(id gbnet.Identity, sh *model.Ship, opts engine.MapOptions, held map[uint32]bool) *engine.RouteEndpoint {
	jump := sh.HyperDrive.Has && sh.HyperDrive.On
	if !sh.Active || (!jump && (sh.Navigate.On || sh.OrderedSpeed() == 0)) {
		return nil
	}
	if sh.ProbeOrder.Mode != model.ProbeOff && (probeModeValue(sh) == "off" ||
		(sh.ProbeOrder.FuelState != "" && !sh.ProbeOrder.Returning())) {
		return nil
	}

	level, starNum, orbit := sh.WhatDest, sh.DestStar, sh.DestPNum
	var target *model.Ship
	if level == model.LevelShip {
		target = s.ships[sh.DestShipNo]
		if jump || !visibleMapShip(id, sh.DestShipNo, target, held) || target.Docked || !s.followable(sh, target) {
			return nil
		}
		level, starNum, orbit = target.WhatOrbits, target.StOrbits, target.PNumOrbits
	}
	var end engine.RouteEndpoint
	switch level {
	case model.LevelUniv:
		if target == nil {
			return nil
		}
		end.X, end.Y = target.XPos, target.YPos
	case model.LevelStar, model.LevelPlan:
		if int(starNum) >= len(s.stars) {
			return nil
		}
		star := s.stars[starNum]
		if star == nil || star.Number != starNum {
			return nil
		}
		explored := star.IsExplored(id.PlayerNum)
		if !explored && (target != nil || !opts.Unexplored) {
			return nil
		}
		end.X, end.Y, end.Label = star.XPos, star.YPos, "Unexplored star"
		if explored || opts.StarNames {
			end.Label = star.Name
		}
		if level == model.LevelPlan {
			planet := s.planetAtOrbit(star, int(orbit))
			if planet == nil {
				return nil
			}
			if explored && planet.Info[id.PlayerNum-1].Explored {
				end.Label += "/" + star.PlanetNames[orbit]
			} else if target != nil {
				return nil
			}
		}
	default:
		return nil
	}
	if target != nil {
		end.Label = strings.TrimSpace(fmt.Sprintf("Ship #%d %s", target.Number, target.Name))
	}
	if (end.X == sh.XPos && end.Y == sh.YPos) || math.IsNaN(end.X) || math.IsNaN(end.Y) || math.IsInf(end.X, 0) || math.IsInf(end.Y, 0) {
		return nil
	}
	return &end
}

func (s *State) exploredStar(id gbnet.Identity, number int) (*model.Star, error) {
	if err := s.authorizeBrowserRead(id); err != nil {
		return nil, err
	}
	if number < 0 || number >= len(s.stars) {
		return nil, engine.ErrSurveyNotFound
	}
	star := s.stars[number]
	if star == nil || int(star.Number) != number || !star.IsExplored(id.PlayerNum) {
		return nil, engine.ErrSurveyNotFound
	}
	return star, nil
}

func (s *State) SystemMap(ctx context.Context, id gbnet.Identity, number int, opts engine.MapOptions) (engine.SystemMap, error) {
	return call(s, ctx, opBrowserMaps, func() (engine.SystemMap, error) {
		star, err := s.exploredStar(id, number)
		if err != nil {
			return engine.SystemMap{}, err
		}
		if int(star.NumPlanets) > model.MaxPlanets {
			return engine.SystemMap{}, errors.New("invalid orbit count")
		}
		v := engine.SystemMap{ID: number, Name: star.Name, Planets: []engine.Orbit{}}
		if opts.SystemHazards && star.NovaStage <= 15 {
			stage := star.NovaStage
			v.NovaStage = &stage
		}
		for i := 0; i < int(star.NumPlanets); i++ {
			orbit := engine.Orbit{Orbit: i + 1}
			if p := s.planetAtOrbit(star, i); p != nil {
				kind := planetTypeName(p.Type)
				if opts.OrbitTypes {
					orbit.Type = kind
				}
				if p.Info[id.PlayerNum-1].Explored {
					orbit.Known = &engine.PlanetDetails{Name: star.PlanetNames[i], Type: kind, X: p.XPos, Y: p.YPos}
					if opts.SystemHazards {
						// doPlanet uses an int16 threshold. Only report the risk for a representable setting.
						threshold := s.cfg.EnvirDamageTox
						orbit.Known.ToxicSectorRisk = threshold >= math.MinInt16 && threshold <= math.MaxInt16 &&
							int(p.Conditions[model.AtmosToxic]) > threshold
						if star.NovaStage == 0 {
							orbit.Known.CivilianSupportRisk = civilianSupportRisk(p, s.races[id.PlayerNum-1])
						}
					}
				} else if opts.OrbitNames {
					name := star.PlanetNames[i]
					orbit.Name = &name
				}
			}
			v.Planets = append(v.Planets, orbit)
		}
		if opts.Ships {
			held := s.heldMapShips()
			for n, sh := range s.ships {
				if !visibleMapShip(id, n, sh, held) || sh.Docked || sh.StOrbits != star.Number {
					continue
				}
				if opts.StarOrbit && sh.WhatOrbits == model.LevelStar {
					v.StarOrbit = append(v.StarOrbit, s.chartShip(sh, opts))
				}
				if sh.WhatOrbits != model.LevelPlan || int(sh.PNumOrbits) >= len(v.Planets) {
					continue
				}
				if known := v.Planets[sh.PNumOrbits].Known; known != nil {
					known.Orbiting = append(known.Orbiting, s.chartShip(sh, opts))
				}
			}
			sortMapShips(v.StarOrbit)
			for _, orbit := range v.Planets {
				if orbit.Known != nil {
					sortMapShips(orbit.Known.Orbiting)
				}
			}
		}
		return v, nil
	})
}

// Report present pressure on the caller's own civilians. Production can change
// the environment before the next population calculation, so this is no forecast.
func civilianSupportRisk(p *model.Planet, race *model.Race) bool {
	w, h := int(p.MaxX), int(p.MaxY)
	if w > model.MaxX || h > model.MaxY || len(p.Sectors) != w*h {
		return false
	}
	compat := compatibility(p, race)
	for i := range p.Sectors {
		sec := &p.Sectors[i]
		if int(sec.Owner) == race.PlayerNum && sec.Popn > 0 && int(sec.Condition) < len(race.Likes) &&
			int(sec.Popn) > maxSupport(race, sec, compat, int(p.Conditions[model.AtmosToxic])) {
			return true
		}
	}
	return false
}

// A nil system selects the current governor's assigned home at admission.
func (s *State) SurfaceMap(ctx context.Context, id gbnet.Identity, system *int, orbit int, opts engine.MapOptions) (engine.SurfaceMap, error) {
	return call(s, ctx, opBrowserMaps, func() (engine.SurfaceMap, error) {
		var star *model.Star
		var err error
		if system == nil {
			star, err = s.visibleHomeStar(id)
		} else {
			star, err = s.exploredStar(id, *system)
		}
		if err != nil {
			return engine.SurfaceMap{}, err
		}
		p := s.exploredPlanet(id.PlayerNum, star, orbit-1)
		if p == nil {
			return engine.SurfaceMap{}, engine.ErrSurveyNotFound
		}
		w, h := int(p.MaxX), int(p.MaxY)
		if w == 0 || h == 0 || w > model.MaxX || h > model.MaxY || len(p.Sectors) != w*h {
			return engine.SurfaceMap{}, errors.New("invalid surface dimensions")
		}
		info := p.Info[id.PlayerNum-1]
		v := engine.SurfaceMap{System: int(star.Number), Star: star.Name, Planet: star.PlanetNames[orbit-1], Orbit: orbit, Width: w, Height: h,
			Sectors: make([]engine.SurfaceCell, 0, w*h), Ships: []engine.LandedShip{}, Holdings: engine.SurveyHoldings{Population: info.Popn, Troops: info.Troops, Resources: info.Resource}}
		for i, sec := range p.Sectors {
			controlled := int(sec.Owner) == id.PlayerNum
			cell := engine.SurfaceCell{
				SurveySector: engine.SurveySector{X: i % w, Y: i / w, Terrain: surveyTerrain(sec.Condition)},
				Controlled:   controlled,
			}
			if opts.SectorCivilians && controlled {
				count := sec.Popn
				cell.CivilianPopulation = &count
			}
			v.Sectors = append(v.Sectors, cell)
		}
		held := s.heldMapShips()
		if opts.Ships {
			v.Orbiting = []engine.MapShip{}
		}
		for n, sh := range s.ships {
			if !visibleMapShip(id, n, sh, held) || sh.WhatOrbits != model.LevelPlan || sh.StOrbits != star.Number || sh.PNumOrbits != p.PlanetNum {
				continue
			}
			if !sh.Docked {
				if opts.Ships {
					v.Orbiting = append(v.Orbiting, mapShip(sh, opts.ShipDetails))
				}
			} else if landed(sh) && sh.WhatDest == model.LevelPlan && sh.DestStar == sh.StOrbits && sh.DestPNum == sh.PNumOrbits && sh.LandX < p.MaxX && sh.LandY < p.MaxY {
				ship := mapShip(sh, opts.ShipDetails)
				v.Ships = append(v.Ships, engine.LandedShip{Number: n, Name: sh.Name, Type: ship.Type, Details: ship.Details, X: int(sh.LandX), Y: int(sh.LandY)})
			}
		}
		sortMapShips(v.Orbiting)
		sort.Slice(v.Ships, func(i, j int) bool { return v.Ships[i].Number < v.Ships[j].Number })
		return v, nil
	})
}

func sortMapShips(ships []engine.MapShip) {
	sort.Slice(ships, func(i, j int) bool { return ships[i].Number < ships[j].Number })
}
