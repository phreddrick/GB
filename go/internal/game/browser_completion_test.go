package game

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func TestBrowserCompletionCoversDispatchCatalog(t *testing.T) {
	data, err := os.ReadFile("../../../typescript/game/home/completion-grammar.json")
	if err != nil {
		t.Fatal(err)
	}
	var grammar map[string][]string
	if err := json.Unmarshal(data, &grammar); err != nil {
		t.Fatal(err)
	}
	if len(grammar) != len(playerCommands) {
		t.Fatalf("completion grammar has %d verbs, dispatch has %d", len(grammar), len(playerCommands))
	}
	for i := range playerCommands {
		spec := &playerCommands[i]
		if grammar[spec.name] == nil {
			t.Errorf("missing explicit completion decision for %q", spec.name)
		}
		for _, alias := range helpAliases(spec) {
			if resolvePlayerCommand(alias).spec != spec {
				t.Errorf("alias %q does not resolve to %q", alias, spec.name)
			}
		}
	}
}

func TestBrowserCompletionAuthorityAndScope(t *testing.T) {
	f := newEnrollmentActor(t)
	enrollActor(t, f, actorEnrollmentRequest("operator"))
	b := enrollActor(t, f, actorEnrollmentRequest("account-2")).Placement
	ctx := t.Context()
	const player = 2
	if b.Player != player {
		t.Fatalf("expected second fixture race, got %d", b.Player)
	}
	onEnrollmentActor(t, f, func() {
		s := f.state
		r := s.races[player-1]
		r.Governors = 1
		r.Governor[1] = r.Governor[0]
		for _, st := range s.stars {
			if st != nil {
				st.Explored = 0
			}
		}
		st := s.stars[b.Star]
		st.SetExplored(player)
		p := s.planet(int(b.Star), int(b.Planet))
		p.Info[player-1].Explored = true
		other := s.planet(int(b.Star), 1-int(b.Planet))
		other.Info[player-1].Explored = false
		r.God = false
		s.cfg.Market = false
		s.dirs[player-1][1] = model.Directory{Level: model.LevelPlan, StarNum: b.Star, PlanetNum: b.Planet}
		p.Ships = 101
		for n := uint32(101); n <= 105; n++ {
			sh := &model.Ship{Number: n, Type: model.StypeShuttle, Owner: player, Governor: 1, Alive: true,
				Active: true, Popn: 2, WhatOrbits: model.LevelPlan, StOrbits: b.Star, PNumOrbits: b.Planet, NextShip: n + 1}
			s.ships[n] = sh
		}
		s.ships[102].Governor = 0
		s.ships[103].Owner = 1
		s.ships[104].Alive = false
		s.ships[105].WhatOrbits = model.LevelStar
		s.ships[105].NextShip = 0
	})
	auth, err := f.state.AuthenticateDual(ctx, "account-2 species", "fixture-r", "fixture-g", 1)
	if err != nil || !auth.OK {
		t.Fatal("fixture sign-in", err)
	}
	id := net.Identity{PlayerNum: player, Governor: 1, Revision: auth.Revision, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	before := actorEnrollmentSnapshot(t, f)
	v, err := f.state.BrowserCompletion(ctx, id)
	if err != nil || v.Scope != "planet" || len(v.Ships) != 1 || v.Ships[0].Value != "#101" || v.Ships[0].Type != "s" {
		t.Fatal("incorrect scoped candidate list", v.Ships, v.Scope, err)
	}
	if len(v.Stars) != 1 || len(v.Places) != 4 {
		t.Fatal("hidden places were projected or explored places missing", v.Stars, v.Places)
	}
	for _, want := range []engine.CompletionChoice{{Value: "T", Label: "Terraform Device"}, {Value: "t", Label: "Tanker"}} {
		if !slices.Contains(v.Types, want) {
			t.Error("missing exact letter", want)
		}
	}
	for _, forbidden := range []string{"bid", "sell", "quit", "zoom", "shout", "declare"} {
		if _, ok := v.Commands[forbidden]; ok {
			t.Error("unavailable verb was projected", forbidden)
		}
	}
	if !slices.Contains(v.Commands["cs"], "c") || v.Prefixes["su"] != "survey" || v.Prefixes["la"] != "" {
		t.Error("completion did not honor canonical aliases and ambiguity", v.Prefixes)
	}
	if before != actorEnrollmentSnapshot(t, f) {
		t.Fatal("completion read changed durable or actor state")
	}
	for _, invalid := range []net.Identity{
		{PlayerNum: player, Governor: 1, Revision: auth.Revision + "-stale", ExpiresAt: id.ExpiresAt},
		{PlayerNum: player, Governor: 1, Revision: auth.Revision, ExpiresAt: time.Now().Add(-time.Hour).Unix()},
		{PlayerNum: player, Governor: 2, Revision: auth.Revision, ExpiresAt: id.ExpiresAt},
	} {
		if got, err := f.state.BrowserCompletion(ctx, invalid); !errors.Is(err, engine.ErrSessionRevoked) || got.Commands != nil {
			t.Fatal("invalid login received projection", err)
		}
	}
	onEnrollmentActor(t, f, func() {
		f.state.dirs[player-1][1] = model.Directory{Level: model.LevelUniv}
		f.state.races[player-1].Guest = true
	})
	if _, err := f.state.BrowserCompletion(ctx, id); !errors.Is(err, engine.ErrSessionRevoked) {
		t.Fatal("role change did not revoke prior projection authority", err)
	}
	auth, err = f.state.AuthenticateDual(ctx, "account-2 species", "fixture-r", "fixture-g", 1)
	if err != nil || !auth.OK {
		t.Fatal("guest fixture sign-in", err)
	}
	id.Revision = auth.Revision
	runAdmissionCommand(t, f.state, player, 1, "cs /")
	v, err = f.state.BrowserCompletion(ctx, id)
	if err != nil || v.Scope != "universe" || len(v.Ships) != 0 || !v.Guest {
		t.Fatal("wrong new scope", v.Scope, v.Ships, err)
	}
	for _, hidden := range []string{"announce", "survey", "telegram", "fire"} {
		if _, exists := v.Commands[hidden]; exists {
			t.Error("scope or role blocked command exposed", hidden)
		}
	}
}
