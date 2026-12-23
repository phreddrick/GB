package game

// commands.go contains stub implementations of player commands not yet ported.
// Each function signature mirrors the pattern used in the C source:
//   func (s *State) cmdFoo(playerNum, governor int, args []string, sess net.Responder)
//
// Full implementations will be added in subsequent phases of the port.
// The stubs emit a "not yet implemented" message so the server is runnable
// without crashing.

// Implemented in other files:
//   cmdBuild      — build.go
//   cmdUpgrade    — build.go
//   cmdMake       — build.go
//   cmdMod        — build.go
//   cmdSell       — build.go
//   cmdBid        — build.go
//   cmdCS         — commands_cs.go
//   cmdExamine    — commands_tech.go
//   cmdTech       — commands_tech.go
//   cmdDeclare    — commands_tech.go
//   cmdRelation   — commands_tech.go
//   cmdLand       — commands_nav.go
//   cmdLaunch     — commands_nav.go
//   cmdScrap      — commands_nav.go
//   cmdCapture    — commands_nav.go
//   cmdCapital    — commands_misc.go
//   cmdZoom       — commands_misc.go
//   cmdOrbit      — commands_misc.go
//   cmdAutoreport — commands_misc.go
//   cmdMobilize   — commands_misc.go
//   cmdDissolve   — commands_misc.go
//   cmdEnslave    — commands_misc.go
//   cmdFuel       — commands_misc.go
//   cmdAnalysis   — commands_misc.go
//   cmdExplore    — commands_misc.go
//   cmdToggle     — commands_profile.go
//   cmdProfile    — commands_profile.go
//   cmdName       — commands_profile.go
//   cmdMax        — commands_profile.go
//   cmdSurvey     — commands_profile.go
//   cmdMap        — commands_profile.go
//   cmdVictory    — commands_profile.go
//   cmdRST        — commands_profile.go
//   cmdDock       — commands_profile.go
//   cmdFire       — commands_fire.go
//   cmdBombard    — commands_fire.go
//   cmdDefend     — commands_fire.go
//   cmdDetonate   — commands_fire.go
//   cmdCEW        — commands_fire.go
//   cmdPower      — commands_power.go
//   cmdBlock      — commands_power.go
//   cmdTelegram   — commands_teleg.go
//   cmdRead       — commands_teleg.go
//   cmdMove       — commands_move.go
//   cmdDeploy     — commands_move.go
//   cmdWalk       — commands_move.go

