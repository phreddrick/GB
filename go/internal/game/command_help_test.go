package game

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPlayerHelpCatalog(t *testing.T) {
	if len(playerHelp) != len(playerCommands) {
		t.Fatal("every dispatched verb needs an explicit help topic")
	}
	for _, spec := range playerCommands {
		topic, ok := playerHelp[spec.name]
		if !ok || !strings.HasPrefix(topic.usage, spec.name) || topic.details == "" || !topic.limited && topic.example == "" {
			t.Errorf("incomplete topic for %q", spec.name)
		}
	}
	for _, alias := range playerCommandShortcuts {
		if resolved := resolvePlayerCommand(alias.word); resolved.spec == nil || resolved.spec.name != alias.target {
			t.Errorf("shortcut %q does not resolve to %q", alias.word, alias.target)
		}
	}
}

func helpNames(t *testing.T, reply string) []string {
	t.Helper()
	body, found := strings.CutPrefix(reply, "Available commands:\n")
	list, _, separated := strings.Cut(body, "\n\n")
	if !found || !separated {
		t.Fatalf("unexpected help index: %q", reply)
	}
	return strings.Fields(list)
}

func TestPlayerHelpWithoutDocs(t *testing.T) {
	s, store, cfg := newTestEngine(t, true)
	absent := filepath.Join(t.TempDir(), "no-docs")
	var star, planet string
	onActor(t, s, func() {
		cfg.DocsDir = absent
		s.stars[0].SetExplored(1)
		s.planets[0][0].Info[0].Explored = true
		star, planet = s.stars[0].Name, s.stars[0].PlanetNames[0]
	})
	before := digest(t, store)
	index := runAdmissionCommand(t, s, 1, 0, "help")
	names := helpNames(t, index)
	for _, want := range strings.Fields("cs orbit map profile treasury survey bid defend help who quit") {
		if !slices.Contains(names, want) {
			t.Errorf("missing available command %q", want)
		}
	}
	for _, unwanted := range strings.Fields("c send modify shout dissolve victory zoom assault repair @@update") {
		if slices.Contains(names, unwanted) {
			t.Errorf("index advertised %q", unwanted)
		}
	}
	if !slices.IsSorted(names) || len(index) > 1024 || !strings.Contains(index, "Start with:") {
		t.Fatal("index must be sorted, compact and include the beginner path")
	}
	for topic, want := range map[string]string{
		"cs": "cs -d <place>", "orbit": "a ship's hold", "map": "without changing scope",
		"profile": "player-number", "treasury": "issuing governor", "survey": "planet your race has explored",
	} {
		got := runAdmissionCommand(t, s, 1, 0, "help "+topic)
		if !strings.Contains(got, want) || !strings.Contains(got, "Example:") {
			t.Errorf("help %s: %q", topic, got)
		}
	}
	for spelling, command := range map[string]string{
		"c": "cs", "m": "map", "o": "orbit", "wh": "who", "q": "quit", "send": "telegram",
		"modify": "mod", "su": "survey", "SURVEY": "survey", "h": "help",
	} {
		a := runAdmissionCommand(t, s, 1, 0, "h "+spelling)
		b := runAdmissionCommand(t, s, 1, 0, "help "+command)
		if a != b || !strings.HasPrefix(a, "Usage: "+command) {
			t.Errorf("help %s did not use canonical %s: %q", spelling, command, a)
		}
	}
	for input, want := range map[string]string{
		"help la": "Ambiguous help topic", "help se": "Ambiguous help topic",
		"help s": "Ambiguous help topic", "help unknown": "Unknown help topic",
		"help assault": "Unknown help topic", "help ../cs": "Unknown help topic",
		"help cs /": "Usage: help [command]", "help zoom": "does not zoom those views",
		"help " + strings.Repeat("x", 4096): "Unknown help topic",
	} {
		got := runAdmissionCommand(t, s, 1, 0, input)
		if !strings.Contains(got, want) || len(got) >= 2048 {
			t.Errorf("unexpected help diagnostic: %q", got)
		}
	}
	if digest(t, store) != before || s.Mode() != ModeServing {
		t.Fatal("requesting help changed durable state or engine mode")
	}
	// Exercise the documented discovery path through the real dispatch entry point.
	for _, step := range []struct{ command, want string }{
		{"cs /", ""}, {"orbit", star}, {"map /" + star, planet}, {"cs /" + star, ""},
		{"orbit", planet}, {"cs /" + star + "/" + planet, ""}, {"survey", "Key:"},
		{"profile", "Testers"}, {"treasury", "You have: 1000"},
	} {
		if got := runAdmissionCommand(t, s, 1, 0, step.command); !strings.Contains(got, step.want) {
			t.Errorf("beginner path %q: %q", step.command, got)
		}
	}
}

