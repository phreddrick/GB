package game

import (
	"context"
	"errors"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

// PlanetSurvey accepts a one-based orbit relative to the caller's current home.
func (s *State) PlanetSurvey(ctx context.Context, ident gbnet.Identity, orbit int) (engine.PlanetSurvey, error) {
	return call(s, ctx, opPlanetSurvey, func() (engine.PlanetSurvey, error) {
		star, err := s.visibleHomeStar(ident)
		if err != nil {
			return engine.PlanetSurvey{}, err
		}
		pl := s.exploredPlanet(ident.PlayerNum, star, orbit-1)
		if pl == nil {
			return engine.PlanetSurvey{}, engine.ErrSurveyNotFound
		}
		width, height := int(pl.MaxX), int(pl.MaxY)
		if width == 0 || height == 0 || width > model.MaxX || height > model.MaxY || len(pl.Sectors) != width*height {
			return engine.PlanetSurvey{}, errors.New("invalid survey dimensions")
		}
		info := &pl.Info[ident.PlayerNum-1]
		view := engine.PlanetSurvey{
			Star: star.Name, Planet: star.PlanetNames[orbit-1], Orbit: orbit, Width: width, Height: height,
			Sectors:  []engine.SurveySector{},
			Holdings: engine.SurveyHoldings{Population: info.Popn, Troops: info.Troops, Resources: info.Resource},
		}
		for i, sector := range pl.Sectors {
			if int(sector.Owner) != ident.PlayerNum {
				continue
			}
			view.Sectors = append(view.Sectors, engine.SurveySector{X: i % width, Y: i / width, Terrain: surveyTerrain(sector.Condition)})
		}
		return view, nil
	})
}

// Survey colors describe the current environment, which terraforming can change
// independently of the sector's original geology.
func surveyTerrain(condition uint8) string {
	if int(condition) < len(sectorNames) {
		return sectorNames[condition]
	}
	return "unknown"
}
