package game

import (
	"context"
	"errors"
	"sort"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func (s *State) SystemChart(ctx context.Context, id gbnet.Identity) (engine.SystemChart, error) {
	return call(s, ctx, opBrowserMaps, func() (engine.SystemChart, error) {
		if err := s.authorizeBrowserRead(id); err != nil {
			return engine.SystemChart{}, err
		}
		v := engine.SystemChart{Stars: []engine.ChartStar{}}
		for number, star := range s.stars {
			if star != nil && int(star.Number) == number && star.IsExplored(id.PlayerNum) {
				v.Stars = append(v.Stars, engine.ChartStar{KnownStar: engine.KnownStar{Name: star.Name, X: star.XPos, Y: star.YPos}, ID: number})
			}
		}
		return v, nil
	})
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

func (s *State) SystemMap(ctx context.Context, id gbnet.Identity, number int, includeTypes bool) (engine.SystemMap, error) {
	return call(s, ctx, opBrowserMaps, func() (engine.SystemMap, error) {
		star, err := s.exploredStar(id, number)
		if err != nil {
			return engine.SystemMap{}, err
		}
		if int(star.NumPlanets) > model.MaxPlanets {
			return engine.SystemMap{}, errors.New("invalid orbit count")
		}
		v := engine.SystemMap{ID: number, Name: star.Name, Planets: []engine.Orbit{}}
		for i := 0; i < int(star.NumPlanets); i++ {
			orbit := engine.Orbit{Orbit: i + 1}
			if p := s.planetAtOrbit(star, i); p != nil {
				kind := planetTypeName(p.Type)
				if includeTypes {
					orbit.Type = kind
				}
				if p.Info[id.PlayerNum-1].Explored {
					orbit.Known = &engine.PlanetDetails{Name: star.PlanetNames[i], Type: kind, X: p.XPos, Y: p.YPos}
				}
			}
			v.Planets = append(v.Planets, orbit)
		}
		return v, nil
	})
}

// A nil system selects the current governor's assigned home at admission.
func (s *State) SurfaceMap(ctx context.Context, id gbnet.Identity, system *int, orbit int) (engine.SurfaceMap, error) {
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
			kind := "unknown"
			if int(sec.Type) < len(sectorNames) {
				kind = sectorNames[sec.Type]
			}
			v.Sectors = append(v.Sectors, engine.SurfaceCell{SurveySector: engine.SurveySector{X: i % w, Y: i / w, Terrain: kind}, Controlled: int(sec.Owner) == id.PlayerNum})
		}
		for n, sh := range s.ships {
			if sh == nil || n == 0 || n != sh.Number || !sh.Alive || int(sh.Owner) != id.PlayerNum || !authorized(id.Governor, sh) ||
				!landed(sh) || sh.WhatDest != model.LevelPlan || sh.StOrbits != star.Number || sh.PNumOrbits != p.PlanetNum ||
				sh.DestStar != sh.StOrbits || sh.DestPNum != sh.PNumOrbits || sh.LandX >= p.MaxX || sh.LandY >= p.MaxY {
				continue
			}
			kind := "Unknown"
			if int(sh.Type) < len(model.ShipNames) {
				kind = model.ShipNames[sh.Type]
			}
			v.Ships = append(v.Ships, engine.LandedShip{Number: n, Name: sh.Name, Type: kind, X: int(sh.LandX), Y: int(sh.LandY)})
		}
		sort.Slice(v.Ships, func(i, j int) bool { return v.Ships[i].Number < v.Ships[j].Number })
		return v, nil
	})
}
