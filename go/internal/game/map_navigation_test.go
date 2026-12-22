package game

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

type mapOrderResponder struct{ recordingResponder }

func (*mapOrderResponder) BrowserConsole() bool { return true }

func TestBrowserMapNavigationOrders(t *testing.T) {
	f := newEnrollmentActor(t)
	enrollActor(t, f, actorEnrollmentRequest("operator"))
	enrollActor(t, f, actorEnrollmentRequest("account-2"))
	onEnrollmentActor(t, f, func() {
		s := f.state
		// Both exact display names conflict with earlier prefix matches in
		// the terminal place parser. Only star 1 / orbit 2 is intended.
		s.stars[0].Name, s.stars[1].Name = "Solis", "Sol"
		st := s.stars[1]
		st.SetExplored(2)
		st.PlanetNames[0], st.PlanetNames[1] = "Lunaris", "Luna"
		s.planet(1, 1).Info[1].Explored = false
		s.planet(1, 0).Info[1].Explored = false
		s.stars[2].Explored = 0
		sh := &model.Ship{Number: 24, Owner: 2, Governor: 1, Type: model.StypeShuttle, Active: true, Alive: true,
			WhatOrbits: model.LevelUniv, WhatDest: model.LevelUniv, XPos: 100000, YPos: 100000, MaxCrew: 4, Popn: 2, Mass: 5, Fuel: 80}
		s.ships[sh.Number] = sh
		key := s.mapOrderKey(sh)
		send := func(command string) string {
			r := &mapOrderResponder{}
			s.cmdOrder(2, 1, append(strings.Fields(command), key), r)
			return r.text()
		}
		if v := s.chartShip(sh, engine.MapOptions{}); v.Navigation != nil {
			t.Error("legacy read included orders")
		}
		if v := s.chartShip(sh, engine.MapOptions{Orders: true}); v.Navigation == nil || v.Navigation.Speed != 0 || v.Navigation.Key != key {
			t.Error("missing selectable stopped ship")
		}
		reply := send("#24 map space destination 1/2")
		if !strings.Contains(reply, "/Sol/Luna (map 1/2); speed 0") || sh.WhatDest != model.LevelPlan || sh.DestPNum != 1 || sh.DestStar != 1 {
			t.Errorf("exact place: %s, %+v", reply, sh)
		}
		before := *sh
		s.moveShip(sh, false, false, false)
		if !reflect.DeepEqual(*sh, before) {
			t.Error("stopped ship moved")
		}
		for _, args := range []string{
			"#24 map space start 1", "#24 map space destination 2", "#24 map space destination 2/1", "#24 map space destination 1/3",
			"#24 map space destination 1/0", "#24 map space destination 01/2", "#24 map space destination /Sol/Luna",
			"#24 map 1/2 destination 1", "#24 map space start 1/2 extra", "#24,25 map space destination 1",
		} {
			if out := send(args); strings.Contains(out, "(map ") || !reflect.DeepEqual(*sh, before) {
				t.Errorf("%s: %s", args, out)
			}
		}
		if out := send("#24 map space start 1/2"); !strings.Contains(out, "speed 1.") {
			t.Error(out)
		}
		saved, err := s.store.GetShip(24)
		if err != nil || saved.Speed != 1 || saved.WhatDest != model.LevelPlan || saved.DestStar != 1 || saved.DestPNum != 1 {
			t.Error("durable destination and speed", saved, err)
		}
		s.moveShip(sh, false, false, false)
		if (sh.XPos == before.XPos && sh.YPos == before.YPos) || sh.Fuel >= before.Fuel {
			t.Error("scheduled movement did not advance or consume fuel")
		}
		if s.planet(1, 1).Info[1].Explored {
			t.Fatal("ordering travel granted surface exploration")
		}
		s.planet(1, 1).Info[1].Explored = true
		sh.WhatOrbits, sh.StOrbits, sh.PNumOrbits = model.LevelPlan, 1, 1
		if out := send("#24 map 1/2 destination 1"); !strings.Contains(out, "(map 1); speed 1") || sh.WhatDest != model.LevelStar {
			t.Error(out)
		}
		if out := send("#24 map 1/2 start 1"); !strings.Contains(out, "Speed unchanged") {
			t.Error(out)
		}
		// At admission a previously visible ship can be lost, carried, landed,
		// reassigned or rendered incapable. Every refusal leaves orders intact.
		baseline := *sh
		for name, mutate := range map[string]func(){
			"dead": func() { sh.Alive = false }, "foreign": func() { sh.Owner = 1 }, "governor": func() { sh.Governor = 0 },
			"cloaked": func() { sh.Cloaked = true }, "hold chain": func() { s.ships[99] = &model.Ship{Number: 99, Ships: 24} },
			"carried": func() { sh.WhatOrbits = model.LevelShip }, "landed": func() { sh.Docked = true },
			"inactive": func() { sh.Active = false }, "uncrewed": func() { sh.Popn = 0 }, "star orbit": func() { sh.WhatOrbits = model.LevelStar },
			"unknown origin": func() { s.planet(1, 1).Info[1].Explored = false },
		} {
			mutate()
			prev := *sh
			if out := send("#24 map 1/2 destination 1/1"); !strings.Contains(out, "unavailable") || !reflect.DeepEqual(prev, *sh) {
				t.Errorf("%s: %s", name, out)
			}
			*sh = baseline
			delete(s.ships, 99)
			s.planet(1, 1).Info[1].Explored = true
		}
		replacement := *sh
		s.ships[24] = &replacement
		if out := send("#24 map 1/2 destination 1/2"); !strings.Contains(out, "selection expired") || replacement.WhatDest != model.LevelStar {
			t.Error("number reused before refresh", out)
		}
		freshKey := s.mapOrderKey(&replacement)
		if freshKey == key {
			t.Error("reused number has same binding")
		}
		if out := send("#24 map 1/2 destination 1/2"); !strings.Contains(out, "selection expired") {
			t.Error("old selection after refresh", out)
		}
		key = freshKey
		if out := send("#24 map 1/2 destination 1/2"); !strings.Contains(out, "(map 1/2)") {
			t.Error(out)
		}

	})
}

