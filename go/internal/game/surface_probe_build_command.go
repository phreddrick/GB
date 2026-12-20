package game

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func (s *State) handleSurfaceProbeBuild(p, g int, args []string, sess net.Responder) bool {
	if len(args) < 2 || len(args) > 3 || args[0] != ":" || p < 1 || p > model.MaxPlayers || g < 0 || g > model.MaxGovernors {
		return false
	}
	r, dir := s.raceByNum(p), s.dirs[p-1][g]
	if r == nil || r.God || dir.Level != model.LevelPlan {
		return false
	}
	count := 1
	if len(args) == 3 {
		if n, _ := strconv.Atoi(args[2]); n > 0 {
			count = n
		}
	}
	if count > 2 {
		return false
	}
	if s.planets[dir.StarNum][dir.PlanetNum] == nil {
		_ = sess.Send("No such planet.\n")
		return true
	}
	var x, y int
	_, _ = fmt.Sscanf(args[1], "%d,%d", &x, &y)
	s.runShipConstruction(p, g, sess, func(p, g int) (stagedShipBuild, bool, error) {
		return s.stageSurfaceProbeBuild(p, g, x, y, count)
	})
	return true
}

func (s *State) stageSurfaceProbeBuild(p, g, x, y, count int) (stagedShipBuild, bool, error) {
	w := newCommandWorkspace(s)
	dir := s.dirs[p-1][g]
	w.scope = &workspaceScope{p, g, dir}
	r, err := w.race(p)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	star, err := w.star(dir.StarNum)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	planet, err := w.planet(dir.StarNum, dir.PlanetNum)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	orbit, err := constructionChain(planet.Ships, w.ship)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	in := commandrules.SurfaceProbeBuild{Player: p, Governor: g, X: x, Y: y, Count: count,
		Scope: dir, Race: r, Star: star, Planet: planet, Orbit: orbit}
	affordable, err := in.Affordable(s.cfg)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	pending, err := s.factoryBuildAdmission(w)
	if err != nil || pending {
		return stagedShipBuild{}, pending, err
	}
	var tickets []db.FactoryAllocation
	var numbers []uint32
	if affordable > 0 {
		tickets, err = s.store.SurfaceProbeBuildCandidates(affordable, s.liveShipNumberPinned)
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
			numbers = append(numbers, ticket.Number)
		}
	}
	change, err := commandrules.PlanSurfaceProbeBuild(in, numbers, s.cfg)
	if err != nil {
		return stagedShipBuild{}, false, err
	}
	if affordable == 0 {
		return stagedShipBuild{}, false, &commandrules.FactoryBuildRefusal{Message: change.Notice}
	}
	return stagedShipBuild{workspace: w, children: change.Ships, surface: change.Planet, notice: change.Notice,
		commit: func() (db.CommandOutcome, error) {
			return s.store.CommitSurfaceProbeBuild(db.SurfaceProbeBuild{Input: in, Proposed: change,
				Allocations: tickets, Config: s.cfg, Pinned: s.liveShipNumberPinned})
		}}, false, nil
}
