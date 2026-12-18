package game

import (
	"errors"
	"reflect"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/model"
)

type transferWitness struct {
	partner uint32
	prepend map[uint32]bool
	wreck   bool
}

// Check both views before an ordinary cargo or population proposal can reach
// the checked writer. Deferral never installs actor copies or relaxes its CAS.
func (w *commandWorkspace) transferAdmission(selected, partner *model.Ship, prepend map[uint32]bool) (bool, error) {
	witness := transferWitness{prepend: prepend}
	err := w.commandLocation(selected.Number, map[uint32]bool{}, &witness.wreck)
	if errors.Is(err, errMissingOrbitMember) && partner == nil {
		err = nil
		if !witness.prepend[selected.Number] {
			witness.prepend, err = w.checkSurfacePrepend(selected, false)
		}
		if !witness.prepend[selected.Number] && err == nil {
			err = errMissingOrbitMember
		}
	}
	if err != nil {
		return false, err
	}
	if partner != nil {
		witness.partner = partner.Number
		if err := w.commandLocation(partner.Number, map[uint32]bool{}, &witness.wreck); err != nil {
			return false, err
		}
	}
	for _, sh := range []*model.Ship{selected, partner} {
		if sh != nil {
			if err := checkTransferDock(sh, w.ship); err != nil {
				return false, err
			}
		}
	}
	pending, err := w.s.inspectCommandPreimages(w, selected.Number, &witness)
	return pending || witness.wreck || len(witness.prepend) != 0, err
}

// pendingSurfaceBuild recognizes only the verified legacy surface prepend.
// It handles a visible new head and a selected hull missing after cold open.
// It never admits a write or substitutes the detached hull for a list member.
func (s *State) pendingSurfaceBuild(selected *model.Ship, selectedLinked bool) (bool, error) {
	if selected.WhatOrbits != model.LevelPlan {
		return false, nil
	}
	w := newCommandWorkspace(s)
	planet, err := w.planet(selected.StOrbits, selected.PNumOrbits)
	if err != nil {
		return false, err
	}
	saved, err := s.store.GetPlanet(planet.StarNum, planet.PlanetNum)
	if err != nil {
		return false, err
	}
	if saved == nil || saved.StarNum != planet.StarNum || saved.PlanetNum != planet.PlanetNum {
		return false, commandrules.ErrWalkInput
	}
	linkedInActor := planet.Ships != saved.Ships
	// A pending new head cannot explain a different missing selected hull.
	// A linked selection may defer for a new head only after its own
	// membership has been checked by the caller.
	if linkedInActor != selectedLinked {
		return false, nil
	}
	candidate := selected
	if linkedInActor {
		if planet.Ships == 0 {
			return false, nil
		}
		candidate, err = w.ship(planet.Ships)
		if err != nil {
			return false, err
		}
	}
	proof, err := w.checkSurfacePrepend(candidate, linkedInActor)
	if err != nil || len(proof) == 0 {
		return false, err
	}
	return w.transferAdmission(candidate, nil, proof)
}

// Check strict membership first. Only a fully proven pending surface build
// may turn missing membership into a deferral.
func (w *commandWorkspace) surfaceActionLocation(sh *model.Ship) (bool, error) {
	return w.s.surfaceBuildAdmission(sh, w.telescopeLocation(sh.Number, map[uint32]bool{}))
}

func (s *State) surfaceBuildAdmission(sh *model.Ship, locationErr error) (bool, error) {
	if locationErr != nil && !errors.Is(locationErr, errMissingOrbitMember) {
		return false, locationErr
	}
	pending, err := s.pendingSurfaceBuild(sh, locationErr == nil)
	if err != nil || pending {
		return pending, err
	}
	return false, locationErr
}

