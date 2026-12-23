package game

import (
	"fmt"
	"strings"

	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

type commandAccess uint8

const (
	standardCommand commandAccess = iota
	godOnly
	noGuest
	leaderOnly
	guestMayList
	leaderNoGuest
)

type commandSpec struct {
	name        string
	alias       string
	run         func(*State, int, int, []string, net.Responder)
	access      commandAccess
	whilePaused bool
}

var playerCommands []commandSpec

func init() {
	// Help reads this catalog when invoked. Initialize the handler table
	// here to keep that runtime dependency out of package initialization.
	playerCommands = []commandSpec{
		{name: "who", run: (*State).cmdWho, whilePaused: true},
		{name: "quit", run: (*State).cmdQuit, whilePaused: true},
		{name: "help", run: (*State).cmdHelp, whilePaused: true},
		{name: "announce", run: (*State).cmdAnnounce},
		{name: "broadcast", run: (*State).cmdBroadcast},
		{name: "shout", run: (*State).cmdShout, access: godOnly},
		{name: "examine", run: (*State).cmdExamine},
		{name: "survey", run: (*State).cmdSurvey},
		{name: "build", run: (*State).cmdBuild},
		{name: "upgrade", run: (*State).cmdUpgrade},
		{name: "make", run: (*State).cmdMake},
		{name: "mod", run: (*State).cmdMod, alias: "modify"},
		{name: "sell", run: (*State).cmdSell, access: noGuest},
		{name: "bid", run: (*State).cmdBid, access: guestMayList},
		{name: "map", run: (*State).cmdMap},
		{name: "move", run: (*State).cmdMove},
		{name: "deploy", run: (*State).cmdDeploy},
		{name: "walk", run: (*State).cmdWalk},
		{name: "order", run: (*State).cmdOrder},
		{name: "fire", run: (*State).cmdFire, access: noGuest},
		{name: "bombard", run: (*State).cmdBombard, access: noGuest},
		{name: "defend", run: (*State).cmdDefend},
		{name: "detonate", run: (*State).cmdDetonate, access: noGuest},
		{name: "cew", run: (*State).cmdCEW},
		{name: "land", run: (*State).cmdLand},
		{name: "launch", run: (*State).cmdLaunch},
		{name: "load", run: (*State).cmdLoad},
		{name: "unload", run: (*State).cmdUnload},
		{name: "jettison", run: (*State).cmdJettison},
		{name: "dump", run: (*State).cmdDump, access: leaderNoGuest},
		{name: "transfer", run: (*State).cmdTransfer, access: noGuest},
		{name: "mount", run: (*State).cmdMount},
		{name: "unmount", run: (*State).cmdUnmount},
		{name: "route", run: (*State).cmdRoute},
		{name: "scrap", run: (*State).cmdScrap},
		{name: "declare", run: (*State).cmdDeclare, access: leaderOnly},
		{name: "tech", run: (*State).cmdTech},
		{name: "power", run: (*State).cmdPower},
		{name: "block", run: (*State).cmdBlock},
		{name: "telegram", run: (*State).cmdTelegram, alias: "send"},
		{name: "read", run: (*State).cmdRead},
		{name: "name", run: (*State).cmdName},
		{name: "profile", run: (*State).cmdProfile},
		{name: "treasury", run: dispatchTreasury},
		{name: "toggle", run: (*State).cmdToggle},
		{name: "capture", run: (*State).cmdCapture},
		{name: "cs", run: (*State).cmdCS},
		{name: "dock", run: (*State).cmdDock},
		{name: "orbit", run: (*State).cmdOrbit},
		{name: "zoom", run: (*State).cmdZoom},
		{name: "analysis", run: (*State).cmdAnalysis},
		{name: "autoreport", run: (*State).cmdAutoreport},
		{name: "max", run: (*State).cmdMax},
		{name: "relation", run: (*State).cmdRelation},
		{name: "enslave", run: (*State).cmdEnslave},
		{name: "capital", run: (*State).cmdCapital, access: leaderOnly},
		{name: "mobilize", run: (*State).cmdMobilize},
		{name: "dissolve", run: (*State).cmdDissolve, access: leaderNoGuest},
		{name: "fuel", run: (*State).cmdFuel},
		{name: "victory", run: (*State).cmdVictory},
		{name: "rst", run: (*State).cmdRST},
		{name: "explore", run: (*State).cmdExplore},
	}
}

// Reserve original C spellings, including exact-only synonyms below. They
// still make a prefix ambiguous when Go would otherwise select another verb.
// Include the optional C verbs so authorization and feature switches never
// make a shorter word fall through to a different handler.
var legacyOnlyVerbs = [...]string{
	"allocate", "arm", "disarm", "assault", "bless", "'", "think", "center",
	"distance", "dismount", "governors", "appoint", "revoke", "grant", "give",
	"highlight", "identify", "whois", "insurgency", "invite", "memcheck", "memreset", "emulate",
	"motto", "page", "pay", "colonies", "personal", "pledge", "post", "production",
	"purge", "fix", "@@reset", "report", "factories", "repair", "@@shutdown",
	"@@update", "@@segment", "stock", "stats", "ship", "client_survey", "stars",
	"status", "tactical", "tax", "technology", "toxicity", "undock", "uninvite",
	"unpledge", "weapons", "time", "schedule", "vote",
}

// Explicit safe aliases preserve C precedence and Go terminal shortcuts.
// Unlike a catalog alias, a shortcut is an exact match only.
var playerCommandShortcuts = [...]struct{ word, target string }{
	{"c", "cs"}, {"m", "map"}, {"o", "orbit"}, {"h", "help"}, {"wh", "who"},
	{"technology", "tech"}, {"dismount", "unmount"},
}

type resolvedCommand struct {
	spec  *commandSpec
	word  string
	args  []string
	label string
}

func resolvePlayerCommand(text string) resolvedCommand {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return resolvedCommand{label: "empty"}
	}
	word := strings.ToLower(fields[0])
	resolved := resolvedCommand{word: word, args: fields[1:], label: "unknown"}
	target := word
	for _, shortcut := range playerCommandShortcuts {
		if word == shortcut.word {
			target = shortcut.target
			break
		}
	}
	for i := range playerCommands {
		spec := &playerCommands[i]
		if target == spec.name || target == spec.alias {
			resolved.spec, resolved.label = spec, spec.name
			return resolved
		}
	}
	for i := range playerCommands {
		spec := &playerCommands[i]
		if strings.HasPrefix(spec.name, word) || strings.HasPrefix(spec.alias, word) {
			if resolved.spec != nil {
				resolved.spec, resolved.label = nil, "ambiguous"
				return resolved
			}
			resolved.spec = spec
		}
	}
	if resolved.spec == nil {
		return resolved
	}
	for _, name := range legacyOnlyVerbs {
		if strings.HasPrefix(name, word) {
			resolved.spec, resolved.label = nil, "ambiguous"
			return resolved
		}
	}
	resolved.label = resolved.spec.name
	return resolved
}

