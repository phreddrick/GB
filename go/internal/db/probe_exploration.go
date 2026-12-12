package db

import "github.com/phreddrick/GB/go/internal/commandrules"

// CommitProbeExploration changes only the selected ship row. The shared
// transaction verifies the entire row and the authority and system witnesses.
func (s *Store) CommitProbeExploration(in commandrules.ProbeExploration) (CommandOutcome, error) {
	return s.commitShipRecords("CommitProbeExploration", "probe-exploration", nil, func() (preparedFactoryBuild, error) {
		var out preparedFactoryBuild
		next, err := commandrules.PlanProbeExploration(in)
		if err != nil {
			return out, commandError(CommandInvalid)
		}
		if err := out.add(BucketShips, ShipKey(in.Ship.Number), in.Ship, next, true); err != nil {
			return out, err
		}
		if err := out.add(BucketRaces, RaceKey(in.Player), in.Race, in.Race, false); err != nil {
			return out, err
		}
		if in.Star != nil {
			err = out.add(BucketStars, StarKey(in.Star.Number), in.Star, in.Star, false)
		}
		return out, err
	})
}
