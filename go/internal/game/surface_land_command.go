package game

import (
	"fmt"
	"math/rand"
	"reflect"
	"strconv"
	"strings"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func (s *State) handleSurfaceLand(p, g int, args []string, sess net.Responder) bool {
	if len(args) != 2 || !strings.HasPrefix(args[0], "#") ||
		p < 1 || p > model.MaxPlayers || g < 0 || g > model.MaxGovernors {
		return false
	}
	number, err := strconv.ParseUint(args[0][1:], 10, 32)
	if err != nil || number == 0 {
		return false
	}
	xText, yText, comma := strings.Cut(args[1], ",")
	x, xErr := strconv.Atoi(xText)
	y, yErr := strconv.Atoi(yText)
	if !comma || xErr != nil || yErr != nil {
		return false
	}

	sh := s.ships[uint32(number)]
	if sh == nil || !sh.Alive || int(sh.Owner) != p || sh.Type != model.StypeShuttle ||
		sh.WhatOrbits != model.LevelPlan || sh.Docked || sh.Ships != 0 || sh.Hanger != 0 || sh.Damage != 0 {
		return false
	}
	if r := s.raceByNum(p); r != nil && r.God {
		return false
	}
	dir := s.dirs[p-1][g]
	if dir.Level != model.LevelPlan || dir.StarNum != sh.StOrbits || dir.PlanetNum != sh.PNumOrbits || overloaded(sh) ||
		model.Shipdata[sh.Type][model.AbilCanLand] == 0 || !speedRating(sh) {
		return false
	}
	// Preserve legacy refusal order, and leave crash and defensive fire to
	// their original route. These actor checks only select the route. The
	// planner and write transaction check the successful case independently.
	pl := s.planet(int(sh.StOrbits), int(sh.PNumOrbits))
	if int(sh.StOrbits) < len(s.stars) && s.stars[sh.StOrbits] != nil && pl != nil {
		st := s.stars[sh.StOrbits]
		if st.AP[p-1] == 0 || dist(st.XPos+pl.XPos, st.YPos+pl.YPos, sh.XPos, sh.YPos) > s.cfg.DistToLand ||
			x < 0 || y < 0 || x >= int(pl.MaxX) || y >= int(pl.MaxY) ||
			sh.Fuel < sh.Mass*s.gravityOf(pl)*s.cfg.LandGravMassFactor {
			return false
		}
		if s.cfg.Defense {
			for i, info := range pl.Info {
				if i+1 == p || !commandrules.LandingBatteryReady(info) {
					continue
				}
				if r := s.raceByNum(i + 1); r != nil && r.PlayerNum == i+1 && r.IsAtWar(p) {
					return false
				}
			}
		}
	}
	s.runSurfaceLand(p, g, uint32(number), x, y, sess)
	return true
}

func (s *State) runSurfaceLand(p, g int, id uint32, x, y int, sess net.Responder) {
	outcome := db.CommandNotCommitted
	fail := func() {
		s.halt(fmt.Sprintf("surface landing %s; reconciliation required; no shutdown flush", outcome), "")
		_ = sess.Send(fmt.Sprintf("Landing %s; engine halted for reconciliation.\n", outcome))
	}
	defer func() {
		if recover() != nil {
			s.halt(fmt.Sprintf("surface landing %s; command panic; no shutdown flush", outcome), "")
		}
	}()
	if s.Mode() != ModeServing {
		_ = sess.Send(refusalMessage(s.Mode()))
		return
	}
	if s.store.CommandWriteUncertain() {
		outcome = db.CommandUncertain
		fail()
		return
	}

	w, orbit, pending, err := s.surfaceStage(p, g, id)
	if err != nil || !w.owns() {
		fail()
		return
	}
	sh := w.ships[id].before
	in := commandrules.SurfaceLand{
		Player: p, Governor: g, Selected: id, Scope: w.scope.before, X: x, Y: y,
		Race: w.races[p].before, Star: w.stars[sh.StOrbits].before,
		Planet: w.planets[[2]uint8{sh.StOrbits, sh.PNumOrbits}].before, Orbit: orbit,
	}
	if pending {
		_ = sess.Send("Landing deferred: surface records are unsettled; retry after the next persisted turn.\n")
		return
	}

	raceIDs := commandrules.LandingRaceIDs(in, s.cfg.Defense)
	for _, otherID := range raceIDs {
		if actor := s.raceByNum(otherID); actor != nil {
			if actor.PlayerNum != otherID {
				fail()
				return
			}
			in.Neighbors[otherID-1], err = w.race(otherID)
			if err != nil {
				fail()
				return
			}
		}
		saved, err := s.store.GetRace(otherID)
		if err != nil || saved != nil && saved.PlayerNum != otherID {
			fail()
			return
		}
		pending = pending || !reflect.DeepEqual(saved, in.Neighbors[otherID-1])
	}
	if pending {
		_ = sess.Send("Landing deferred: surface records are unsettled; retry after the next persisted turn.\n")
		return
	}
	change, err := commandrules.PlanSurfaceLand(in, s.cfg)
	if err != nil {
		fail()
		return
	}
	// Legacy crashCheck rolls once even at zero damage. The admitted case
	// cannot crash. Consume the same draw on the actor without touching the
	// legacy diagnostic scratch variable or drawing again in the store.
	_ = rand.Intn(100) //nolint:gosec // Same non-cryptographic game RNG as crashCheck.
	outcome, err = s.store.CommitSurfaceLand(in, s.cfg)
	if outcome != db.CommandCommitted || !w.installSurfaceLand(in, change, raceIDs) || err != nil {
		fail()
		return
	}
	s.reportSurfaceLand(in, change, sess)
}

func (w *commandWorkspace) installSurfaceLand(in commandrules.SurfaceLand, change commandrules.SurfaceLandChange, raceIDs []int) bool {
	s := w.s
	if s.testHooks != nil && s.testHooks.beforeCommandInstall != nil {
		s.testHooks.beforeCommandInstall()
	}
	if !w.owns() {
		return false
	}
	for _, id := range raceIDs {
		if in.Neighbors[id-1] == nil && s.raceByNum(id) != nil {
			return false
		}
	}
	*w.ships[in.Selected].actor = *change.Ship
	*w.stars[in.Star.Number].actor = *change.Star
	if s.testHooks != nil && s.testHooks.afterCommandInstall != nil {
		s.testHooks.afterCommandInstall()
	}
	return true
}

func (s *State) reportSurfaceLand(in commandrules.SurfaceLand, change commandrules.SurfaceLandChange, sess net.Responder) {
	star, planet := s.starName(int(in.Star.Number)), s.planetName(int(in.Star.Number), int(in.Planet.PlanetNum))
	sendf(sess, "Planet /%s/%s has gravity field of %.2f.\n", star, planet, change.Gravity)
	sendf(sess, "Distance to planet: %.2f.\n", change.Distance)
	sector := in.Planet.SectorAt(in.X, in.Y)
	if sector.Condition == model.SectorWasted {
		_ = sess.Send("Warning: That sector is a wasteland!\n")
	} else if sector.Owner != 0 && int(sector.Owner) != in.Player {
		alienName, relation := "unknown", "an alien"
		if int(sector.Owner) <= model.MaxPlayers {
			if alien := in.Neighbors[sector.Owner-1]; alien != nil {
				alienName = alien.Name
				if in.Race.IsAllied(int(sector.Owner)) && alien.IsAllied(in.Player) {
					relation = "allied"
				}
			}
		}
		sendf(sess, "You have landed on %s sector (%s).\n", relation, alienName)
	}
	msg := fmt.Sprintf("%s observed landing on sector %d,%d, planet /%s/%s.\n", shipDisplayName(change.Ship), in.X, in.Y, star, planet)
	for i, info := range in.Planet.Info {
		if i+1 != in.Player && info.NumSectsOwned > 0 {
			s.notify(i+1, int(change.Star.Governor[i]), msg)
		}
	}
	sendf(sess, "%s landed on planet.\n", shipDisplayName(change.Ship))
}