func (s *State) commandPrincipal(player, governor int) *model.Race {
	if player < 1 || player > len(s.races) || player > model.MaxPlayers {
		return nil
	}
	race := s.races[player-1]
	if race == nil || race.PlayerNum != player || race.Dissolved || governor < 0 ||
		governor >= len(race.Governor) || governor > int(race.Governors) || !race.Governor[governor].Active {
		return nil
	}
	return race
}

func (s *State) commandRefusal(spec *commandSpec, player, governor int, args []string) string {
	if spec == nil {
		return ""
	}
	race := s.commandPrincipal(player, governor)
	if race == nil {
		return "Invalid command authority.\n"
	}
	switch spec.access {
	case standardCommand:
	case godOnly:
		if !race.God {
			return "This command requires God privilege.\n"
		}
	case guestMayList:
		if race.Guest && len(args) >= 2 {
			return "Guest races cannot bid.\n"
		}
	case leaderOnly, noGuest, leaderNoGuest:
		if spec.access != leaderOnly && race.Guest {
			return "Guest races may not use this command.\n"
		}
		if spec.access != noGuest && governor != 0 {
			if spec.name == "capital" {
				return "Only the race leader may designate the capital.\n"
			}
			return "Only the race leader may " + spec.name + ".\n"
		}
	default:
		return "Invalid command authority.\n"
	}
	return ""
}

func (s *State) dispatchCommand(cmd *command, resolved resolvedCommand) {
	// Test-only fault injection stays inside the execution boundary.
	if s.testHooks != nil && s.testHooks.panicVerb != "" && resolved.word == s.testHooks.panicVerb {
		panic("injected handler panic (test)")
	}
	if resolved.spec != nil {
		resolved.spec.run(s, cmd.playerNum, cmd.governor, resolved.args, cmd.sess)
	} else if resolved.label == "unknown" {
		_ = cmd.sess.Send(fmt.Sprintf("Unknown command '%s'. Type 'help' for a list of commands.\n", resolved.word))
	}
}

func dispatchTreasury(s *State, player, governor int, _ []string, sess net.Responder) {
	s.cmdTreasury(player, governor, sess)
}
