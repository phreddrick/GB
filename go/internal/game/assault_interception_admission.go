package game

import (
	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/model"
)

// Gate only the newly admitted AFV branch. Check both views' roots before
// comparing preimages. A saved link must resolve in the saved store, even
// when the actor has the missing ship. An intact older head can explain a
// pending prepend, but cannot admit a write. The transaction still checks
// all preimages and the selected ship's reverse membership.
func (s *State) assaultInterceptionAdmission(w *commandWorkspace, afv *model.Ship) (bool, error) {
	actor := surfaceLocationView{w.star, w.planet, w.ship, s.surfaceLaunchMembership}
	_, actorPending, _, err := actor.locate(afv.Number, afv, afv.StOrbits, afv.PNumOrbits)
	if err != nil {
		return false, err
	}

	stored := surfaceLocationView{s.store.GetStar, s.store.GetPlanet, s.store.GetShip, s.store.SurfaceLaunchMembership}
	saved, err := stored.ship(afv.Number)
	if err != nil {
		return false, err
	}
	if saved != nil && saved.Number != afv.Number {
		return false, commandrules.ErrAssaultTopology
	}
	_, savedPending, held, err := stored.locate(afv.Number, saved, afv.StOrbits, afv.PNumOrbits)
	if err != nil {
		return false, err
	}
	if held {
		// locate proved the historical stored hold independently. An old
		// surface claim in that hold cannot use the ordinary location walk.
		return true, nil
	}
	pending, err := s.walkAdmission(w, afv.Number)
	return actorPending || savedPending || pending, err
}
