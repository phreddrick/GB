package commandrules

import (
	"errors"
	"testing"

	"github.com/phreddrick/GB/go/internal/model"
)

func TestPlanProbeExplorationGovernor(t *testing.T) {
	race := &model.Race{PlayerNum: 1, Governors: 2}
	for i := 0; i <= 2; i++ {
		race.Governor[i].Active = true
	}
	ship := &model.Ship{Number: 11, Alive: true, Active: true, Type: model.OtypeProbe, Owner: 1, Governor: 2}
	in := ProbeExploration{Player: 1, Governor: 1, Race: race, Ship: ship, Mode: model.ProbeScout}
	if next, err := PlanProbeExploration(in); next != nil || !errors.Is(err, ErrProbeExploration) {
		t.Fatal("accepted another active governor's probe", next, err)
	}
	for _, g := range []int{0, 2} {
		in.Governor = g
		next, err := PlanProbeExploration(in)
		if err != nil || next.ProbeOrder.Mode != model.ProbeScout {
			t.Fatal("authorized governor refused", g, err)
		}
	}
}
