package db

import (
	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/config"
)

// CommitSurfaceLand writes the settled Shuttle and its star AP together. The
// unchanged planet, orbit, physical membership and relevant races are checked
// in the same transaction. No allocator or RNG participates.
func (s *Store) CommitSurfaceLand(in commandrules.SurfaceLand, cfg *config.Config) (CommandOutcome, error) {
	return s.commitShipRecords("CommitSurfaceLand", "surface-land", nil, func() (preparedFactoryBuild, error) {
		var out preparedFactoryBuild
		change, err := commandrules.PlanSurfaceLand(in, cfg)
		if err != nil {
			return out, commandError(CommandInvalid)
		}
		out.surface = &surfaceLocationCheck{selected: in.Selected, star: in.Star.Number, planet: in.Planet.PlanetNum}
		for _, sh := range in.Orbit {
			if sh.Number == in.Selected {
				err = out.add(BucketShips, ShipKey(sh.Number), sh, change.Ship, true)
			} else {
				err = out.add(BucketShips, ShipKey(sh.Number), sh, sh, false)
			}
			if err != nil {
				return out, err
			}
		}
		if err = out.add(BucketStars, StarKey(in.Star.Number), in.Star, change.Star, true); err != nil {
			return out, err
		}
		if err = out.add(BucketPlanets, PlanetKey(in.Planet.StarNum, in.Planet.PlanetNum), in.Planet, in.Planet, false); err != nil {
			return out, err
		}
		if err = out.add(BucketRaces, RaceKey(in.Player), in.Race, in.Race, false); err != nil {
			return out, err
		}
		for _, id := range commandrules.LandingRaceIDs(in, cfg.Defense) {
			var before any
			if other := in.Neighbors[id-1]; other != nil {
				before = other
			}
			if err = out.add(BucketRaces, RaceKey(id), before, before, false); err != nil {
				return out, err
			}
		}
		return out, nil
	})
}
