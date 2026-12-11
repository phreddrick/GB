package game

import (
	"strings"
	"testing"
)

func TestExamineShipTypeCase(t *testing.T) {
	s, store, _ := newTestEngine(t, true)
	before := digest(t, store)
	for _, tc := range []struct {
		command string
		want    string
	}{
		{"examine T", "=== T - Terraform Device ===\n"},
		{"examine t", "=== t - Tanker ===\n"},
		{"eXaMiNe T", "=== T - Terraform Device ===\n"},
		{"eXaMiNe t", "=== t - Tanker ===\n"},
		{"examine D", "=== D - Dreadnaught ===\n"},
		{"examine d", "=== d - Destroyer ===\n"},
		{"examine V", "=== V - Berserker ===\n"},
		{"examine v", "=== v - V.Neumann Machine ===\n"},
		{"examine x", "examine: unknown type 'x'.\n"},
		{"examine #7", "examine: specify a single type letter.\n"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			got := runAdmissionCommand(t, s, 1, 0, tc.command)
			header, _, _ := strings.Cut(got, "\n")
			if header+"\n" != tc.want {
				t.Errorf("first reply line = %q, want %q", header+"\n", tc.want)
			}
		})
	}
	if got := runAdmissionCommand(t, s, 1, -1, "examine T"); got != "Invalid command authority.\n" {
		t.Errorf("invalid command authority: %q", got)
	}
	if digest(t, store) != before || s.Mode() != ModeServing {
		t.Fatal("examining a ship type changed the store or engine mode")
	}
}
