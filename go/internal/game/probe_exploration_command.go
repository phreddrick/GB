package game

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func (s *State) orderProbeExploration(p, g int, args []string, sess net.Responder) {
	const usage = "Usage: order #<probe> explore scout|survey|off\n"
	if s.Mode() != ModeServing {
		_ = sess.Send(refusalMessage(s.Mode()))
		return
	}
	if len(args) != 3 {
		_ = sess.Send(usage)
		return
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(args[0], "#"), 10, 32)
	if err != nil || n == 0 {
		_ = sess.Send(usage)
		return
	}
	mode, ok := parseProbeMode(strings.ToLower(args[2]))
	if !ok {
		_ = sess.Send(usage)
		return
	}
	s.setProbeExploration(p, g, uint32(n), mode, sess)
}

func parseProbeMode(value string) (model.ProbeMode, bool) {
	switch mode := model.ProbeMode(value); mode {
	case "off":
		return model.ProbeOff, true
	case model.ProbeScout, model.ProbeSurvey:
		return mode, true
	default:
		return model.ProbeOff, false
	}
}

func (s *State) setProbeExploration(p, g int, id uint32, mode model.ProbeMode, sess net.Responder) {
	if s.Mode() != ModeServing {
		_ = sess.Send(refusalMessage(s.Mode()))
		return
	}
	ship, race := s.ships[id], s.commandPrincipal(p, g)
	if ship == nil || ship.Number != id || ship.Type != model.OtypeProbe || !ship.Alive ||
		int(ship.Owner) != p || !authorized(g, ship) || race == nil {
		_ = sess.Send("No authorized Space Probe with that number.\n")
		return
	}

	var star *model.Star
	if mode != model.ProbeOff {
		if s.commandPrincipal(p, int(ship.Governor)) == nil {
			_ = sess.Send("The assigned governor is no longer authorized to automate this probe.\n")
			return
		}
		switch {
		case ship.Docked || ship.WhatOrbits == model.LevelShip:
			_ = sess.Send("Launch or undock the probe before enabling exploration.\n")
			return
		case !ship.Active || ship.WhatOrbits > model.LevelPlan || ship.OrderedSpeed() > 9:
			_ = sess.Send("This probe cannot receive a flight order right now.\n")
			return
		case ship.Merchant != 0:
			_ = sess.Send("Turn the probe's merchant route off before enabling exploration.\n")
			return
		}
		if mode == model.ProbeSurvey {
			star = s.probeSystem(ship)
			if star == nil {
				_ = sess.Send("Survey requires a probe in star or planet orbit in the system to survey.\n")
				return
			}
		}
	}

	outcome := db.CommandNotCommitted
	defer func() {
		if recover() != nil {
			s.halt(fmt.Sprintf("probe exploration %s; panic; reconciliation required; no shutdown flush", outcome), "")
		}
	}()
	fail := func() {
		s.halt(fmt.Sprintf("probe exploration %s; reconciliation required; no shutdown flush", outcome), "")
		_ = sess.Send("Probe exploration persistence failed; the engine has halted.\n")
	}
	// Snapshot the same records used for the checked durable write and install.
	w := newCommandWorkspace(s)
	before, err := w.ship(id)
	if err != nil {
		fail()
		return
	}
	_, err = w.race(p)
	if err != nil {
		fail()
		return
	}
	if star != nil {
		star, err = w.star(star.Number)
		if err != nil {
			fail()
			return
		}
	}
	stored, err := s.store.GetShip(id)
	if err != nil || stored == nil || stored.Number != id || !stored.Alive ||
		stored.Type != ship.Type || stored.Owner != ship.Owner {
		fail()
		return
	}
	storedRace, err := s.store.GetRace(p)
	if err != nil || storedRace == nil || storedRace.PlayerNum != p {
		fail()
		return
	}
	var storedStar *model.Star
	if star != nil {
		storedStar, err = s.store.GetStar(star.Number)
		if err != nil || storedStar == nil || storedStar.Number != star.Number {
			fail()
			return
		}
	}
	if !reflect.DeepEqual(stored, before) {
		_ = sess.Send("Probe exploration deferred: retry after the next persisted turn.\n")
		return
	}
	// The actor already checked current authority. The planner also checks the
	// durable authority, without trying to persist unrelated pending race
	// accounting or star counters along with this one-row order.
	in := commandrules.ProbeExploration{Player: p, Governor: g, Mode: mode, Ship: before, Race: storedRace, Star: storedStar}
	next, err := commandrules.PlanProbeExploration(in)
	if err != nil {
		_ = sess.Send("This probe cannot receive that exploration order.\n")
		return
	}
	if !reflect.DeepEqual(before, next) {
		outcome, err = s.store.CommitProbeExploration(in)
		if outcome != db.CommandCommitted || !w.owns() {
			fail()
			return
		}
		*ship = *next
		if err != nil {
			fail()
			return
		}
	}
	s.dispOrdersHeader(sess)
	s.dispOrders(p, g, ship, sess)
}

func (s *State) probeSystem(ship *model.Ship) *model.Star {
	if (ship.WhatOrbits != model.LevelStar && ship.WhatOrbits != model.LevelPlan) ||
		int(ship.StOrbits) >= len(s.stars) {
		return nil
	}
	star := s.stars[ship.StOrbits]
	if star == nil || star.Number != ship.StOrbits {
		return nil
	}
	return star
}

func probeModeValue(ship *model.Ship) string {
	mode := ship.ProbeOrder.Mode
	if (mode != model.ProbeScout && mode != model.ProbeSurvey) || ship.ProbeOrder.Owner != ship.Owner {
		return "off"
	}
	return string(mode)
}

func (s *State) probeOrderStatus(ship *model.Ship) string {
	mode := probeModeValue(ship)
	switch {
	case mode == "off":
		return "/explore off"
	case ship.WhatOrbits == model.LevelShip || (ship.Docked && ship.ProbeOrder.FuelState != model.ProbeRefueling):
		return "/explore " + mode + " (docked)"
	case ship.OrderedSpeed() == 0:
		return "/explore " + mode + " (paused at speed 0)"
	case !ship.Active:
		return "/explore " + mode + " (inactive)"
	default:
		switch ship.ProbeOrder.FuelState {
		case model.ProbeReturning, model.ProbeRefueling:
			at := probeFuelPlace(ship)
			name := s.probeRefuelName(int(ship.Owner), at)
			if name != "" {
				name = " " + name
			}
			if ship.ProbeOrder.Returning() {
				return "/explore " + mode + " (returning for fuel" + name + ")"
			}
			shortage := ""
			if name != "" {
				shortage = s.probeRefuelShortage(ship, at)
				if shortage != "" {
					shortage = ", " + shortage
				}
			}
			return "/explore " + mode + " (waiting for manual refueling" + name + shortage + ")"
		case model.ProbeStranded:
			return "/explore " + mode + " (paused: no confirmed reachable refueling stop, checking again on later turns)"
		default:
			return "/explore " + mode
		}
	}
}