func probeMapIdentity(t *testing.T, store *db.Store, p, g int) gbnet.Identity {
	t.Helper()
	r, err := store.GetRace(p)
	requirePhaseSave(t, err)
	dual, err := store.EnrollmentRequiresDual(p)
	requirePhaseSave(t, err)
	return gbnet.Identity{PlayerNum: p, Governor: g, God: r.God,
		Revision: authRevision(r, g, dual), ExpiresAt: mirrorTurnClock.Add(time.Hour).Unix()}
}

func TestBrowserMapProbeExploration(t *testing.T) {
	t.Parallel()
	orbiting := autoProbe(11, model.LevelPlan, -850, 0)
	spaced := autoProbe(12, model.LevelUniv, 10000, 2)
	state, store, close := autoProbeActor(t, seedAutoProbes(t, orbiting, spaced))
	defer close()

	ctx := ctxT(t, 10*time.Second)
	id := probeMapIdentity(t, store, 1, 1)
	opts := engine.MapOptions{Ships: true, Orders: true, ProbeOrders: true}
	systemNav := func() *engine.MapNavigation {
		view, err := state.SystemMap(ctx, id, 0, opts)
		requirePhaseSave(t, err)
		if len(view.Planets) == 0 || view.Planets[0].Known == nil {
			t.Fatalf("missing visible orbit: %+v", view)
		}
		for _, ship := range view.Planets[0].Known.Orbiting {
			if ship.Number == 11 && ship.Navigation != nil {
				return ship.Navigation
			}
		}
		t.Fatal("missing eligible probe")
		return nil
	}
	nav := systemNav()
	if nav.Speed != 0 || nav.Probe == nil || *nav.Probe != (engine.MapProbeNavigation{Mode: "off", CanScout: true, CanSurvey: true}) {
		t.Fatalf("orbiting probe capabilities: %+v", nav.Probe)
	}
	chart, err := state.SystemChart(ctx, id, opts)
	requirePhaseSave(t, err)
	if len(chart.Interstellar) != 1 || chart.Interstellar[0].Navigation.Probe == nil ||
		*chart.Interstellar[0].Navigation.Probe != (engine.MapProbeNavigation{Mode: "off", CanScout: true}) {
		t.Fatalf("deep space capabilities: %+v", chart.Interstellar)
	}
	spacedKey := chart.Interstellar[0].Navigation.Key
	legacy, err := state.SystemChart(ctx, id, engine.MapOptions{Ships: true, Orders: true})
	requirePhaseSave(t, err)
	if len(legacy.Interstellar) != 1 || legacy.Interstellar[0].Navigation.Probe != nil {
		t.Fatal("old map order client received probe extension")
	}
	foreign, err := state.SystemChart(ctx, probeMapIdentity(t, store, 2, 1), opts)
	requirePhaseSave(t, err)
	if len(foreign.Interstellar) != 0 {
		t.Fatal("foreign governor saw the probe")
	}
	stale := id
	stale.Revision = ""
	if _, err := state.SystemChart(ctx, stale, opts); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("stale browser identity read: %v", err)
	}
	send := func(p, g int, command string) string {
		r := &mapOrderResponder{}
		requirePhaseSave(t, state.HandleCommand(ctx, p, g, command, r))
		return r.text()
	}
	order := func(n uint32, origin, action, key string) string {
		return fmt.Sprintf("order #%d map %s %s %s", n, origin, action, key)
	}
	unchanged := digest(t, store)
	for _, c := range []struct {
		p, g       int
		line, want string
	}{
		{1, 2, order(11, "0/1", "explore survey", nav.Key), "Ship unavailable"},
		{2, 1, order(11, "0/1", "explore survey", nav.Key), "Ship unavailable"},
		{1, 1, order(11, "space", "explore scout", nav.Key), "selected location"},
		{1, 1, order(11, "0/1", "explore survey", spacedKey), "selection expired"},
		{1, 1, order(11, "0/1", "explore 0/2", nav.Key), "Invalid map exploration mode"},
		{1, 1, order(12, "space", "explore survey", spacedKey), "Survey requires"},
	} {
		if reply := send(c.p, c.g, c.line); !strings.Contains(reply, c.want) || digest(t, store) != unchanged {
			t.Fatalf("%s: %q, want %q and unchanged state", c.line, reply, c.want)
		}
	}
	if out := autoProbeCommand(t, state, 1, 1, order(11, "0/1", "explore survey", nav.Key)); strings.Contains(out, "/explore survey") || digest(t, store) != unchanged {
		t.Fatalf("terminal used browser-only syntax: %q", out)
	}
	// Simulate a fresh occupant of the exact number at the same position.
	// The new object has the same records and legitimate new key.
	onActor(t, state, func() {
		replacement := *state.ships[11]
		state.ships[11] = &replacement
	})
	if out := send(1, 1, order(11, "0/1", "explore survey", nav.Key)); !strings.Contains(out, "selection expired") || digest(t, store) != unchanged {
		t.Fatalf("replaced record accepted an old binding: %q", out)
	}
	nav = systemNav()
	want := *savedAutoProbe(t, store, 11)
	want.ProbeOrder = model.ProbeOrder{Mode: model.ProbeSurvey, Owner: 1, Speed: 1}
	if out := send(1, 1, order(11, "0/1", "explore survey", nav.Key)); !strings.Contains(out, "/explore survey") ||
		!reflect.DeepEqual(*savedAutoProbe(t, store, 11), want) {
		t.Fatalf("expected the checked survey order only: %q", out)
	}
	if got := systemNav(); got.Key != nav.Key || got.Speed != 1 || got.Probe.Mode != "survey" {
		t.Fatalf("actor did not publish confirmed order: %+v", got)
	}
	want = *savedAutoProbe(t, store, 12)
	want.ProbeOrder = model.ProbeOrder{Mode: model.ProbeScout, Owner: 1, Speed: want.Speed}
	want.Speed = 0
	if out := send(1, 1, order(12, "space", "explore scout", spacedKey)); !strings.Contains(out, "/explore scout") ||
		!reflect.DeepEqual(*savedAutoProbe(t, store, 12), want) {
		t.Fatalf("scout displaced ship or changed its positive speed: %q", out)
	}
	unchanged = digest(t, store)
	if out := send(1, 1, order(12, "space", "destination 1", spacedKey)); !strings.Contains(out, "Destination unavailable") || digest(t, store) != unchanged {
		t.Fatalf("hidden manual destination bypassed exploration: %q", out)
	}
	if out := send(1, 1, order(11, "0/1", "start 0", nav.Key)); !strings.Contains(out, "turn probe exploration off") || digest(t, store) != unchanged {
		t.Fatalf("manual start interfered with automation: %q", out)
	}
	if out := send(1, 1, order(12, "space", "destination 3", spacedKey)); !strings.Contains(out, "(map 3)") {
		t.Fatal(out)
	}
	want.Speed = want.OrderedSpeed()
	want.ProbeOrder = model.ProbeOrder{}
	want.WhatDest, want.DestStar = model.LevelStar, 3
	if !reflect.DeepEqual(*savedAutoProbe(t, store, 12), want) {
		t.Fatal("authorized manual destination did not replace auto flight")
	}
	want = *savedAutoProbe(t, store, 11)
	want.Speed = want.OrderedSpeed()
	want.ProbeOrder = model.ProbeOrder{}
	if out := send(1, 1, order(11, "0/1", "explore off", nav.Key)); !strings.Contains(out, "/explore off") ||
		!reflect.DeepEqual(*savedAutoProbe(t, store, 11), want) {
		t.Fatalf("stop changed unrelated state: %q", out)
	}
}

