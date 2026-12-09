package game

import (
	"strings"
	"testing"

	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

// These requests go through the same actor queue as the WebSocket operator.
func TestCommandAdmissionRefusesBeforeEffects(t *testing.T) {
	s, store, cfg := newTestEngine(t, true)
	registry := &fakeRegistry{}
	onActor(t, s, func() {
		s.SetRegistry(registry)
		cfg.Dissolve = true
		s.races[0].Guest = true
	})
	before := digest(t, store)
	for _, tc := range []struct {
		gov  int
		text string
		want string
	}{
		{0, "shout private fixture", "God privilege"},
		{0, "sho private fixture", "God privilege"},
		{0, "s private fixture", "Ambiguous command"},
		{0, "b private fixture", "Ambiguous command"},
		{0, "u", "Ambiguous command"},
		{1, "broadcast private fixture", "Invalid command authority"},
		{-1, "announce", "Invalid command authority"},
		{0, "bombard", "Guest races"},
		{0, "detonate", "Guest races"},
		{0, "dissolve confirm", "Guest races"},
		{0, "dump", "Guest races"},
		{0, "fire", "Guest races"},
		{0, "transfer", "Guest races"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := runAdmissionCommand(t, s, 1, tc.gov, tc.text); !strings.Contains(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if mode := s.Mode(); mode != ModeServing {
				t.Errorf("refusal left engine in %s", mode)
			}
		})
	}
	if digest(t, store) != before {
		t.Error("a rejected command changed the store")
	}
	if got := registry.all(); got != "" {
		t.Errorf("rejected commands produced deliveries: %q", got)
	}
}

func TestCommandAdmissionPreservesExactAuthority(t *testing.T) {
	s, store, cfg := newTestEngine(t, true)
	onActor(t, s, func() {
		cfg.Dissolve = true
		s.races[0].Governor[1].Active = true
	})
	before := digest(t, store)
	if got := runAdmissionCommand(t, s, 1, 1, "dissolve confirm"); !strings.Contains(got, "Only the race leader") {
		t.Errorf("active subordinate: %q", got)
	}
	if got := runAdmissionCommand(t, s, 1, 1, "fire"); !strings.Contains(got, "Syntax: 'fire") {
		t.Errorf("ordinary active governor's exact fire: %q", got)
	}
	if got := runAdmissionCommand(t, s, 63, 0, "shout harmless fixture"); !strings.Contains(got, "Invalid command authority") {
		t.Errorf("unknown race: %q", got)
	}
	if digest(t, store) != before {
		t.Fatal("unexpected durable change")
	}
}

func TestCommandAdmissionScopeAndSender(t *testing.T) {
	s, _, _ := newTestEngine(t, true)
	registry := &fakeRegistry{online: []net.SessionInfo{
		{PlayerNum: 1}, {PlayerNum: 2}, {PlayerNum: 3}, {PlayerNum: 4}, {PlayerNum: 5},
	}}
	races := make([]*model.Race, 4)
	for i := range races {
		races[i] = fixtureRace(t, i+2, "Fixture", "fixture-password")
	}
	races[2].Governor[0].Toggle.Gag = true
	races[3].God = true
	onActor(t, s, func() {
		s.SetRegistry(registry)
		s.races = append(s.races[:1], races...)
		for p := 1; p <= 5; p++ {
			s.stars[0].SetInhabited(p)
			s.dirs[p-1][0] = model.Directory{Level: model.LevelStar}
		}
		s.dirs[2][0].Level = model.LevelUniv // StarNum zero is not presence.
		s.stars[0].ClearInhabited(5)         // A local God can still hear it.
	})
	runAdmissionCommand(t, s, 1, 0, "announce local fixture")
	if got := registry.all(); got != "gov:2/0:[Testers announces]: local fixture\n\ngov:5/0:[Testers announces]: local fixture\n" {
		t.Errorf("wrong announcement audience: %q", got)
	}
	onActor(t, s, func() { s.dirs[0][0].Level = model.LevelUniv })
	if got := runAdmissionCommand(t, s, 1, 0, "announce off scope"); !strings.Contains(got, "star scope") {
		t.Errorf("universe announcement: %q", got)
	}
	if registry.count() != 2 {
		t.Errorf("universe announcement escaped: %q", registry.all())
	}
	runAdmissionCommand(t, s, 5, 0, "shout explicit God fixture")
	if got := registry.all(); !strings.Contains(got, "gov:4/0:[Fixture shouts]: explicit God fixture") {
		t.Errorf("God shout was not delivered: %q", got)
	}
}

func runAdmissionCommand(t *testing.T, s *State, player, governor int, text string) string {
	t.Helper()
	r := &recordingResponder{}
	if err := s.HandleCommand(t.Context(), player, governor, text, r); err != nil {
		t.Fatal(err)
	}
	return r.text()
}

func TestCommandAdmissionResolution(t *testing.T) {
	for input, want := range map[string]string{
		"c": "cs", "m": "map", "o": "orbit",
		"s": "ambiguous", "b": "ambiguous", "u": "ambiguous",
		"se": "ambiguous", "ce": "ambiguous", "fi": "ambiguous", "la": "ambiguous",
		"fir": "fire", "bor": "unknown", "su": "survey",
		"wh": "who", "q": "quit", "h": "help", "send": "telegram", "modify": "mod",
		"@@update": "unknown", "assault": "unknown", "tech": "tech",
	} {
		t.Run(input, func(t *testing.T) {
			got := resolvePlayerCommand(input + " original args")
			if got.label != want || (got.spec != nil && (got.spec.name != want || got.spec.run == nil)) {
				t.Fatalf("resolved %q as %q with spec %v, want %q", input, got.label, got.spec != nil, want)
			}
			blocked := want == "ambiguous" || want == "unknown"
			if (got.spec == nil) != blocked || strings.Join(got.args, " ") != "original args" {
				t.Fatalf("wrong handler admission or args for %q", input)
			}
		})
	}
	seen := map[string]bool{}
	for _, command := range playerCommands {
		for _, name := range []string{command.name, command.alias} {
			if name == "" {
				continue
			}
			if seen[name] {
				t.Fatalf("duplicated exact spelling %q", name)
			}
			seen[name] = true
			got := resolvePlayerCommand(strings.ToUpper(name))
			if got.spec == nil || got.spec.name != command.name {
				t.Fatalf("exact input %q masked by a prefix", name)
			}
		}
	}
}
