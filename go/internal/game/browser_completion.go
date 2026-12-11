package game

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

const completionLimit = 64

func (s *State) BrowserCompletion(ctx context.Context, id net.Identity) (engine.BrowserCompletion, error) {
	return call(s, ctx, opBrowserCompletion, func() (engine.BrowserCompletion, error) {
		if err := s.authorizeBrowserRead(id); err != nil {
			return engine.BrowserCompletion{}, err
		}
		if id.God || s.draining.Load() {
			return engine.BrowserCompletion{}, engine.ErrSurveyNotFound
		}
		return s.projectCompletion(id), nil
	})
}

func (s *State) projectCompletion(id net.Identity) engine.BrowserCompletion {
	p, g := id.PlayerNum, id.Governor
	dir := s.dirs[p-1][g]
	location := s.scopeLocation(p, g, false)
	v := engine.BrowserCompletion{
		Topics: []engine.CompletionChoice{}, Player: p, Scope: "unavailable", Path: "?", Commands: map[string][]string{}, Prefixes: map[string]string{}, BuildTypes: []engine.CompletionChoice{},
		Places: []engine.CompletionChoice{}, Stars: []engine.CompletionChoice{},
		Races: []engine.CompletionChoice{}, Ships: []engine.CompletionShip{}, Types: []engine.CompletionChoice{},
		Guest: s.races[p-1].Guest,
	}
	if location.valid {
		v.Scope, v.Path = location.scope, location.path
	}
	ship := s.ships[dir.ShipNo]
	controlsShip := v.Scope == "ship" && ship != nil && authorized(g, ship)
	v.Factory = controlsShip && ship.Type == model.OtypeFactory
	for i := range playerCommands {
		spec := &playerCommands[i]
		if !browserHelpCommand(spec) || s.helpRefusal(spec, p, g) != "" {
			continue
		}
		aliases := helpAliases(spec)
		v.Topics = append(v.Topics, engine.CompletionChoice{Value: spec.name})
		for _, alias := range aliases {
			v.Topics = append(v.Topics, engine.CompletionChoice{Value: alias, Label: "Alias for " + spec.name})
		}
		if s.completionScopeAllows(spec.name, id, v.Scope, controlsShip, v.Factory) {
			v.Commands[spec.name] = append([]string{}, aliases...)
			for _, verb := range append([]string{spec.name}, aliases...) {
				for n := 1; n < len(verb); n++ {
					if resolved := resolvePlayerCommand(verb[:n]); resolved.spec == spec {
						v.Prefixes[verb[:n]] = spec.name
					}
				}
			}
		}
	}
	race := s.races[p-1]
	for i, letter := range model.ShipLetters {
		kind := model.ShipType(i)
		if model.Shipdata[kind][model.AbilGod] != 0 {
			continue
		}
		choice := engine.CompletionChoice{Value: string(letter), Label: model.ShipNames[i]}
		v.Types = append(v.Types, choice)
		var reason string
		switch {
		case v.Scope == "planet":
			planet := s.planet(int(dir.StarNum), int(dir.PlanetNum))
			if planet != nil && s.canBuildAtPlanet(p, g, int(dir.StarNum), planet, &reason) && model.Shipdata[kind][model.AbilBuild]&1 != 0 && canBuildThis(kind, race, &reason) {
				v.BuildTypes = append(v.BuildTypes, choice)
			}
		case v.Factory:
			if !ship.On && (kind != model.StypePod || race.Pods) && model.Shipdata[kind][model.AbilBuild]&model.Shipdata[model.OtypeFactory][model.AbilConstruct] != 0 {
				v.BuildTypes = append(v.BuildTypes, choice)
			}
		case controlsShip && int(ship.Type) < len(model.ShipLetters) && ship.Alive && ship.Damage == 0 && ship.Popn != 0:
			if canBuildThis(kind, race, &reason) && canBuildOnShip(kind, race, ship, &reason) {
				v.BuildTypes = append(v.BuildTypes, choice)
			}
		}
	}
	s.completionPlaces(p, g, dir, &v)
	// Profile exposes race numbers and names to ordinary players. Governor
	// rosters, credentials, and online/hidden presence are never projected.
	for _, race := range s.races {
		if race == nil || race.Dissolved || race.God || race.PlayerNum < 1 || race.PlayerNum > model.MaxPlayers {
			continue
		}
		label := strconv.Itoa(race.PlayerNum)
		if completionToken(race.Name) {
			label = race.Name
		}
		addCompletionChoice(&v.Races, strconv.Itoa(race.PlayerNum), label, &v.Truncated)
	}
	if location.valid {
		s.completionShips(p, g, dir, &v)
	}
	return v
}

