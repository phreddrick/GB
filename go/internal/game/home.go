package game

import (
	"context"
	"sort"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

// HomeSystem validates current authority and copies the view at the same actor
// admission. Login scope and the mutable working directory are not read here.
func (s *State) HomeSystem(ctx context.Context, ident gbnet.Identity, includeTypes bool) (engine.HomeView, error) {
	return call(s, ctx, opHomeSystem, func() (engine.HomeView, error) {
		star, err := s.visibleHomeStar(ident)
		if err != nil {
			return engine.HomeView{}, err
		}
		race := s.races[ident.PlayerNum-1]
		gov := race.Governor[ident.Governor]
		view := engine.HomeView{Race: race.Name, Governor: ident.Governor}
		if star == nil {
			return view, nil
		}
		system := &engine.HomeSystem{Name: star.Name, Planets: []engine.HomePlanet{}, Ships: []engine.HomeShip{}}
		visibleOrbits := make(map[uint8]string)
		for i, name := range star.PlanetNames {
			if i >= int(star.NumPlanets) {
				break
			}
			pl := s.exploredPlanet(ident.PlayerNum, star, i)
			if pl != nil {
				visibleOrbits[pl.PlanetNum] = name
				planet := engine.HomePlanet{Orbit: i + 1, Name: name,
					Home: gov.HomeLevel == model.LevelPlan && int(gov.HomePlanetNum) == i, Sectors: pl.Info[ident.PlayerNum-1].NumSectsOwned}
				if includeTypes {
					planet.Type = planetTypeName(pl.Type)
				}
				system.Planets = append(system.Planets, planet)
			}
		}
		for number, sh := range s.ships {
			if sh == nil || number == 0 || sh.Number != number || !sh.Alive || int(sh.Owner) != ident.PlayerNum || !authorized(ident.Governor, sh) || sh.StOrbits != star.Number {
				continue
			}
			location := "Stellar orbit"
			switch sh.WhatOrbits {
			case model.LevelStar:
			case model.LevelPlan:
				name, visible := visibleOrbits[sh.PNumOrbits]
				if !visible {
					continue
				}
				location = "Planet " + name
			default:
				continue // universe and carrier scopes are outside this exterior view
			}
			kind := "Unknown"
			if int(sh.Type) < len(model.ShipNames) {
				kind = model.ShipNames[sh.Type]
			}
			system.Ships = append(system.Ships, engine.HomeShip{Number: sh.Number, Name: sh.Name, Type: kind, Location: location})
		}
		sort.Slice(system.Ships, func(i, j int) bool { return system.Ships[i].Number < system.Ships[j].Number })
		view.System = system
		return view, nil
	})
}

// Actor-only. Home and survey reads check current credentials, mode and
// governor assignment in the same admission that copies the projection.
func (s *State) visibleHomeStar(ident gbnet.Identity) (*model.Star, error) {
	if err := s.authorizeBrowserRead(ident); err != nil {
		return nil, err
	}
	gov := s.races[ident.PlayerNum-1].Governor[ident.Governor]
	if (gov.HomeLevel != model.LevelStar && gov.HomeLevel != model.LevelPlan) || int(gov.HomeSystem) >= len(s.stars) {
		return nil, nil
	}
	star := s.stars[gov.HomeSystem]
	if star == nil || star.Number != gov.HomeSystem || !star.IsExplored(ident.PlayerNum) || !controlStar(ident.PlayerNum, ident.Governor, star) {
		return nil, nil
	}
	return star, nil
}

func (s *State) planetAtOrbit(star *model.Star, index int) *model.Planet {
	if star == nil || index < 0 || index >= len(star.PlanetNames) || index >= int(star.NumPlanets) {
		return nil
	}
	pl := s.planet(int(star.Number), index)
	if pl == nil || pl.StarNum != star.Number || int(pl.PlanetNum) != index {
		return nil
	}
	return pl
}

func (s *State) exploredPlanet(player int, star *model.Star, index int) *model.Planet {
	pl := s.planetAtOrbit(star, index)
	if pl == nil || !pl.Info[player-1].Explored {
		return nil
	}
	return pl
}
