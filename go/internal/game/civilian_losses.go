package game

import (
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

const (
	maxLossGroups  = 1024
	maxLossSamples = 4
)

// First occurrences follow the existing planet/sector traversal. The index
// is for lookup only; neither simulation nor reporting iterates the map.
type civilianLossJournal struct {
	db.CivilianLosses
	index map[db.LossLocation]int
}

func (s *State) recordSectorLoss(planet *model.Planet, x, y int, before model.Sector, after *model.Sector, cause string, value int) {
	lost := max(0, int(before.Popn)-int(after.Popn))
	control := before.Owner != 0 && before.Owner != after.Owner
	if !s.effects.active || (lost == 0 && !control) {
		return
	}
	j := &s.effects.losses
	key := db.LossLocation{Star: planet.StarNum, Planet: planet.PlanetNum, Player: before.Owner, Cause: cause}
	i, ok := j.index[key]
	if !ok && len(j.Groups) < maxLossGroups {
		if j.index == nil {
			j.index = make(map[db.LossLocation]int)
		}
		i = len(j.Groups)
		j.index[key] = i
		j.Groups = append(j.Groups, db.CivilianLossGroup{LossLocation: key})
		ok = true
	}
	counts := &j.Omitted
	if ok {
		group := &j.Groups[i]
		counts = &group.LossCounts
		if len(group.Samples) < maxLossSamples {
			group.Samples = append(group.Samples, db.SectorLoss{X: x, Y: y, Before: before.Popn, After: after.Popn, ControlLost: control, RuleValue: value})
		}
	}
	counts.Events++
	counts.Civilians += int64(lost)
	if control {
		counts.Control++
	}
}

// The store retains the full bounded report even if the process exits
// between CommitWorld and these best-effort operator logs.
func (s *State) logCivilianLosses(rec *db.CommitRecord) {
	j := &s.effects.losses
	const logLimit = 16
	for _, g := range j.Groups[:min(logLimit, len(j.Groups))] {
		star := s.stars[g.Star]
		s.logger.Info("sector civilian loss", "op", "civilian_loss", "commit_seq", rec.CommitSeq, "turn", rec.Turn, "segment", rec.Segment,
			"system_name", star.Name, "planet_name", star.PlanetNames[g.Planet], "loss", g)
	}
	if len(j.Groups) > logLimit || j.Omitted.Events > 0 {
		s.logger.Info("additional civilian loss detail", "op", "civilian_loss.summary", "commit_seq", rec.CommitSeq,
			"turn", rec.Turn, "segment", rec.Segment, "groups", len(j.Groups), "groups_logged", logLimit, "omitted", j.Omitted, "meta_key", string(db.CivilianLossKey(rec.Turn)))
	}
}
