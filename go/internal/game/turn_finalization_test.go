package game

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func TestCR16BlockSystemsAreRecounted(t *testing.T) {
	f := newTurnPhaseFixture("Census")
	f.star.NovaStage = 11
	path := seedTurnPhases(t, []turnPhaseFixture{f}, nil, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	blocks, err := store.GetBlocks()
	requirePhaseSave(t, err)
	blocks[0].SystemsOwned, blocks[0].VPs = 9, 90
	requirePhaseSave(t, store.PutBlocks(blocks))
	requirePhaseSave(t, store.Close())

	for _, step := range []struct {
		mode string
		want uint16
	}{{"segment", 9}, {"update", 1}, {"update", 1}, {"update", 1}, {"segment", 1}, {"update", 0}} {
		// Each step is a new actor process. Assert from its first cold reopen.
		reopened := runTurnPhases(t, path, step.mode, 27)
		saved, readErr := reopened.GetBlocks()
		requirePhaseSave(t, readErr)
		if got := saved[0]; got.SystemsOwned != step.want || got.VPs != uint64(step.want)*10 {
			t.Fatalf("%s: got systems=%d VPs=%d, want systems=%d VPs=%d",
				step.mode, got.SystemsOwned, got.VPs, step.want, step.want*10)
		}
		requirePhaseSave(t, reopened.Close())
	}
}

func TestCR16GovernmentScopeAndAP(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		orbit                              uint8
		dest                               uint8
		habitatOrbit                       uint8
		habitat, wreck, undocked, governed bool
	}{
		{name: "direct-planet", orbit: model.LevelPlan, dest: model.LevelPlan, governed: true},
		{name: "direct-star", orbit: model.LevelStar, dest: model.LevelStar},
		{name: "stale-planet-destination", orbit: model.LevelStar, dest: model.LevelPlan},
		{name: "undocked", orbit: model.LevelPlan, dest: model.LevelPlan, undocked: true},
		{name: "habitat-at-star", orbit: model.LevelShip, habitat: true, habitatOrbit: model.LevelStar, governed: true},
		{name: "habitat-at-planet", orbit: model.LevelShip, habitat: true, habitatOrbit: model.LevelPlan, governed: true},
		{name: "habitat-in-universe", orbit: model.LevelShip, habitat: true, habitatOrbit: model.LevelUniv},
		{name: "wrecked-habitat", orbit: model.LevelShip, habitat: true, wreck: true, habitatOrbit: model.LevelStar},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTurnPhaseFixture("Authority")
			gov := phaseCargo(1)
			gov.Type, gov.WhatOrbits, gov.WhatDest, gov.Docked = model.OtypeGov, tc.orbit, tc.dest, !tc.undocked
			var ships []*model.Ship
			if tc.habitat {
				hab := phaseCargo(2)
				hab.Type, hab.WhatOrbits, hab.Alive, hab.Ships = model.StypeHabitat, tc.habitatOrbit, !tc.wreck, gov.Number
				gov.WhatDest, gov.DestShipNo = model.LevelShip, hab.Number
				ships = append(ships, hab)
			}
			ships = append(ships, gov)
			path := seedTurnPhases(t, []turnPhaseFixture{f}, ships, 0)
			store := runTurnPhases(t, path, "update", 27)
			data, err := store.GetStarData()
			requirePhaseSave(t, err)
			race, err := store.GetRace(1)
			requirePhaseSave(t, err)
			star, err := store.GetStar(0)
			requirePhaseSave(t, err)
			if race.PlanetPoints == 0 {
				t.Fatal("fixture must earn positive planet points")
			}
			if tc.governed {
				if uint64(data.AP[0]) != race.PlanetPoints || star.AP[0] < 6 {
					t.Fatalf("governed population must earn full AP: universe=%d star=%d points=%d", data.AP[0], star.AP[0], race.PlanetPoints)
				}
			} else if data.AP[0] != 0 || star.AP[0] > 1 {
				t.Fatalf("ungoverned population earned governed AP: universe=%d star=%d", data.AP[0], star.AP[0])
			}
		})
	}
}