func TestPlayerHelpAvailability(t *testing.T) {
	s, _, cfg := newTestEngine(t, true)
	guest, god := fixtureRace(t, 2, "Guest", "pw-guest"), fixtureRace(t, 3, "Steward", "pw-steward")
	guest.Guest = true
	god.God = true
	onActor(t, s, func() {
		s.races = append(s.races[:1], guest, god)
		s.races[0].Governor[1].Active = true
		cfg.Market, cfg.Defense, cfg.Victory, cfg.Dissolve = true, true, true, true
	})
	for _, tc := range []struct {
		player, governor int
		input, want      string
	}{
		{1, 0, "help sho", "requires God privilege"}, {3, 0, "help sho", "Usage: shout"},
		{2, 0, "help fir", "Guest races"}, {2, 0, "help sell", "Guest races"},
		{2, 0, "help bid", "Guest races can list lots only"}, {2, 0, "help dissolve", "Guest races"},
		{1, 1, "help dissolve", "Only the race leader"}, {1, 1, "help capital", "Only the race leader"},
		{1, 1, "help declare", "Only the race leader"}, {1, 1, "help dump", "Only the race leader"},
		{1, 1, "help fire", "Usage: fire"}, {1, 0, "help victory", "Usage: victory"},
		{1, 2, "help announce", "Invalid command authority"},
	} {
		if got := runAdmissionCommand(t, s, tc.player, tc.governor, tc.input); !strings.Contains(got, tc.want) {
			t.Errorf("player %d/%d %s: %q", tc.player, tc.governor, tc.input, got)
		}
	}
	for _, tc := range []struct {
		player, governor int
		yes, no          string
	}{
		{1, 0, "dissolve sell fire capital", "shout"}, {2, 0, "bid help", "dissolve sell fire shout dump transfer"},
		{3, 0, "dissolve shout", "zoom"}, {1, 1, "fire bid", "capital declare dump dissolve"},
	} {
		names := helpNames(t, runAdmissionCommand(t, s, tc.player, tc.governor, "help"))
		for _, verb := range strings.Fields(tc.yes) {
			if !slices.Contains(names, verb) {
				t.Errorf("expected %s for %d/%d", verb, tc.player, tc.governor)
			}
		}
		for _, verb := range strings.Fields(tc.no) {
			if slices.Contains(names, verb) {
				t.Errorf("unexpected %s for %d/%d", verb, tc.player, tc.governor)
			}
		}
	}
	onActor(t, s, func() { cfg.Market, cfg.Defense, cfg.Victory, cfg.Dissolve = false, false, false, false })
	names := helpNames(t, runAdmissionCommand(t, s, 1, 0, "help"))
	for _, verb := range strings.Fields("bid sell defend victory dissolve") {
		if slices.Contains(names, verb) || !strings.Contains(runAdmissionCommand(t, s, 1, 0, "help "+verb), "not enabled") {
			t.Errorf("help advertised disabled feature %s", verb)
		}
	}
	onActor(t, s, func() { s.setMode(ModeQuiesced) })
	index := runAdmissionCommand(t, s, 1, 0, "help")
	if !slices.Equal(helpNames(t, index), []string{"help", "quit", "who"}) || strings.Contains(index, "Start with:") {
		t.Fatalf("paused availability: %q", index)
	}
	if got := runAdmissionCommand(t, s, 1, 0, "help cs"); !strings.Contains(got, "paused") {
		t.Errorf("paused help topic: %q", got)
	}
}

func TestPlayerHelpLocalNotesAreSupplementalAndBounded(t *testing.T) {
	s, _, cfg := newTestEngine(t, true)
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("help", "Operator note for the help topic.")
	write("cs", "Local navigation note.\r\n")
	write("send", "Local telegram note.")
	write("survey", strings.Repeat("x", maxLocalHelpBytes+1))
	write("map", "\x1b[2Junsafe terminal escape")
	write("shout", "restricted operator note")
	write("assault", "C-only note")
	if err := os.Symlink(filepath.Join(dir, "cs.txt"), filepath.Join(dir, "orbit.txt")); err != nil {
		t.Fatal(err)
	}
	onActor(t, s, func() { cfg.DocsDir = dir })
	for input, want := range map[string]string{"help c": "Local navigation note.", "help help": "Operator note for the help topic.", "help telegram": "Local telegram note.", "help send": "Local telegram note."} {
		got := runAdmissionCommand(t, s, 1, 0, input)
		if usage, local := strings.Index(got, "Usage:"), strings.Index(got, "Local notes:\n"+want); usage < 0 || local <= usage {
			t.Errorf("local notes must follow built-ins: %q", got)
		}
	}
	for _, input := range []string{"help", "help survey", "help map", "help orbit", "help shout", "help assault"} {
		got := runAdmissionCommand(t, s, 1, 0, input)
		if strings.Contains(got, "Local notes:") || len(got) >= maxLocalHelpBytes {
			t.Errorf("unsafe or unavailable local note for %s", input)
		}
	}
	write("telegram", "Canonical note takes priority.")
	if got := runAdmissionCommand(t, s, 1, 0, "help send"); !strings.Contains(got, "Canonical note takes priority.") || strings.Contains(got, "Local telegram note.") {
		t.Error("the canonical note must take priority over an alias note")
	}
	write("cs", strings.Repeat("x", maxLocalHelpBytes))
	got := runAdmissionCommand(t, s, 1, 0, "help cs")
	if !strings.Contains(got, "Local notes:\n") || len(got) > 4096 {
		t.Fatal("exact-limit local note was dropped or generated an oversized reply")
	}
}