import (
	"fmt"

	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func (s *State) cmdWho(p, g int, args []string, sess net.Responder) {
	if s.registry == nil {
		sess.Send("No other players connected.\n")
		return
	}
	players := s.registry.ConnectedPlayers()
	if len(players) == 0 {
		sess.Send("No other players connected.\n")
		return
	}
	sess.Send(" #  Name                 Governor\n")
	for _, info := range players {
		race := s.commandPrincipal(info.PlayerNum, info.Governor)
		if race == nil || (race.Governor[info.Governor].Toggle.Invisible && info.PlayerNum != p && !s.races[p-1].God) {
			continue
		}
		name := race.Name
		godStr := ""
		if race.God {
			godStr = " [God]"
		}
		sess.Send(fmt.Sprintf("%2d  %-20s  %d%s\n", info.PlayerNum, name, info.Governor, godStr))
	}
}

func (s *State) cmdQuit(p, g int, args []string, sess net.Responder) {
	if browserSession(sess) {
		_ = sess.Send("Use Sign out to leave the browser session.\n")
		return
	}
	sess.Send("\n*** Thank you for playing Galactic Bloodshed ***\n")
	// The WebSocket goroutine will detect the closed connection.
	type closer interface{ Close() }
	if c, ok := sess.(closer); ok {
		c.Close()
	}
}

func (s *State) cmdAnnounce(p, g int, args []string, sess net.Responder) {
	if len(args) == 0 {
		sess.Send("Usage: announce <message>\n")
		return
	}
	race := s.raceByNum(p)
	star := s.announcementStar(p, g, race.God)
	if star == nil {
		_ = sess.Send("Choose a star scope to announce, or use broadcast for a global message.\n")
		return
	}
	if !race.God && !star.IsInhabited(p) {
		_ = sess.Send("You do not inhabit this system.\n")
		return
	}
	msg := fmt.Sprintf("[%s announces]: %s\n", race.Name, joinArgs(args))
	s.deliverPlayerMessage(p, g, msg, false, star)
}

// A directly orbiting ship's current star overrides its directory cache.
// A universe scope or a ship without a verified exterior star has no audience.
func (s *State) announcementStar(p, g int, god bool) *model.Star {
	dir := s.dirs[p-1][g]
	star, planet, level := dir.StarNum, dir.PlanetNum, dir.Level
	if level == model.LevelShip {
		ship := s.ships[dir.ShipNo]
		if ship == nil || ship.Number != dir.ShipNo || !ship.Alive || !god && int(ship.Owner) != p {
			return nil
		}
		star, planet, level = ship.StOrbits, ship.PNumOrbits, ship.WhatOrbits
	}
	if int(star) >= len(s.stars) {
		return nil
	}
	system := s.stars[star]
	if system == nil || system.Number != star {
		return nil
	}
	if level == model.LevelStar || (level == model.LevelPlan && s.planetAtOrbit(system, int(planet)) != nil) {
		return system
	}
	return nil
}

func (s *State) cmdBroadcast(p, g int, args []string, sess net.Responder) {
	if len(args) == 0 {
		sess.Send("Usage: broadcast <message>\n")
		return
	}
	msg := fmt.Sprintf("[%s broadcasts]: %s\n", s.raceByNum(p).Name, joinArgs(args))
	s.deliverPlayerMessage(p, g, msg, false, nil)
	_ = sess.Send(msg)
}

func (s *State) cmdShout(p, g int, args []string, sess net.Responder) {
	if len(args) == 0 {
		_ = sess.Send("Usage: shout <message>\n")
		return
	}
	msg := fmt.Sprintf("[%s shouts]: %s\n", s.raceByNum(p).Name, joinArgs(args))
	s.deliverPlayerMessage(p, g, msg, true, nil)
	_ = sess.Send(msg)
}

// Player chat selects current actor principals. System announcements use their
// own delivery paths and remain independent of player gag and scope.
func (s *State) deliverPlayerMessage(p, g int, msg string, ignoreGag bool, star *model.Star) {
	if s.registry == nil {
		return
	}
	accept := func(player, governor int) bool {
		if player == p && governor == g {
			return false
		}
		other := s.commandPrincipal(player, governor)
		return other != nil && (ignoreGag || !other.Governor[governor].Toggle.Gag) &&
			(star == nil || (other.God || star.IsInhabited(player)) &&
				s.announcementStar(player, governor, other.God) == star)
	}
	s.deliverToGovernors(msg, accept)
}

// A private telegram needs to know whether the addressee received a live
// copy. Evaluate both the audience and the actual session on the actor.
func (s *State) deliverToGovernors(msg string, accept func(int, int) bool) bool {
	if s.registry == nil {
		return false
	}
	if registry, ok := s.registry.(interface {
		DeliverPlayerMessage(string, func(net.Identity) bool) bool
	}); ok {
		return registry.DeliverPlayerMessage(msg, func(ident net.Identity) bool {
			return accept(ident.PlayerNum, ident.Governor) && s.validSession(ident)
		})
	}
	// Registries without per-session identity can deliver only by governor.
	delivered := false
	seen := make(map[[2]int]bool)
	for _, receiver := range s.registry.ConnectedPlayers() {
		pair := [2]int{receiver.PlayerNum, receiver.Governor}
		if !seen[pair] && accept(pair[0], pair[1]) {
			seen[pair] = true
			if s.registry.Notify(pair[0], pair[1], msg) {
				delivered = true
			}
		}
	}
	return delivered
}

// cmdSurvey is implemented in commands_profile.go.
// cmdBuild is implemented in build.go.
// cmdMap is implemented in commands_profile.go.

// cmdMove, cmdDeploy, cmdWalk are implemented in commands_move.go.

// cmdOrder is implemented in commands_order.go.
// cmdRoute is implemented in commands_order.go.

// cmdFire, cmdBombard, cmdDefend, cmdDetonate, cmdCEW are implemented in commands_fire.go.

//   cmdLoad      — commands_load.go
//   cmdUnload    — commands_load.go
//   cmdJettison  — commands_load.go
//   cmdDump      — commands_load.go
//   cmdTransfer  — commands_load.go
//   cmdMount     — commands_load.go
//   cmdUnmount   — commands_load.go

// cmdPower and cmdBlock are implemented in commands_power.go.

// cmdTelegram is implemented in commands_teleg.go.
// cmdRead is implemented in commands_teleg.go.

// cmdName, cmdProfile, cmdToggle, cmdDock, cmdMax are implemented in commands_profile.go.

// cmdVictory and cmdRST are implemented in commands_profile.go.

// joinArgs concatenates command arguments with spaces.
func joinArgs(args []string) string {
	result := ""
	for i, a := range args {
		if i > 0 {
			result += " "
		}
		result += a
	}
	return result
}
