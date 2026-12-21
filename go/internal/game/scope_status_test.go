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

func TestBrowserSystemScopeByChartID(t *testing.T) {
	f := newEnrollmentActor(t)
	enrollActor(t, f, actorEnrollmentRequest("operator"))
	enrollActor(t, f, actorEnrollmentRequest("account-2"))
	onEnrollmentActor(t, f, func() {
		s := f.state
		s.stars[0].Name, s.stars[1].Name = "Solis", "Sol"
		s.stars[0].SetExplored(2)
		s.stars[1].SetExplored(2)
		s.stars[2].Explored = 0
		reply := &mapOrderResponder{}
		s.cmdCS(2, 0, []string{"#star:1"}, reply)
		dir := s.dirs[1][0]
		if reply.text() != "" || dir.Level != model.LevelStar || dir.StarNum != 1 || s.scopeStatus(net.Identity{PlayerNum: 2}, "command").Path != "/Sol" {
			t.Fatalf("wrong exact scope: %+v %q", dir, reply.text())
		}
		for _, target := range []string{"#star:2", "#star:-1", "#star:01", "#star:0/1", "#star:999"} {
			r := &mapOrderResponder{}
			s.cmdCS(2, 0, []string{target}, r)
			if r.text() != "cs: system unavailable.\n" || s.dirs[1][0] != dir {
				t.Fatalf("refusal changed scope for %s", target)
			}
		}
		terminal := &recordingResponder{}
		s.cmdCS(2, 0, []string{"#star:0"}, terminal)
		if terminal.text() != "cs: bad scope.\n" || s.dirs[1][0].StarNum != 1 {
			t.Fatal("native cs accepted a chart ID")
		}
	})
}

func TestBrowserPlanetScopeByChartOrbit(t *testing.T) {
	f := newEnrollmentActor(t)
	enrollActor(t, f, actorEnrollmentRequest("operator"))
	enrollActor(t, f, actorEnrollmentRequest("account-2"))
	onEnrollmentActor(t, f, func() {
		s := f.state
		st := s.stars[1]
		st.Name = "Sol"
		st.SetExplored(2)
		st.PlanetNames[0], st.PlanetNames[1] = "Arcadia", "Arc"
		for i := range 2 {
			s.planet(1, i).Info[1].Explored = true
		}
		r := &mapOrderResponder{}
		s.cmdCS(2, 0, []string{"#planet:1/2"}, r)
		dir := s.dirs[1][0]
		snapshot := s.scopeStatus(net.Identity{PlayerNum: 2}, "command")
		if r.text() != "" || dir.Level != model.LevelPlan || dir.StarNum != 1 || dir.PlanetNum != 1 || snapshot.Scope != "planet" || snapshot.Path != "/Sol/Arc" {
			t.Fatalf("wrong numbered planet: %+v, %+v, %q", dir, snapshot, r.text())
		}
		s.planet(1, 0).Info[1].Explored = false
		s.stars[0].Explored = 0
		s.planet(0, 1).Info[1].Explored = true
		for _, args := range [][]string{{"#planet:1/1"}, {"#planet:0/2"}, {"#planet:1"}, {"#planet:1/0"}, {"#planet:1/02"}, {"#planet:1/3"}, {"#planet:1/2", "extra"}} {
			refusal := &mapOrderResponder{}
			s.cmdCS(2, 0, args, refusal)
			if refusal.text() != "cs: planet unavailable.\n" || s.dirs[1][0] != dir {
				t.Fatalf("expected refusal preserving scope for %v: %q", args, refusal.text())
			}
		}
		terminal := &recordingResponder{}
		s.cmdCS(2, 0, []string{"#planet:1/2"}, terminal)
		if terminal.text() != "cs: bad scope.\n" {
			t.Fatal("terminal accepted browser-only planet reference")
		}
	})
}
