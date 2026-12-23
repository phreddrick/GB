package game

import (
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// Keep the oracle independent of the resolver. Every prefix of a C spelling
// counts, including words whose handler was retired or never ported to Go.
func TestCommandMatrix(t *testing.T) {
	data, err := os.ReadFile("testdata/command-matrix.tsv")
	if err != nil {
		t.Fatal(err)
	}
	prefixes := map[string]bool{}
	want := map[string]string{}
	handlers := map[string]string{}
	roles := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(line, "# ambiguous\t") {
			for _, word := range strings.Fields(strings.SplitN(line, "\t", 2)[1]) {
				want[word] = "ambiguous"
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		row := strings.Split(line, "\t")
		if len(row) != 9 {
			t.Fatalf("invalid matrix row: %q", line)
		}
		spelling, canonical := row[2], row[3]
		for i := 1; i <= len(spelling); i++ {
			prefixes[spelling[:i]] = true
		}
		if canonical != spelling {
			continue
		}
		handlers[canonical], roles[canonical] = row[4], row[5]
		for _, word := range strings.Fields(row[7]) {
			if prev := want[word]; prev != "" {
				t.Fatalf("duplicate input %q (%s, %s)", word, prev, canonical)
			}
			want[word] = canonical
		}
	}
	if len(handlers) != len(playerCommands) {
		t.Fatalf("matrix has %d commands, dispatcher has %d", len(handlers), len(playerCommands))
	}
	for _, spec := range playerCommands {
		if spec.alias != "" && want[spec.alias] != spec.name {
			t.Errorf("catalog alias %q missing for %s", spec.alias, spec.name)
		}
		got := runtime.FuncForPC(reflect.ValueOf(spec.run).Pointer()).Name()
		if handlers[spec.name] == "" || !strings.HasSuffix(got, "."+handlers[spec.name]) {
			t.Errorf("handler for %s: %s", spec.name, got)
		}
	}
	for _, reserved := range legacyOnlyVerbs {
		if !prefixes[reserved] {
			t.Errorf("missing reserved C spelling %q", reserved)
		}
	}
	for _, shortcut := range playerCommandShortcuts {
		if want[shortcut.word] != shortcut.target {
			t.Errorf("shortcut %q missing for %s", shortcut.word, shortcut.target)
		}
	}
	for word := range prefixes {
		got := resolvePlayerCommand(strings.ToUpper(word) + " T t MiXeD")
		expected := want[word]
		if expected == "" {
			expected = "unknown"
		}
		if got.label != expected || (got.spec != nil) != (expected != "unknown" && expected != "ambiguous") || strings.Join(got.args, " ") != "T t MiXeD" {
			t.Errorf("%q: got %s %q, want %s and original arguments", word, got.label, got.args, expected)
		}
	}
	for word := range want {
		if !prefixes[word] {
			t.Errorf("input %q absent from vocabulary", word)
		}
	}

	s, _, _ := newTestEngine(t, true)
	onActor(t, s, func() {
		r := s.races[0]
		activateFixtureGovernor(r, 1)
		for _, spec := range playerCommands {
			role := roles[spec.name]
			for _, guest := range []bool{false, true} {
				for _, god := range []bool{false, true} {
					for gov := 0; gov <= 1; gov++ {
						r.God, r.Guest = god, guest
						for _, args := range [][]string{nil, {"1", "20"}} {
							var denied bool
							switch role {
							case "standardCommand":
							case "godOnly":
								denied = !god
							case "noGuest":
								denied = guest
							case "leaderOnly":
								denied = gov != 0
							case "leaderNoGuest":
								denied = guest || gov != 0
							case "guestMayList":
								denied = guest && len(args) == 2
							default:
								t.Errorf("unknown policy %q", role)
								return
							}
							if (s.commandRefusal(&spec, 1, gov, args) != "") != denied {
								t.Errorf("%s guest=%t god=%t governor=%d args=%v denied=%t", spec.name, guest, god, gov, args, denied)
							}
						}
					}
				}
			}
			if s.commandRefusal(&spec, 1, 2, nil) == "" {
				t.Errorf("%s admitted inactive governor", spec.name)
			}
		}
	})
}
