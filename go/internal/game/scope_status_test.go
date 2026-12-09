package game

import (
	"testing"

	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func TestScopeStatusUsesCurrentShipLocation(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	ident := net.Identity{PlayerNum: 1}
	before := digest(t, store)
	onActor(t, s, func() {
		s.dirs[0][0] = model.Directory{Level: model.LevelShip, StarNum: 3, PlanetNum: 200, ShipNo: 10}
		child := &model.Ship{Number: 10, Owner: 1, Alive: true, Docked: true, WhatOrbits: model.LevelShip, DestShipNo: 11}
		parent := &model.Ship{Number: 11, Owner: 1, Alive: true, Ships: 10, WhatOrbits: model.LevelPlan}
		s.ships[10], s.ships[11] = child, parent
		s.stars[0].AP[0], s.sdata.AP[0] = 7, 11
		planet := s.stars[0].PlanetNames[0]
		want := "/" + s.stars[0].Name + "/" + planet + "/#10"
		got := s.scopeStatus(ident, "command")
		if got.Scope != "ship" || got.Path != want || got.Pool != "star" || got.AvailableAP == nil || *got.AvailableAP != 7 {
			t.Fatalf("status ignored current carrier location: %+v", got)
		}
		parent.WhatOrbits = model.LevelUniv
		got = s.scopeStatus(ident, "turn")
		if got.Scope != "ship" || got.Path != "/#10" || got.Pool != "universe" || got.AvailableAP == nil || *got.AvailableAP != 11 {
			t.Fatalf("status ignored universe arrival: %+v", got)
		}
		parent.Owner = 2
		got = s.scopeStatus(ident, "command")
		if got.Scope != "unavailable" || got.AvailableAP != nil || got.DurableAP != nil {
			t.Fatalf("status used inaccessible carrier: %+v", got)
		}
		parent.Owner, parent.Ships = 1, 0
		if got := s.scopeStatus(ident, "command"); got.Scope != "unavailable" {
			t.Fatalf("status used detached child: %+v", got)
		}
		parent.Ships, parent.Docked, parent.WhatOrbits, parent.DestShipNo = 10, true, model.LevelShip, 10
		child.Ships = 11
		if got := s.scopeStatus(ident, "command"); got.Scope != "unavailable" {
			t.Fatalf("status used cyclic hold: %+v", got)
		}
	})
	if digest(t, store) != before {
		t.Fatal("scope snapshot wrote durable state")
	}
}
