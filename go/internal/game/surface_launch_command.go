package game

import (
	"errors"
	"fmt"
	"slices"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func (s *State) handleSurfaceLaunch(p, g int, id uint32, sh *model.Ship, sess net.Responder) bool {
	if !commandrules.SupportsSurfaceLaunch(sh.Type) || !landed(sh) || sh.WhatDest == model.LevelShip || sh.Ships != 0 || sh.Hanger != 0 {
		return false
	}
	if r := s.raceByNum(p); r != nil && r.God {
		return false
	}
	s.runSurfaceLaunch(p, g, id, sess)
	return true
}

func (s *State) runSurfaceLaunch(p, g int, id uint32, sess net.Responder) {
	outcome := db.CommandNotCommitted
	fail := func() {
		s.halt(fmt.Sprintf("surface launch %s; reconciliation required; no shutdown flush", outcome), "")
		_ = sess.Send(fmt.Sprintf("Launch %s; engine halted for reconciliation.\n", outcome))
	}
	defer func() {
		if recover() != nil {
			s.halt(fmt.Sprintf("surface launch %s; command panic; no shutdown flush", outcome), "")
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
	if pending {
		_ = sess.Send("Launch deferred: surface records are unsettled; retry after the next persisted turn.\n")
		return
	}
	sh := w.ships[id].before
	in := commandrules.SurfaceLaunch{Player: p, Governor: g, Selected: id, Race: w.races[p].before,
		Star: w.stars[sh.StOrbits].before, Planet: w.planets[[2]uint8{sh.StOrbits, sh.PNumOrbits}].before, Orbit: orbit}
	change, err := commandrules.PlanSurfaceLaunch(in, s.cfg)
	switch {
	case errors.Is(err, commandrules.ErrSurfaceOverloaded):
		sendf(sess, "%s is too overloaded to launch.\n", shipDisplayName(w.ships[id].before))
		return
	case errors.Is(err, commandrules.ErrSurfaceNoAP):
		// Legacy insufficient AP replies are directed to the issuing governor.
		s.enoughAP(p, g, in.Star.AP[p-1], 1)
		return
	case err != nil:
		fail()
		return
	}
	if change.Ship != nil {
		limit := s.cfg.DistToLand / 4.0
		in.OffsetX, in.OffsetY = s.randFloat(-limit, limit), s.randFloat(-limit, limit)
		change, err = commandrules.PlanSurfaceLaunch(in, s.cfg)
		if err != nil {
			fail()
			return
		}
	}
	outcome, err = s.store.CommitSurfaceLaunch(in, s.cfg)
	if outcome != db.CommandCommitted || !w.installSurfaceLaunch(in, change) || err != nil {
		fail()
		return
	}
	s.reportSurfaceLaunch(in, w.ships[id].before, change, sess)
}

// Install the whole confirmed result at the original actor addresses. There
// are no callbacks between assignments or before the final witness check.
func (w *commandWorkspace) installSurfaceLaunch(in commandrules.SurfaceLaunch, change commandrules.SurfaceLaunchChange) bool {
	s := w.s
	if s.testHooks != nil && s.testHooks.beforeCommandInstall != nil {
		s.testHooks.beforeCommandInstall()
	}
	if !w.owns() {
		return false
	}
	*w.stars[in.Star.Number].actor = *change.Star
	if change.Ship != nil {
		*w.ships[in.Selected].actor = *change.Ship
	}
	if change.Explore {
		w.planets[[2]uint8{in.Planet.StarNum, in.Planet.PlanetNum}].actor.Explored = true
	}
	if s.testHooks != nil && s.testHooks.afterCommandInstall != nil {
		s.testHooks.afterCommandInstall()
	}
	return true
}

func (s *State) reportSurfaceLaunch(in commandrules.SurfaceLaunch, sh *model.Ship, change commandrules.SurfaceLaunchChange, sess net.Responder) {
	star, planet := s.starName(int(in.Star.Number)), s.planetName(int(in.Star.Number), int(in.Planet.PlanetNum))
	name := shipDisplayName(sh)
	sendf(sess, "Planet /%s/%s has gravity field of %.2f\n", star, planet, change.Gravity)
	if change.Ship == nil {
		sendf(sess, "%s does not have enough fuel! (%.1f)\n", name, change.Fuel)
		return
	}
	msg := fmt.Sprintf("%s observed launching from planet /%s/%s.\n", name, star, planet)
	for i, info := range in.Planet.Info {
		if i+1 != in.Player && info.NumSectsOwned > 0 {
			s.notify(i+1, int(in.Star.Governor[i]), msg)
		}
	}
	sendf(sess, "%s launched from planet, using %.1f fuel.\n", name, change.Fuel)
}

func (s *State) surfaceStage(p, g int, id uint32) (*commandWorkspace, []*model.Ship, bool, error) {
	bad := commandrules.ErrSurfaceLaunchInput
	if p < 1 || p > model.MaxPlayers || g < 0 || g > model.MaxGovernors || s.sdata == nil {
		return nil, nil, false, bad
	}
	w := newCommandWorkspace(s)
	w.scope = &workspaceScope{p, g, s.dirs[p-1][g]}
	if _, err := w.race(p); err != nil {
		return w, nil, false, err
	}
	sh, err := w.ship(id)
	if err != nil {
		return w, nil, false, err
	}
	actor := surfaceLocationView{w.star, w.planet, w.ship, s.surfaceLaunchMembership}
	orbit, historical, held, err := actor.locate(id, sh, sh.StOrbits, sh.PNumOrbits)
	if err != nil {
		return w, nil, false, err
	}
	stored := surfaceLocationView{s.store.GetStar, s.store.GetPlanet, s.store.GetShip, s.store.SurfaceLaunchMembership}
	saved, err := stored.ship(id)
	if err != nil || (saved != nil && saved.Number != id) {
		return w, nil, false, bad
	}
	savedOrbit, historicalSaved, heldSaved, err := stored.locate(id, saved, sh.StOrbits, sh.PNumOrbits)
	if err != nil {
		return w, nil, false, err
	}
	if sh.Type == model.OtypeProbe {
		// Keep the legacy guard against a different pending hull masking
		// an orphan. Valid historical coverage comes from both location
		// checks and the preimage checks below.
		selected := func(member *model.Ship) bool { return member.Number == id }
		linked := slices.ContainsFunc(orbit, selected)
		atPlanet := saved != nil && saved.WhatOrbits == model.LevelPlan &&
			saved.StOrbits == sh.StOrbits && saved.PNumOrbits == sh.PNumOrbits
		if (!linked && !held) || (atPlanet && !heldSaved && !slices.ContainsFunc(savedOrbit, selected)) {
			if _, err := s.legacySurfaceBuildAdmission(sh); err != nil {
				return w, nil, false, err
			}
		}
	}
	if heldSaved {
		// The independently validated saved hold explains the stale surface
		// fields. The ordinary location walker assumes those fields are
		// authoritative, so use the hold proof here for deferral only.
		r, err := s.store.GetRace(p)
		if err != nil || r == nil || r.PlayerNum != p {
			return w, nil, false, bad
		}
		return w, orbit, true, nil
	}
	pending, err := s.walkAdmission(w, id)
	return w, orbit, pending || historical || historicalSaved, err
}

func (s *State) surfaceLaunchMembership(id uint32) (commandrules.SurfaceMembership, error) {
	return s.surfaceMembershipForShips(map[uint32]bool{id: true})
}

func (s *State) surfaceMembershipForShips(selected map[uint32]bool) (commandrules.SurfaceMembership, error) {
	var membership commandrules.SurfaceMembership
	heads := make(map[commandrules.ShipListRoot]uint32)
	links := make(map[uint32]uint32, len(s.ships))
	for n, sh := range s.ships {
		if sh == nil {
			continue
		}
		links[n] = sh.NextShip
		if sh.WhatOrbits == model.LevelShip && selected[sh.DestShipNo] {
			membership.Children = append(membership.Children, n)
		}
		if sh.Ships != 0 {
			heads[commandrules.ShipListRoot{Level: model.LevelShip, Holder: n}] = sh.Ships
		}
	}
	for n, st := range s.stars {
		if st != nil && st.Ships != 0 {
			heads[commandrules.ShipListRoot{Level: model.LevelStar, Star: st.Number}] = st.Ships
			if int(st.Number) != n {
				return membership, commandrules.ErrSurfaceLaunchInput
			}
		}
	}
	for st, planets := range s.planets {
		for pn, pl := range planets {
			if pl != nil && pl.Ships != 0 {
				heads[commandrules.ShipListRoot{Level: model.LevelPlan, Star: st, Planet: pn}] = pl.Ships
			}
		}
	}
	heads[commandrules.ShipListRoot{Level: model.LevelUniv}] = s.sdata.Ships
	membership.Roots, membership.SharedPredecessor = commandrules.ShipListMembership(selected, links, heads)
	return membership, nil
}

type surfaceLocationView struct {
	star       func(uint8) (*model.Star, error)
	planet     func(uint8, uint8) (*model.Planet, error)
	ship       func(uint32) (*model.Ship, error)
	membership func(uint32) (commandrules.SurfaceMembership, error)
}

func (v surfaceLocationView) readShip(id uint32) (*model.Ship, error) {
	sh, err := v.ship(id)
	if err != nil || sh == nil || sh.Number != id {
		return nil, commandrules.ErrSurfaceLaunchInput
	}
	return sh, nil
}

func (v surfaceLocationView) planetOrbit(star, planet uint8) (*model.Star, *model.Planet, []*model.Ship, error) {
	bad := commandrules.ErrSurfaceLaunchInput
	st, err := v.star(star)
	if err != nil || st == nil || st.Number != star {
		return nil, nil, nil, bad
	}
	pl, err := v.planet(star, planet)
	if err != nil || pl == nil || pl.PlanetNum != planet {
		return nil, nil, nil, bad
	}
	orbit, err := constructionChain(pl.Ships, v.readShip)
	if err != nil || commandrules.FactoryBuildChain(st, pl, orbit) != nil {
		return nil, nil, nil, bad
	}
	return st, pl, orbit, nil
}

// Locate independently in each view. A detached legacy exterior run or an
// old landed claim in a complete hold can explain absence, but never admits a
// write. An alternate root of an already rooted ship is structural corruption.
func (v surfaceLocationView) locate(id uint32, sh *model.Ship, star, planet uint8) (orbit []*model.Ship, historical, held bool, err error) {
	bad := commandrules.ErrSurfaceLaunchInput
	st, pl, orbit, err := v.planetOrbit(star, planet)
	if err != nil {
		return nil, false, false, err
	}
	membership, err := v.membership(id)
	roots := membership.Roots
	if err != nil || len(roots) > 1 {
		return nil, false, false, bad
	}
	if sh == nil {
		if len(roots) != 0 || len(membership.Children) != 0 {
			return nil, false, false, bad // a persisted link cannot borrow an actor-only row
		}
		return orbit, true, false, nil // walkAdmission checks the allocator
	}
	if sh.WhatDest > model.LevelShip || sh.Alive && (sh.Fuel < 0 || sh.Mass < 0) {
		return nil, false, false, bad
	}
	primary := commandrules.ShipListRoot{Level: model.LevelPlan, Star: star, Planet: planet}
	for _, member := range orbit {
		if member.Number == sh.Number {
			if len(roots) != 1 || roots[0] != primary {
				return nil, false, false, bad
			}
			if sh.Ships == 0 && len(membership.Children) != 0 {
				if err := v.checkUnlinkedSurfaceChildren(sh, membership.Children); err != nil {
					return nil, false, false, err
				}
				return orbit, true, false, nil
			}
			return orbit, false, false, nil
		}
	}
	if sh.WhatOrbits != model.LevelPlan || sh.StOrbits != star || sh.PNumOrbits != planet {
		// A changed saved orbit is handled by the existing stored-location
		// validator. A rooted candidate cannot enter the writer on a mismatch.
		return orbit, true, false, nil
	}
	if len(roots) == 1 && roots[0].Level == model.LevelShip {
		if err := v.checkHistoricalSurfaceHold(sh.Number, roots[0]); err != nil {
			return nil, false, false, err
		}
		return orbit, true, true, nil
	}
	if len(roots) != 0 {
		return nil, false, false, bad
	}
	// A saved exterior prepend can be absent from the saved planet head
	// before a turn rebuilds lists. Validate its entire unrooted suffix.
	run, err := constructionChain(sh.Number, v.readShip)
	if err != nil {
		return nil, false, false, err
	}
	root := *pl
	root.Ships = sh.Number
	if commandrules.FactoryBuildChain(st, &root, run) != nil {
		return nil, false, false, bad
	}
	return orbit, true, false, nil
}

func (v surfaceLocationView) checkHistoricalSurfaceHold(id uint32, hold commandrules.ShipListRoot) error {
	bad := commandrules.ErrSurfaceLaunchInput
	parent, err := v.readShip(hold.Holder)
	if err != nil || parent.WhatOrbits != model.LevelPlan {
		return bad
	}
	_, _, _, err = v.planetOrbit(parent.StOrbits, parent.PNumOrbits)
	if err != nil {
		return err
	}
	membership, err := v.membership(parent.Number)
	roots := membership.Roots
	expected := commandrules.ShipListRoot{Level: model.LevelPlan, Star: parent.StOrbits, Planet: parent.PNumOrbits}
	rooted := len(roots) == 1 && roots[0] == expected
	detachedWreck := len(roots) == 0 && !parent.Alive && parent.NextShip == 0
	if err != nil || !rooted && !detachedWreck {
		return bad
	}
	children, err := constructionChain(parent.Ships, v.readShip)
	if err != nil {
		return err
	}
	members, err := commandrules.ProbeChildren(parent, children)
	if err != commandrules.ErrProbeHoldUnsettled || !members[id] {
		return bad
	}
	for _, child := range children {
		membership, err := v.membership(child.Number)
		if err != nil || len(membership.Roots) != 1 || membership.Roots[0] != hold {
			return bad
		}
	}
	return nil
}

// A normal landing saves the child before the parent. A coherent child
// without its saved parent head makes the apparent empty hold unsettled.
func (v surfaceLocationView) checkUnlinkedSurfaceChildren(parent *model.Ship, ids []uint32) error {
	bad := commandrules.ErrSurfaceLaunchInput
	head := *parent
	checked := make(map[uint32]bool, len(ids))
	var occupied uint64
	for _, id := range ids {
		if checked[id] {
			continue
		}
		run, err := constructionChain(id, v.readShip)
		if err != nil {
			return err
		}
		head.Ships = id
		_, err = commandrules.ProbeChildren(&head, run)
		if err != nil && err != commandrules.ErrProbeHoldUnsettled {
			return err
		}
		for _, child := range run {
			if checked[child.Number] {
				continue
			}
			checked[child.Number] = true
			if child.Alive {
				occupied += uint64(child.Size)
			}
			if child.Size == 0 || occupied > uint64(parent.MaxHanger) {
				return bad
			}
			membership, err := v.membership(child.Number)
			if err != nil || len(membership.Roots) != 0 || child.WhatOrbits != model.LevelShip || child.DestShipNo != parent.Number {
				return bad
			}
		}
	}
	return nil
}
