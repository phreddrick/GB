package game

import (
	"errors"
	"strconv"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func (s *State) handleFactoryShuttleBuild(p, g int, args []string, sess net.Responder) bool {
	if p < 1 || p > model.MaxPlayers || g < 0 || g > model.MaxGovernors {
		return false
	}
	r, dir := s.raceByNum(p), s.dirs[p-1][g]
	f := s.ships[dir.ShipNo]
	if r == nil || r.God || dir.Level != model.LevelShip || f == nil || f.Type != model.OtypeFactory || f.BuildType != uint16(model.StypeShuttle) {
		return false
	}
	count := 1
	if len(args) != 0 {
		if n, _ := strconv.Atoi(args[0]); n > 0 {
			count = n
		}
	}
	var snum, pnum int
	// Let the existing eligibility refusals and out-of-slice requests use
	// their original path. No other configured product enters this lane.
	if count > 2 || s.buildAtShip(p, g, r, f, &snum, &pnum) != model.LevelPlan {
		return false
	}
	s.runShipConstruction(p, g, sess, func(p, g int) (stagedShipBuild, bool, error) {
		return s.stageFactoryShuttleBuild(p, g, count)
	})
	return true
}

func (s *State) stageFactoryShuttleBuild(p, g, count int) (stagedShipBuild, bool, error) {
	w := newCommandWorkspace(s)
	dir := s.dirs[p-1][g]
	w.scope = &workspaceScope{p, g, dir}
	r, err := w.race(p)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	f, err := w.ship(dir.ShipNo)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	star, err := w.star(f.StOrbits)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	planet, err := w.planet(f.StOrbits, f.PNumOrbits)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	orbit, err := constructionChain(planet.Ships, w.ship)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	in := commandrules.FactoryShuttleBuild{Player: p, Governor: g, Count: count, Scope: dir,
		Race: r, Star: star, Planet: planet, Orbit: orbit}
	affordable, err := in.Affordable(s.cfg)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	pending, err := s.factoryBuildAdmission(w)
	if err != nil || pending {
		return stagedShipBuild{}, pending, err
	}
	var tickets []db.FactoryAllocation
	var ids []uint32
	if affordable > 0 {
		tickets, err = s.store.FactoryShuttleBuildCandidates(affordable, s.liveShipNumberPinned)
		var stale *db.CommandError
		if errors.As(err, &stale) && stale.Code == db.CommandStale {
			return stagedShipBuild{}, true, nil
		}
		if err != nil {
			return stagedShipBuild{}, false, err
		}
		for _, ticket := range tickets {
			if s.shipBuildIDPinned(ticket) {
				return stagedShipBuild{}, true, nil
			}
			ids = append(ids, ticket.Number)
		}
	}
	change, err := commandrules.PlanFactoryShuttleBuild(in, ids, s.cfg)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	if len(change.Ships) == 0 {
		return stagedShipBuild{}, false, &commandrules.FactoryBuildRefusal{Message: change.Notice}
	}
	return stagedShipBuild{workspace: w, children: change.Ships, surface: change.Planet, notice: change.Notice,
		commit: func() (db.CommandOutcome, error) {
			return s.store.CommitFactoryShuttleBuild(db.FactoryShuttleBuild{Input: in, Proposed: change,
				Allocations: tickets, Config: s.cfg, Pinned: s.liveShipNumberPinned})
		}}, false, nil
}
