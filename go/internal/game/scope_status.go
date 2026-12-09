package game

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

type scopeLocation struct {
	scope, path string
	star        *model.Star // nil for the universe pool
	valid       bool
}

func (s *State) scopeLocation(p, g int, god bool) scopeLocation {
	dir := s.dirs[p-1][g]
	level, star, planet := dir.Level, dir.StarNum, dir.PlanetNum
	scope, suffix := "", ""
	switch level {
	case model.LevelUniv:
		scope = "universe"
	case model.LevelStar:
		scope = "star"
	case model.LevelPlan:
		scope = "planet"
	case model.LevelShip:
		scope = "ship"
		suffix = fmt.Sprintf("/#%d", dir.ShipNo)
		id := dir.ShipNo
		// A recycled, inaccessible, dead or cyclic location is unavailable.
		// Limit containment traversal independently of the number of ships.
		for depth := 0; ; depth++ {
			ship := s.ships[id]
			if depth == 32 || id == 0 || ship == nil || ship.Number != id ||
				!ship.Alive || (!god && int(ship.Owner) != p) {
				return scopeLocation{}
			}
			level, star, planet = ship.WhatOrbits, ship.StOrbits, ship.PNumOrbits
			if level != model.LevelShip {
				break
			}
			parent := s.ships[ship.DestShipNo]
			if parent == nil || parent.Number != ship.DestShipNo || !ship.Docked {
				return scopeLocation{}
			}
			if _, found := s.shipPredecessor(parent.Ships, id); !found {
				return scopeLocation{}
			}
			id = parent.Number
		}
	default:
		return scopeLocation{}
	}
	if level == model.LevelUniv {
		if suffix == "" {
			suffix = "/"
		}
		return scopeLocation{scope: scope, path: suffix, valid: s.sdata != nil}
	}
	if int(star) >= len(s.stars) || s.stars[star] == nil || s.stars[star].Number != star {
		return scopeLocation{}
	}
	st := s.stars[star]
	path := "/" + scopeName(st.Name)
	switch level {
	case model.LevelStar:
	case model.LevelPlan:
		if s.planet(int(star), int(planet)) == nil || int(planet) >= len(st.PlanetNames) {
			return scopeLocation{}
		}
		path += "/" + scopeName(st.PlanetNames[planet])
	default:
		return scopeLocation{}
	}
	return scopeLocation{scope: scope, path: path + suffix, star: st, valid: true}
}

// Bound stored labels and keep control characters out of terminal prompts.
func scopeName(name string) string {
	var safe strings.Builder
	for _, r := range name {
		if safe.Len() >= 64 {
			break
		}
		if !unicode.IsControl(r) {
			safe.WriteRune(r)
		}
	}
	return safe.String()
}

func (s *State) scopeStatus(ident net.Identity, boundary string) net.ScopeStatus {
	status := net.ScopeStatus{Boundary: boundary, Scope: "unavailable", Path: "?", Pool: "unavailable"}
	if s.Mode() == ModeHalted {
		return status
	}
	p := ident.PlayerNum
	location := s.scopeLocation(p, ident.Governor, ident.God)
	if !location.valid {
		return status
	}
	status.Scope, status.Path = location.scope, location.path
	if location.star == nil {
		status.Pool = "universe"
		ap := s.sdata.AP[p-1]
		status.AvailableAP = &ap
		if saved, err := s.store.GetStarData(); err == nil && saved.NumStars == s.sdata.NumStars {
			status.DurableAP = &saved.AP[p-1]
		}
	} else {
		status.Pool = "star"
		ap := location.star.AP[p-1]
		status.AvailableAP = &ap
		if saved, err := s.store.GetStar(location.star.Number); err == nil && saved != nil && saved.Number == location.star.Number {
			status.DurableAP = &saved.AP[p-1]
		}
	}
	return status
}

// WelcomeScopeSession keeps the negotiated welcome/status ordering within one
// actor admission, and publishes the subscription only after both are queued.
func (s *State) WelcomeScopeSession(ctx context.Context, session *net.Session) error {
	_, err := call(s, ctx, opWelcome, func() (struct{}, error) {
		ident := session.AuthenticatedIdentity()
		if !s.validSession(ident) {
			return struct{}{}, ErrSessionRevoked
		}
		// A still-valid terminal token can reconnect after an engine restart
		// without passing through the login handler on this process.
		s.initializeLoginScope(s.races[ident.PlayerNum-1], ident.Governor)
		if err := session.Send(s.welcomeLine(ident.PlayerNum)); err != nil {
			return struct{}{}, err
		}
		return struct{}{}, session.SubscribeScopeStatus(s.scopeStatus(ident, "welcome"))
	})
	return err
}

func (s *State) sendScopeStatus(session *net.Session, boundary string) {
	// Unlike gameplay work, status delivery is informational and best effort.
	if !session.ScopeStatusRequested() {
		return
	}
	reportSafely(func() {
		ident := session.AuthenticatedIdentity()
		if s.validSession(ident) {
			session.SendScopeStatus(s.scopeStatus(ident, boundary))
		}
	})
}

func (s *State) publishTurnScopeStatus() {
	if r, ok := s.registry.(interface{ VisitScopeSubscribers(func(*net.Session)) }); ok {
		r.VisitScopeSubscribers(func(session *net.Session) { s.sendScopeStatus(session, "turn") })
	}
}