func TestCR16TurnMailboxCommitAndAbort(t *testing.T) {
	for _, abort := range []bool{false, true} {
		name := "commit"
		if abort {
			name = "abort"
		}
		t.Run(name, func(t *testing.T) {
			ending, starting := newTurnPhaseFixture("Ending"), newTurnPhaseFixture("Starting")
			ending.star.NovaStage, starting.star.Stability = 15, 100
			path := seedTurnPhases(t, []turnPhaseFixture{ending, starting}, nil, 0)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			r, err := store.GetRace(1)
			requirePhaseSave(t, err)
			r.Tech, r.VictoryTurns = model.TechHyperDrive, 4
			r.Governor[0].Active, r.Governor[1].Active = true, true
			requirePhaseSave(t, store.PutRace(r))
			before := digest(t, store)
			cfg := testConfig(t, path)
			cfg.Victory = true
			s, err := New(cfg, store, Options{Now: func() time.Time { return mirrorTurnClock }})
			requirePhaseSave(t, err)
			reg := &fakeRegistry{online: []net.SessionInfo{{PlayerNum: 1}}}
			onActor(t, s, func() {
				s.SetRegistry(reg)
				s.testRandom = legacyFixtureRNG(16)
				s.testHooks = &testHooks{afterCommit: func(string) {
					// Reconnect after routing was chosen and before release.
					reg.mu.Lock()
					reg.online = append(reg.online, net.SessionInfo{PlayerNum: 1, Governor: 1})
					reg.mu.Unlock()
				}}
			})
			if abort {
				store.SetCommitFault(func(stage string) error {
					if stage == "after-write" {
						return errors.New("CR-16 mailbox abort")
					}
					return nil
				})
			}
			err = s.TriggerUpdate(ctxT(t, 10*time.Second))
			if abort {
				if !errors.Is(err, ErrHalted) || strings.Contains(reg.all(), "gov:") || strings.Contains(reg.all(), "race:") {
					t.Fatalf("aborted turn must halt without live effects: %v %q", err, reg.all())
				}
			} else {
				requirePhaseSave(t, err)
				onActor(t, s, func() { s.halt("fixture exits without shutdown flush", "") })
			}
			if err = s.Stop(ctxT(t, 10*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
				t.Fatal(err)
			}
			requirePhaseSave(t, store.Close())
			cold, err := db.Open(path)
			requirePhaseSave(t, err)
			defer func() { _ = cold.Close() }()
			if abort && digest(t, cold) != before {
				t.Fatal("fault before commit changed durable world or mailbox")
			}
			offline, err := cold.ReadAndClearTelegrams(1, 1)
			requirePhaseSave(t, err)
			inbox := strings.Join(offline, "\n")
			if abort {
				if len(offline) != 0 {
					t.Fatalf("aborted discovery/nova/victory leaked into inbox: %q", inbox)
				}
				return
			}
			for _, want := range []string{"no longer undergoing nova", "star Starting\nis undergoing nova", "discovered HYPERDRIVE", "is now *over*"} {
				var online int
				for _, delivery := range reg.delivered {
					if strings.HasPrefix(delivery, "gov:1/0:") && strings.Contains(delivery, want) {
						online++
					}
					if strings.HasPrefix(delivery, "gov:1/1:") && strings.Contains(delivery, want) {
						t.Fatalf("reconnected governor received duplicate live copy of %q", want)
					}
				}
				if strings.Count(inbox, want) != 1 || online != 1 {
					t.Fatalf("want one offline and one online copy of %q: inbox=%q live=%q", want, inbox, reg.all())
				}
			}
			if strings.Contains(inbox, "Finished with update") {
				t.Fatal("transient completion notice was persisted")
			}
			for _, governor := range []int{0, 1, 2} {
				messages, readErr := cold.ReadAndClearTelegrams(1, governor)
				requirePhaseSave(t, readErr)
				if len(messages) != 0 {
					t.Fatalf("online, drained or inactive governor %d has unexpected inbox: %q", governor, messages)
				}
			}
		})
	}
}

func TestCR16CensusAndMailboxCrashBoundaries(t *testing.T) {
	for _, mode := range []string{"abort", "kill-before", "kill-inside", "kill-after", "segment"} {
		t.Run(mode, func(t *testing.T) {
			f := newTurnPhaseFixture("Nova")
			f.star.NovaStage = 15
			path := seedTurnPhases(t, []turnPhaseFixture{f}, nil, 0)
			initial, err := db.Open(path)
			requirePhaseSave(t, err)
			race, err := initial.GetRace(1)
			requirePhaseSave(t, err)
			race.Governor[0].Active = true
			race.Tech = model.TechHyperDrive
			requirePhaseSave(t, initial.PutRace(race))
			blocks, err := initial.GetBlocks()
			requirePhaseSave(t, err)
			blocks[0].SystemsOwned, blocks[0].VPs = 11, 110
			requirePhaseSave(t, initial.PutBlocks(blocks))
			before := digest(t, initial)
			requirePhaseSave(t, initial.Close())

			cold := runTurnPhases(t, path, mode, 27)
			if mode != "kill-after" && mode != "segment" {
				if digest(t, cold) != before {
					t.Fatal("aborted turn changed cold records, schedule or inbox")
				}
				return
			}

			saved, err := cold.GetBlocks()
			requirePhaseSave(t, err)
			mail, err := cold.ReadAndClearTelegrams(1, 0)
			requirePhaseSave(t, err)
			r, err := cold.GetRace(1)
			requirePhaseSave(t, err)
			record := commitRecord(t, cold)
			if mode == "segment" {
				if saved[0].SystemsOwned != 11 || saved[0].VPs != 110 || len(mail) != 0 ||
					r.HasDiscovery(model.DiscHyperDrive) || record.Kind != db.CommitKindSegment {
					t.Fatalf("segment changed full-update state: block=%+v record=%+v mail=%q", saved[0], record, mail)
				}
				return
			}
			if saved[0].SystemsOwned != 1 || saved[0].VPs != 10 ||
				!r.HasDiscovery(model.DiscHyperDrive) || record.Turn != 1 || record.Segment != 0 ||
				record.Kind != db.CommitKindUpdate {
				t.Fatalf("cold commit separated census, discovery or schedule: block=%+v record=%+v", saved[0], record)
			}
			for _, want := range []string{"no longer undergoing nova", "discovered HYPERDRIVE"} {
				if strings.Count(strings.Join(mail, "\n"), want) != 1 {
					t.Fatalf("postcommit process death lost or duplicated %q: %q", want, mail)
				}
			}
			requirePhaseSave(t, cold.Close())

			next := runTurnPhases(t, path, "update", 27)
			mail, err = next.ReadAndClearTelegrams(1, 0)
			requirePhaseSave(t, err)
			for _, unexpected := range []string{"no longer undergoing nova", "discovered HYPERDRIVE"} {
				if strings.Contains(strings.Join(mail, "\n"), unexpected) {
					t.Fatalf("new update replayed an already committed event: %q", mail)
				}
			}
		})
	}
}