// Legacy launch also accepts historical locations outside the staged Shuttle
// path. Preserve that behavior if the missing selection cannot be connected
// to a proved construction prefix. A proved, different pending head must not
// hide a missing selection in the same planet chain.
func (s *State) legacySurfaceBuildAdmission(sh *model.Ship) (bool, error) {
	w := newCommandWorkspace(s)
	pending, err := s.surfaceBuildAdmission(sh, w.walkLocation(sh.Number))
	if !errors.Is(err, errMissingOrbitMember) {
		return pending, err
	}
	planet := w.planets[[2]uint8{sh.StOrbits, sh.PNumOrbits}].before
	if planet == nil || planet.Ships == 0 {
		return false, nil
	}
	head, proofErr := w.ship(planet.Ships)
	if proofErr != nil {
		return false, proofErr
	}
	otherPending, proofErr := s.pendingSurfaceBuild(head, true)
	if proofErr != nil {
		return false, proofErr
	}
	if otherPending {
		return false, err
	}
	return false, nil
}

func checkTransferDock(sh *model.Ship, ship func(uint32) (*model.Ship, error)) error {
	if !sh.Docked {
		if sh.WhatOrbits != model.LevelShip {
			return nil
		}
		return errors.New("undocked ship claims a hold")
	}
	switch sh.WhatDest {
	case model.LevelPlan:
		if sh.WhatOrbits == model.LevelPlan && sh.DestStar == sh.StOrbits && sh.DestPNum == sh.PNumOrbits {
			return nil
		}
	case model.LevelShip:
		other, err := ship(sh.DestShipNo)
		if err != nil {
			return err
		}
		if other == nil || !other.Alive || other.Number == sh.Number {
			break
		}
		if sh.WhatOrbits == model.LevelShip {
			return checkTransferHoldOrbit(sh, other, ship)
		}
		if other.Docked && other.WhatDest == model.LevelShip && other.DestShipNo == sh.Number && walkSameLocation(sh, other) {
			return nil
		}
	}
	return errors.New("inconsistent transfer docking")
}

// Check the selected ship's coordinates against the actual containing orbit,
// including nested holds. The chain witnesses separately prove membership.
func checkTransferHoldOrbit(sh, root *model.Ship, ship func(uint32) (*model.Ship, error)) error {
	bad := errors.New("inconsistent transfer hold orbit")
	seen := map[uint32]bool{sh.Number: true}
	for root.WhatOrbits == model.LevelShip {
		if seen[root.Number] || !root.Docked || root.WhatDest != model.LevelShip {
			return bad
		}
		seen[root.Number] = true
		parent, err := ship(root.DestShipNo)
		if err != nil {
			return err
		}
		if parent == nil || !parent.Alive {
			return bad
		}
		root = parent
	}
	switch root.WhatOrbits {
	case model.LevelUniv:
		return nil
	case model.LevelStar:
		if sh.StOrbits == root.StOrbits {
			return nil
		}
	case model.LevelPlan:
		if sh.StOrbits == root.StOrbits && sh.PNumOrbits == root.PNumOrbits {
			return nil
		}
	}
	return bad
}

