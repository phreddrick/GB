package game

import (
	"context"
	"io"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/phreddrick/GB/go/internal/browserapi"
	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/net"
)

const maxLocalHelpBytes = 2048

func (s *State) cmdHelp(player, governor int, args []string, sess net.Responder) {
	switch len(args) {
	case 0:
		_ = sess.Send(s.formatHelpIndex(player, governor, browserSession(sess)))
	case 1:
		if browserSession(sess) {
			resolved := resolvePlayerCommand(args[0])
			if resolved.spec != nil && !browserHelpCommand(resolved.spec) {
				_ = sess.Send("Unavailable in the browser console. Use Help for available commands.\n")
				return
			}
		}
		_ = sess.Send(s.commandHelpTopic(player, governor, args[0]))
	default:
		_ = sess.Send("Usage: help [command]\n")
	}
}

func browserSession(sess net.Responder) bool {
	b, ok := sess.(interface{ BrowserConsole() bool })
	return ok && b.BrowserConsole()
}

func browserHelpCommand(spec *commandSpec) bool {
	return spec.name != "quit" && spec.access != godOnly && !playerHelp[spec.name].limited
}

func (s *State) helpNames(player, governor int, browser bool) []string {
	names := []string{}
	for i := range playerCommands {
		spec := &playerCommands[i]
		if topic, ok := playerHelp[spec.name]; ok && !topic.limited && (!browser || browserHelpCommand(spec)) && s.helpRefusal(spec, player, governor) == "" {
			names = append(names, spec.name)
		}
	}
	sort.Strings(names)
	return names
}

func (s *State) formatHelpIndex(player, governor int, browser bool) string {
	names := s.helpNames(player, governor, browser)
	var out strings.Builder
	out.WriteString("Available commands:\n")
	width := 0
	for _, name := range names {
		if width+len(name)+2 > 76 {
			out.WriteByte('\n')
			width = 0
		}
		if width > 0 {
			out.WriteString("  ")
			width += 2
		}
		out.WriteString(name)
		width += len(name)
	}
	out.WriteString("\n\nType 'help <command>' for usage. Use the full name if a prefix is ambiguous.\n")
	if s.Mode().AcceptsCommands() && !s.draining.Load() {
		out.WriteString("Start with: help cs, help orbit, help map, help profile, help treasury, help survey.\n")
	}
	return out.String()
}

func (s *State) commandHelpTopic(player, governor int, word string) string {
	resolved := resolvePlayerCommand(word)
	if resolved.label == "ambiguous" {
		return "Ambiguous help topic. Use the full command name.\n"
	}
	if resolved.spec == nil {
		return "Unknown help topic. Type 'help' for the available commands.\n"
	}
	spec := resolved.spec
	if why := s.helpRefusal(spec, player, governor); why != "" {
		return spec.name + " is unavailable. " + why
	}
	topic, ok := playerHelp[spec.name]
	if !ok {
		return "Usage help is unavailable for " + spec.name + ".\n"
	}
	var out strings.Builder
	out.WriteString("Usage: " + topic.usage + "\n" + topic.details + "\n")
	aliases := helpAliases(spec)
	if len(aliases) > 0 {
		out.WriteString("Aliases: " + strings.Join(aliases, ", ") + "\n")
	}
	if topic.example != "" {
		out.WriteString("Example: " + topic.example + "\n")
	}
	if !topic.limited {
		if note := localHelpNote(s.cfg.DocsDir, append([]string{spec.name}, aliases...)); note != "" {
			out.WriteString("\nLocal notes:\n" + note + "\n")
		}
	}
	return out.String()
}

// Use dispatch's authorization first. These additional restrictions are in
// the handlers themselves. Scope and object prerequisites belong in the text
// so the player can find a command before entering its required scope.
func (s *State) helpRefusal(spec *commandSpec, player, governor int) string {
	if why := s.commandRefusal(spec, player, governor); why != "" {
		return why
	}
	if !spec.whilePaused && (!s.Mode().AcceptsCommands() || s.draining.Load()) {
		return "Gameplay commands are paused.\n"
	}
	switch spec.name {
	case "bid", "sell":
		if !s.cfg.Market {
			return "The commodity market is not enabled.\n"
		}
		if race := s.raceByNum(player); spec.name == "sell" && race != nil && race.Guest {
			return "Guest races cannot sell commodities.\n"
		}
	case "defend":
		if !s.cfg.Defense {
			return "Planetary defense is not enabled.\n"
		}
	case "victory":
		if !s.cfg.Victory {
			return "Victory conditions are not enabled.\n"
		}
	case "dissolve":
		if !s.cfg.Dissolve {
			return "Dissolution is not enabled.\n"
		}
	case "capital", "declare", "dump":
		if governor != 0 {
			return "Only the race leader may use this command.\n"
		}
	}
	return ""
}

// The name comes from the catalog, never from a player-supplied filename.
// Sections are supplementary and operator-managed, not executable content.
func localHelpNote(dir string, names []string) string {
	if dir == "" {
		return ""
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	for _, name := range names {
		if note := readLocalHelpNote(root, name+".txt"); note != "" {
			return note
		}
	}
	return ""
}

func readLocalHelpNote(root *os.Root, filename string) string {
	info, err := root.Lstat(filename)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxLocalHelpBytes {
		return ""
	}
	file, err := root.Open(filename)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(file, maxLocalHelpBytes+1))
	if err != nil || len(data) > maxLocalHelpBytes || !utf8.Valid(data) {
		return ""
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, r := range text {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Cf, r) {
			return ""
		}
	}
	return strings.TrimSpace(text)
}

func helpAliases(spec *commandSpec) []string {
	aliases := []string{}
	if spec.alias != "" {
		aliases = append(aliases, spec.alias)
	}
	for _, shortcut := range playerCommandShortcuts {
		if shortcut.target == spec.name {
			aliases = append(aliases, shortcut.word)
		}
	}
	return aliases
}

func (s *State) BrowserHelp(ctx context.Context, id net.Identity, name string) (engine.BrowserHelp, error) {
	return call(s, ctx, opBrowserHelp, func() (engine.BrowserHelp, error) {
		if err := s.authorizeBrowserRead(id); err != nil {
			return engine.BrowserHelp{}, err
		}
		v := engine.BrowserHelp{Commands: []string{}}
		if name == browserapi.ShipTypesTopic || name == browserapi.PlanetBuildTypesTopic {
			v.ShipTypes = browserShipTypes(name == browserapi.PlanetBuildTypesTopic)
			return v, nil
		}
		// God accounts cannot acquire a browser command ticket.
		if !id.God {
			v.Commands = s.helpNames(id.PlayerNum, id.Governor, true)
		}
		if name == "" {
			return v, nil
		}
		i := sort.SearchStrings(v.Commands, name)
		if i == len(v.Commands) || v.Commands[i] != name {
			return engine.BrowserHelp{}, engine.ErrSurveyNotFound
		}
		spec := resolvePlayerCommand(name).spec
		aliases := helpAliases(spec)
		topic := playerHelp[name]
		v.Topic = &engine.CommandTopic{Name: name, Usage: topic.usage, Details: topic.details, Example: topic.example, Aliases: aliases, Notes: localHelpNote(s.cfg.DocsDir, append([]string{name}, aliases...))}
		return v, nil
	})
}