func TestBrowserMapScoutArrivesInStarOrbit(t *testing.T) {
	t.Parallel()
	state, store, close := autoProbeActor(t, seedAutoProbes(t, autoProbe(11, model.LevelUniv, 14500, 1)))
	defer close()
	ctx := ctxT(t, 10*time.Second)
	id := probeMapIdentity(t, store, 1, 1)
	opts := engine.MapOptions{Ships: true, Orders: true, ProbeOrders: true, StarOrbit: true}
	send := func(origin, action, key string) string {
		r := &mapOrderResponder{}
		requirePhaseSave(t, state.HandleCommand(ctx, 1, 1, "order #11 map "+origin+" "+action+" "+key, r))
		return r.text()
	}

	chart, err := state.SystemChart(ctx, id, opts)
	requirePhaseSave(t, err)
	spaceKey := chart.Interstellar[0].Navigation.Key
	if reply := send("space", "explore scout", spaceKey); !strings.Contains(reply, "/explore scout") {
		t.Fatal(reply)
	}
	if _, err := state.SystemMap(ctx, id, 2, opts); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatalf("undiscovered star: %v", err)
	}
	requirePhaseSave(t, state.TriggerSegment(ctx))
	arrival := savedAutoProbe(t, store, 11)
	if arrival.WhatOrbits != model.LevelStar || arrival.StOrbits != 2 || arrival.ProbeOrder.Mode != model.ProbeScout {
		t.Fatalf("expected a scout still active on arrival: %+v", arrival)
	}
	// Other ships can share the system or the same exterior-looking fields.
	// Exercise the same visibility filter as the chart, including actual holds.
	onActor(t, state, func() {
		for n := uint32(20); n <= 26; n++ {
			sh := *arrival
			sh.Number = n
			state.ships[n] = &sh
		}
		state.ships[20].Owner = 2
		state.ships[21].Governor = 2
		state.ships[22].Cloaked = true
		state.ships[23].Docked = true
		state.ships[24].Alive = false
		state.ships[25].StOrbits = 3
		state.ships[25].Ships = 26
		state.ships[26].NextShip = 0
	})
	for _, legacy := range []engine.MapOptions{{Ships: true, Orders: true, ProbeOrders: true}, {StarOrbit: true}} {
		v, err := state.SystemMap(ctx, id, 2, legacy)
		if err != nil || v.StarOrbit != nil {
			t.Fatalf("unexpected legacy fleet %v, %v", v.StarOrbit, err)
		}
	}
	v, err := state.SystemMap(ctx, id, 2, opts)
	requirePhaseSave(t, err)
	if len(v.StarOrbit) != 1 || v.StarOrbit[0].Number != 11 || v.StarOrbit[0].Navigation == nil {
		t.Fatalf("wrong visible star fleet: %+v", v.StarOrbit)
	}
	nav := v.StarOrbit[0].Navigation
	if nav.Probe == nil || nav.Probe.Mode != "scout" || !nav.Probe.CanSurvey || nav.Key == spaceKey {
		t.Fatalf("wrong arrival controls: %+v", nav)
	}
	if v.Planets[0].Known != nil {
		t.Fatal("star arrival disclosed a planet")
	}
	before := digest(t, store)
	for _, origin := range []string{"space", "2/1", "3", "02"} {
		if reply := send(origin, "explore survey", nav.Key); !strings.Contains(reply, "selected location") {
			t.Fatalf("%s: %s", origin, reply)
		}
	}
	onActor(t, state, func() { replacement := *state.ships[11]; state.ships[11] = &replacement })
	if reply := send("2", "explore survey", nav.Key); !strings.Contains(reply, "selection expired") || digest(t, store) != before {
		t.Fatalf("reused number accepted: %s", reply)
	}
	v, err = state.SystemMap(ctx, id, 2, opts)
	requirePhaseSave(t, err)
	key := v.StarOrbit[0].Navigation.Key
	if key == nav.Key {
		t.Fatal("reused star-orbit ship got old key")
	}
	if reply := send("2", "explore survey", key); !strings.Contains(reply, "/explore survey") {
		t.Fatal(reply)
	}
	want := model.ProbeOrder{Owner: 1, Mode: model.ProbeSurvey, Star: 2, Speed: arrival.OrderedSpeed()}
	if got := savedAutoProbe(t, store, 11); got.ProbeOrder != want || got.OrderedSpeed() != arrival.OrderedSpeed() || got.WhatOrbits != model.LevelStar {
		t.Fatalf("wrong persisted survey: %+v", got)
	}
	if reply := send("2", "explore off", key); !strings.Contains(reply, "/explore off") {
		t.Fatal(reply)
	}
	if reply := send("2", "destination 0/1", key); !strings.Contains(reply, "(map 0/1)") {
		t.Fatal(reply)
	}
	got := savedAutoProbe(t, store, 11)
	if got.ProbeOrder.Mode != model.ProbeOff || got.WhatDest != model.LevelPlan || got.DestStar != 0 || got.DestPNum != 0 || got.OrderedSpeed() != arrival.OrderedSpeed() {
		t.Fatalf("manual course from star orbit: %+v", got)
	}
}