// A legacy surface build can save each hull before saving the planet head.
// Prove the new prefix down to the old root. On a cold open, start with the
// specifically selected missing hull and prove its suffix down to that root.
func (w *commandWorkspace) checkSurfacePrepend(sh *model.Ship, linkedInActor bool) (map[uint32]bool, error) {
	if !landed(sh) {
		return nil, nil
	}
	p, err := w.planet(sh.StOrbits, sh.PNumOrbits)
	if err != nil {
		return nil, err
	}
	saved, err := w.s.store.GetPlanet(p.StarNum, p.PlanetNum)
	if err != nil {
		return nil, err
	}
	if saved == nil || saved.StarNum != p.StarNum || saved.PlanetNum != p.PlanetNum {
		return nil, commandrules.ErrWalkInput
	}
	head := sh.Number
	if linkedInActor {
		head = p.Ships
	} else if p.Ships != saved.Ships {
		return nil, nil
	}

	prefix := map[uint32]bool{}
	for id := head; id != saved.Ships; {
		if id == 0 || prefix[id] {
			return nil, nil
		}
		hull, err := w.ship(id)
		if err != nil {
			return nil, err
		}
		if !hull.Alive || !landed(hull) || hull.WhatDest != model.LevelPlan ||
			hull.StOrbits != p.StarNum || hull.PNumOrbits != p.PlanetNum || hull.DestStar != p.StarNum ||
			hull.DestPNum != p.PlanetNum || hull.Ships != 0 || hull.LandX >= p.MaxX || hull.LandY >= p.MaxY {
			return nil, nil
		}
		disk, err := w.s.store.GetShip(id)
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(hull, disk) {
			return nil, nil
		}
		// An assigned government ship is already in use. A lost
		// planet root must not classify it as a newly built hull.
		owner := w.s.raceByNum(int(hull.Owner))
		storedOwner, err := w.s.store.GetRace(int(hull.Owner))
		if err != nil {
			return nil, err
		}
		if owner == nil || storedOwner == nil || owner.GovShip == id || storedOwner.GovShip == id {
			return nil, nil
		}
		prefix[id] = true
		id = hull.NextShip
	}
	if !prefix[sh.Number] {
		return nil, nil
	}
	actor, err := w.s.surfaceMembershipForShips(prefix)
	if err != nil || actor.SharedPredecessor || len(actor.Children) != 0 {
		return nil, err
	}
	root := commandrules.ShipListRoot{Level: model.LevelPlan, Star: p.StarNum, Planet: p.PlanetNum}
	if linkedInActor && (len(actor.Roots) != 1 || actor.Roots[0] != root) || !linkedInActor && len(actor.Roots) != 0 {
		return nil, nil
	}
	store, err := w.s.store.SurfaceMembershipForShips(prefix)
	if err != nil || store.SharedPredecessor || len(store.Roots) != 0 || len(store.Children) != 0 {
		return nil, err
	}
	return prefix, nil
}

// Legacy combat may only mark a sibling dead in actor memory. Recognize a
// lethal damage transition on the same hull and leave the turn to unlink it.
// Ownership, position and both list pointers are independent witnesses.
func (w *commandWorkspace) checkPendingTransferDeath(actor, saved *model.Ship) (bool, error) {
	if actor.Damage != 100 || saved.Damage >= 100 || actor.WhoKilled < 1 || actor.WhoKilled > model.MaxPlayers ||
		actor.Notified || actor.Race != saved.Race || actor.Name != saved.Name || actor.Class != saved.Class ||
		actor.Size != saved.Size || actor.BaseMass != saved.BaseMass ||
		!walkSameLocation(actor, saved) || actor.StOrbits != saved.StOrbits || actor.PNumOrbits != saved.PNumOrbits ||
		actor.XPos != saved.XPos || actor.YPos != saved.YPos || actor.LandX != saved.LandX || actor.LandY != saved.LandY ||
		actor.Docked != saved.Docked || actor.WhatDest != saved.WhatDest || actor.DestStar != saved.DestStar ||
		actor.DestPNum != saved.DestPNum || actor.DestShipNo != saved.DestShipNo ||
		actor.NextShip != saved.NextShip || actor.Ships != 0 || saved.Ships != 0 {
		return false, nil
	}
	return w.checkTransferMembership(actor, true, true)
}

// The local lists are checked by the actor and stored topology walkers. These
// exceptional shapes also need proof that no alternate root or hold claims
// the hull. The caller separately checks the free list.
func (w *commandWorkspace) checkTransferMembership(sh *model.Ship, actorLinked, savedLinked bool) (bool, error) {
	root := commandrules.ShipListRoot{Level: sh.WhatOrbits}
	switch sh.WhatOrbits {
	case model.LevelStar:
		root.Star = sh.StOrbits
	case model.LevelPlan:
		root.Star, root.Planet = sh.StOrbits, sh.PNumOrbits
	case model.LevelShip:
		root.Holder = sh.DestShipNo
	}
	matches := func(m commandrules.SurfaceMembership, linked bool) bool {
		if len(m.Children) != 0 {
			return false
		}
		if linked {
			return len(m.Roots) == 1 && m.Roots[0] == root
		}
		return len(m.Roots) == 0
	}
	a, err := w.s.surfaceLaunchMembership(sh.Number)
	if err != nil || !matches(a, actorLinked) {
		return false, err
	}
	d, err := w.s.store.SurfaceLaunchMembership(sh.Number)
	return err == nil && matches(d, savedLinked), err
}
