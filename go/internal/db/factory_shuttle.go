package db

import (
	"reflect"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/config"
)

type FactoryShuttleBuild struct {
	Input       commandrules.FactoryShuttleBuild
	Proposed    commandrules.FactoryShuttleChange
	Allocations []FactoryAllocation
	Config      *config.Config
	Pinned      ShipPins `json:"-"`
}

func (s *Store) FactoryShuttleBuildCandidates(count int, pinned ShipPins) ([]FactoryAllocation, error) {
	return s.constructionShipCandidates(count, pinned)
}

func (s *Store) CommitFactoryShuttleBuild(in FactoryShuttleBuild) (CommandOutcome, error) {
	return s.commitShipRecords("CommitFactoryShuttleBuild", "factory-shuttle-build", in.Allocations, func() (preparedFactoryBuild, error) {
		return prepareFactoryShuttleBuild(in)
	})
}

func prepareFactoryShuttleBuild(in FactoryShuttleBuild) (out preparedFactoryBuild, err error) {
	out.pinned = in.Pinned
	if len(in.Allocations) < 1 || len(in.Allocations) > 2 {
		return out, commandError(CommandInvalid)
	}
	ids := make([]uint32, 0, len(in.Allocations))
	for _, ticket := range in.Allocations {
		ids = append(ids, ticket.Number)
	}
	want, err := commandrules.PlanFactoryShuttleBuild(in.Input, ids, in.Config)
	if err != nil || !reflect.DeepEqual(want, in.Proposed) {
		return out, commandError(CommandInvalid)
	}
	for _, sh := range want.Ships {
		if err = out.add(BucketShips, ShipKey(sh.Number), nil, sh, true); err != nil {
			return out, err
		}
	}
	ctx := in.Input
	if err = out.add(BucketPlanets, PlanetKey(ctx.Planet.StarNum, ctx.Planet.PlanetNum), ctx.Planet, want.Planet, true); err != nil {
		return out, err
	}
	if err = out.add(BucketStars, StarKey(ctx.Star.Number), ctx.Star, ctx.Star, false); err != nil {
		return out, err
	}
	if err = out.add(BucketRaces, RaceKey(ctx.Player), ctx.Race, ctx.Race, false); err != nil {
		return out, err
	}
	for _, sh := range ctx.Orbit {
		if err = out.add(BucketShips, ShipKey(sh.Number), sh, sh, false); err != nil {
			return out, err
		}
	}
	for _, ticket := range in.Allocations {
		out.checkFree(ticket)
	}
	return out, nil
}
