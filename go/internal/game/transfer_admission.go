package game

import (
	"errors"
	"reflect"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/model"
)

type transferWitness struct {
	partner     uint32
	omittedHead bool
	wreck       bool
}

// Check both views before an ordinary cargo or population proposal can reach
// the checked writer. Deferral never installs actor copies or relaxes its CAS.
func (w *commandWorkspace) transferAdmission(selected, partner *model.Ship) (bool, error) {
	var witness transferWitness
	err := w.commandLocation(selected.Number, map[uint32]bool{}, &witness.wreck)
	if errors.Is(err, errMissingOrbitMember) && partner == nil {
		witness.omittedHead, err = w.checkOmittedSurfaceHead(selected)
		if !witness.omittedHead && err == nil {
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
	return pending || witness.wreck || witness.omittedHead, err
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

// A legacy surface prepend can save the hull before it saves the planet head.
// Both views can omit the head after reopen. While the original actor is
// running, its checked chain may already include it. A zero NextShip is
// valid only when the same saved-head comparison proves an empty old list.
func (w *commandWorkspace) checkOmittedSurfaceHead(sh *model.Ship) (bool, error) {
	saved, err := w.s.store.GetShip(sh.Number)
	if err != nil {
		return false, err
	}
	return w.checkSurfacePrepend(sh, saved, false)
}

func (w *commandWorkspace) checkSurfacePrepend(sh, saved *model.Ship, linkedInActor bool) (bool, error) {
	if !sh.Alive || !sh.Docked || sh.WhatOrbits != model.LevelPlan || sh.WhatDest != model.LevelPlan ||
		sh.DestStar != sh.StOrbits || sh.DestPNum != sh.PNumOrbits || sh.Ships != 0 ||
		!reflect.DeepEqual(sh, saved) {
		return false, nil
	}
	key := [2]uint8{sh.StOrbits, sh.PNumOrbits}
	planet := w.planets[key].before
	wantActorHead := sh.NextShip
	if linkedInActor {
		wantActorHead = sh.Number
	}
	if planet == nil || planet.Ships != wantActorHead || sh.LandX >= planet.MaxX || sh.LandY >= planet.MaxY {
		return false, nil
	}
	savedPlanet, err := w.s.store.GetPlanet(key[0], key[1])
	if err != nil || savedPlanet == nil || savedPlanet.Ships != sh.NextShip {
		return false, err
	}
	return w.checkTransferMembership(sh, linkedInActor, false)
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