func (s *State) completionScopeAllows(name string, id net.Identity, scope string, controlsShip, factory bool) bool {
	planet := scope == "planet"
	switch name {
	case "announce":
		star := s.announcementStar(id.PlayerNum, id.Governor, false)
		return star != nil && star.IsInhabited(id.PlayerNum)
	case "telegram":
		return scope == "star" || planet
	case "capture", "defend", "deploy", "enslave", "mobilize", "move", "route", "sell", "survey", "tech", "transfer", "walk":
		return planet
	case "make", "mod":
		return factory
	case "upgrade":
		return controlsShip && !factory
	}
	return true
}

// Reject command delimiters and controls instead of changing stored names.
func completionToken(value string) bool {
	return value != "" && len(value) <= 48 && !strings.ContainsAny(value, "/#<>&") &&
		strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

func addCompletionChoice(out *[]engine.CompletionChoice, value, label string, truncated *bool) {
	if len(*out) >= completionLimit {
		*truncated = true
		return
	}
	*out = append(*out, engine.CompletionChoice{Value: value, Label: label})
}

func (s *State) completionPlaces(p, g int, dir model.Directory, v *engine.BrowserCompletion) {
	add := func(path string, level uint8, number, orbit int) {
		// getplace uses first prefix match, including a hidden earlier star.
		// Only offer paths that the actual parser maps to the intended place.
		where := s.getplace(p, g, path, false)
		if !where.Err && where.Level == level && int(where.StarNum) == number && (level != model.LevelPlan || int(where.PlanetNum) == orbit) {
			addCompletionChoice(&v.Places, path, "", &v.Truncated)
		}
	}
	addCompletionChoice(&v.Places, "/", "", &v.Truncated)
	if v.Scope != "unavailable" {
		addCompletionChoice(&v.Places, ".", "", &v.Truncated)
	}
	addStar := func(n int, star *model.Star) {
		if star == nil || n != int(star.Number) || !star.IsExplored(p) || !completionToken(star.Name) || strings.HasPrefix(star.Name, ".") {
			return
		}
		addCompletionChoice(&v.Stars, star.Name, "", &v.Truncated)
		add("/"+star.Name, model.LevelStar, n, 0)
		for i, name := range star.PlanetNames {
			if !completionToken(name) || strings.HasPrefix(name, ".") || s.exploredPlanet(p, star, i) == nil {
				continue
			}
			if dir.Level == model.LevelStar && dir.StarNum == star.Number {
				add(name, model.LevelPlan, n, i)
			}
			add("/"+star.Name+"/"+name, model.LevelPlan, n, i)
		}
	}
	// Prioritize the current system before distant explored entries.
	local := -1
	if (dir.Level == model.LevelStar || dir.Level == model.LevelPlan) && int(dir.StarNum) < len(s.stars) {
		local = int(dir.StarNum)
		addStar(local, s.stars[local])
	}
	for n, star := range s.stars {
		if n != local {
			addStar(n, star)
		}
	}
}

func (s *State) completionShips(p, g int, dir model.Directory, v *engine.BrowserCompletion) {
	var head uint32
	switch dir.Level {
	case model.LevelUniv:
		head = s.sdata.Ships
	case model.LevelStar:
		head = s.stars[dir.StarNum].Ships
	case model.LevelPlan:
		if !s.stars[dir.StarNum].IsExplored(p) || s.exploredPlanet(p, s.stars[dir.StarNum], int(dir.PlanetNum)) == nil {
			return
		}
		head = s.planet(int(dir.StarNum), int(dir.PlanetNum)).Ships
	case model.LevelShip:
		if !authorized(g, s.ships[dir.ShipNo]) {
			return
		}
		head = s.ships[dir.ShipNo].Ships
	}
	if dir.Level == model.LevelStar && !s.stars[dir.StarNum].IsExplored(p) {
		return
	}

	seen := map[uint32]bool{}
	for n := head; n != 0; {
		sh := s.ships[n]
		if len(seen) == 2048 || seen[n] || sh == nil || sh.Number != n {
			v.Truncated = true
			break
		}
		seen[n] = true
		n = sh.NextShip
		if !sh.Alive || int(sh.Owner) != p || !authorized(g, sh) || int(sh.Type) >= len(model.ShipLetters) ||
			sh.WhatOrbits != dir.Level || dir.Level == model.LevelShip && sh.DestShipNo != dir.ShipNo ||
			(dir.Level == model.LevelPlan || dir.Level == model.LevelStar) && sh.StOrbits != dir.StarNum ||
			dir.Level == model.LevelPlan && sh.PNumOrbits != dir.PlanetNum {
			continue
		}
		if len(v.Ships) == completionLimit {
			v.Truncated = true
			break
		}
		value := "#" + strconv.FormatUint(uint64(sh.Number), 10)
		v.Ships = append(v.Ships, engine.CompletionShip{CompletionChoice: engine.CompletionChoice{Value: value, Label: model.ShipNames[sh.Type]},
			Type: string(model.ShipLetters[sh.Type]), Roles: completionShipRoles(sh)})
	}
	slices.SortFunc(v.Ships, func(a, b engine.CompletionShip) int { return strings.Compare(a.Value, b.Value) })
}

func completionShipRoles(sh *model.Ship) []string {
	roles := []string{}
	if sh.Docked {
		roles = append(roles, "launch", "load", "unload")
	} else {
		roles = append(roles, "dock", "land", "jettison")
	}
	if sh.Type == model.StypeMine && sh.On && !sh.Docked {
		roles = append(roles, "detonate")
	}
	if sh.Type == model.OtypeTransDev {
		roles = append(roles, "transport")
	}
	if sh.Type == model.OtypeGov && landed(sh) {
		roles = append(roles, "capital")
	}
	if sh.Type == model.OtypeAFV && landed(sh) {
		roles = append(roles, "walk")
	}
	if model.Shipdata[sh.Type][model.AbilHanger] > 0 {
		roles = append(roles, "carrier")
	}
	if sh.Active && (sh.Type == model.OtypeTransDev || sh.Popn > 0 || shipMaxCrew(sh) == 0) {
		add := func(names ...string) {
			for _, name := range names {
				roles = append(roles, "order:"+name)
			}
		}
		if sh.CanBombard(model.Shipdata) {
			add("defense", "protect", "bombard", "retaliate", "salvo")
		}
		if sh.HyperDrive.Has && !sh.Docked {
			add("jump")
		}
		if sh.Type == model.StypeMissile {
			add("impact", "scatter")
		}
		if speedRating(sh) {
			add("speed", "navigate")
			if !sh.Docked {
				add("destination")
			}
			if shipMaxCrew(sh) > 0 {
				add("evade")
			}
		}
		if sh.Primary != 0 {
			add("primary")
		}
		if sh.Secondary != 0 {
			add("secondary")
		}
		if sh.Laser != 0 {
			add("focus")
			if sh.Mounted && sh.CanBombard(model.Shipdata) {
				add("laser")
			}
		}
		if sh.Type == model.StypeMine || sh.Type == model.OtypeGR {
			add("explosive", "radiative")
		}
		switch sh.Type {
		case model.StypeMine:
			add("trigger")
		case model.OtypeTerra, model.OtypePlow:
			add("move")
		case model.OtypeTransDev:
			add("transport")
		case model.StypeMirror:
			add("intensity")
		}
		if canAim(sh) {
			add("aim")
		}
		if hasSwitch(sh) {
			add("on")
			if sh.Type != model.OtypeFactory && sh.WhatOrbits != model.LevelShip {
				add("switch")
			}
			if sh.Type != model.OtypeFactory || !sh.On {
				add("off")
			}
		}
		add("merchant")
	}
	return roles
}
