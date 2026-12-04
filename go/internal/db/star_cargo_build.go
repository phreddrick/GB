package db

import (
	"reflect"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/model"
)

// StarCargoBuild accepts only the complete affordable prefix of the
// requested build. Allocation tickets are checked again in the write Tx.
type StarCargoBuild struct {
	Input       commandrules.StarCargoBuild
	Allocations []FactoryAllocation
	Ships       []*model.Ship
	Config      *config.Config
	Pinned      ShipPins `json:"-"`
}

func (s *Store) StarCargoBuildCandidates(count int) ([]FactoryAllocation, error) {
	return s.StarCargoBuildCandidatesWithPins(count, nil)
}

func (s *Store) StarCargoBuildCandidatesWithPins(count int, pinned ShipPins) ([]FactoryAllocation, error) {
	return s.constructionShipCandidates(count, pinned)
}

func (s *Store) CommitStarCargoBuild(in StarCargoBuild) (CommandOutcome, error) {
	return s.commitShipRecords("CommitStarCargoBuild", "star-cargo-build", in.Allocations, func() (preparedFactoryBuild, error) {
		return prepareStarCargoBuild(in)
	})
}

func prepareStarCargoBuild(in StarCargoBuild) (out preparedFactoryBuild, err error) {
	out.pinned = in.Pinned
	if len(in.Allocations) < 1 || len(in.Allocations) > 2 {
		return out, commandError(CommandInvalid)
	}
	numbers := make([]uint32, 0, len(in.Allocations))
	for _, ticket := range in.Allocations {
		numbers = append(numbers, ticket.Number)
	}
	change, err := commandrules.PlanStarCargoBuild(in.Input, numbers, in.Config)
	if err != nil || !reflect.DeepEqual(change.Ships, in.Ships) {
		return out, commandError(CommandInvalid)
	}
	for _, sh := range change.Ships {
		if err = out.add(BucketShips, ShipKey(sh.Number), nil, sh, true); err != nil {
			return out, err
		}
	}
	ctx := in.Input
	for _, sh := range ctx.Ships {
		after := sh
		selected := sh.Number == ctx.Scope.ShipNo
		if selected {
			after = change.Builder
		}
		if err = out.add(BucketShips, ShipKey(sh.Number), sh, after, selected); err != nil {
			return out, err
		}
	}
	star := *ctx.Star
	star.Ships = numbers[len(numbers)-1]
	if err = out.add(BucketStars, StarKey(star.Number), ctx.Star, &star, true); err != nil {
		return out, err
	}
	if err = out.add(BucketRaces, RaceKey(ctx.Player), ctx.Race, ctx.Race, false); err != nil {
		return out, err
	}
	for _, ticket := range in.Allocations {
		out.checkFree(ticket)
	}
	return out, nil
}
