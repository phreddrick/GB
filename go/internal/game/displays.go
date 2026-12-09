package game

import (
	"context"

	"github.com/phreddrick/GB/go/internal/engine"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

// Called on the actor, in the same admission as the projection.
func (s *State) authorizeBrowserRead(id gbnet.Identity) error {
	if !s.validSession(id) {
		return ErrSessionRevoked
	}
	if s.Mode() != ModeServing {
		return ErrNotServing
	}
	return nil
}

func (s *State) UniverseView(ctx context.Context, id gbnet.Identity) (engine.UniverseView, error) {
	return call(s, ctx, opUniverseView, func() (engine.UniverseView, error) {
		if err := s.authorizeBrowserRead(id); err != nil {
			return engine.UniverseView{}, err
		}
		view := engine.UniverseView{Stars: []engine.KnownStar{}}
		for _, star := range s.stars {
			if star != nil && star.IsExplored(id.PlayerNum) {
				view.Stars = append(view.Stars, engine.KnownStar{Name: star.Name, X: star.XPos, Y: star.YPos})
			}
		}
		return view, nil
	})
}

func (s *State) RaceProfile(ctx context.Context, id gbnet.Identity) (engine.RaceProfile, error) {
	return call(s, ctx, opRaceProfile, func() (engine.RaceProfile, error) {
		if err := s.authorizeBrowserRead(id); err != nil {
			return engine.RaceProfile{}, err
		}
		r := s.races[id.PlayerNum-1]
		return engine.RaceProfile{Player: id.PlayerNum, Name: r.Name, Tech: r.Tech, Morale: r.Morale,
			ControlledPlanets: r.ControlledPlanets, Fighters: r.Fighters, Metabolism: r.Metabolism, Mass: r.Mass}, nil
	})
}
