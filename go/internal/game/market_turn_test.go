package game

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/net"
)

func TestCR14AuctionLifecycle(t *testing.T) {
	source := newTurnPhaseFixture("Source")
	destination := newTurnPhaseFixture("Destination")
	destination.star.XPos = 20000
	path := seedTurnPhases(t, []turnPhaseFixture{source, destination}, nil, 0)
	lot := model.Commodity{Number: 1, Owner: 1, Type: model.CommodResource, Amount: 10,
		Bidder: 2, Bid: 100, StarTo: 1}
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	for i, cash := range []uint64{40, 200} {
		r, err := store.GetRace(i + 1)
		requirePhaseSave(t, err)
		r.Governor[0].Active, r.Governor[0].Money = true, cash
		requirePhaseSave(t, store.PutRace(r))
	}
	requirePhaseSave(t, store.PutCommod(&lot))
	requirePhaseSave(t, store.Close())

	store = runTurnPhases(t, path, "segment", 41)
	got, err := store.GetCommod(1)
	requirePhaseSave(t, err)
	if got == nil || *got != lot {
		t.Fatalf("segment touched auction: %+v", got)
	}
	requirePhaseSave(t, store.Close())
	store = runTurnPhases(t, path, "update", 41)
	got, err = store.GetCommod(1)
	requirePhaseSave(t, err)
	lot.Deliver = true
	if got == nil || *got != lot {
		t.Fatalf("first full update did not make auction deliverable without settling it: %+v", got)
	}
}

// The original C market loop and shipping arithmetic produce these same
// balances for lots 1–7. Lots 8–10 exercise Go's safe invalid-bid handling.
func TestCR14MarketSettlementGolden(t *testing.T) {
	var lots []model.Commodity
	for n := uint32(1); n <= 10; n++ {
		lots = append(lots, model.Commodity{Number: n, Owner: 1, Governor: 1,
			Type: uint8((n - 1) % 4), Amount: 10, Bidder: 2, BidderGov: 2, Bid: 100, StarTo: 1})
	}
	lots[4].Bid = 20
	lots[5].Bidder = 0
	lots[6].Bid = 500
	lots[7].Bidder = 3 // absent race
	lots[8].PlanetTo = 12
	lots[9].BidderGov = model.MaxGovernors + 1
	path := marketTurnFixture(t, 29999, 414, lots)
	for _, mode := range []string{"segment", "update", "segment"} {
		store := runTurnPhases(t, path, mode, 41)
		r, err := store.GetRace(2)
		requirePhaseSave(t, err)
		if r.Governor[2].Money != 414 {
			t.Fatalf("%s charged a pending lot: %+v", mode, r.Governor[2])
		}
		for _, lot := range lots {
			got, err := store.GetCommod(lot.Number)
			requirePhaseSave(t, err)
			if got == nil || got.Bidder != lot.Bidder || got.Bid != lot.Bid {
				t.Fatalf("%s closed or cleared a pending lot: %+v", mode, got)
			}
		}
		requirePhaseSave(t, store.Close())
	}
	store := runTurnPhases(t, path, "update", 41)
	schedule, err := store.GetSchedule()
	requirePhaseSave(t, err)
	if schedule.NumUpdates != 2 || schedule.NumSegments != 0 || commitRecord(t, store).CommitSeq != 5 {
		t.Fatalf("unexpected atomically persisted schedule: %+v, %+v", schedule, commitRecord(t, store))
	}
	assertMarketAccount(t, store, 1, 1, 360, 0, 320, 0)
	assertMarketAccount(t, store, 2, 2, 66, 348, 0, 0)
	assertMarketAccount(t, store, 1, 0, 21, 0, 0, 0)
	assertMarketAccount(t, store, 2, 0, 22, 0, 0, 0)
	source, err := store.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	dest, err := store.GetPlanet(1, 0)
	requirePhaseSave(t, err)
	for k := range uint8(4) {
		if *dest.Info[1].CommodityStock(k) != 10 || *source.Info[1].CommodityStock(k) != 0 {
			t.Fatalf("commodity %d stock: source=%d destination=%d", k,
				*source.Info[1].CommodityStock(k), *dest.Info[1].CommodityStock(k))
		}
	}
	checkMarketFree(t, store, 2, 3, 4, 5, 40)
	for _, lot := range lots {
		got, err := store.GetCommod(lot.Number)
		requirePhaseSave(t, err)
		if lot.Number >= 2 && lot.Number <= 5 {
			if got != nil {
				t.Fatalf("sold lot %d remains listed: %+v", lot.Number, got)
			}
			continue
		}
		lot.Bidder, lot.BidderGov, lot.Bid, lot.Deliver = 0, 0, 0, true
		if got == nil || *got != lot {
			t.Fatalf("retained listing lost its escrow or bid was not cleared: got %+v, want %+v", got, lot)
		}
	}
	for _, recipient := range [][2]int{{1, 1}, {2, 2}} {
		messages, err := store.ReadAndClearTelegrams(recipient[0], recipient[1])
		requirePhaseSave(t, err)
		if len(messages) != 4 {
			t.Fatalf("expected four receipts for %v, got %v", recipient, messages)
		}
		for i, msg := range messages {
			if !strings.Contains(msg, fmt.Sprintf("Lot %d ", 5-i)) {
				t.Fatalf("out-of-order receipt for %v: %v", recipient, messages)
			}
			if recipient[0] == 2 && !strings.Contains(msg, "arrived at /Destination/Target") {
				t.Fatalf("wrong delivery report for %v: %s", recipient, msg)
			}
		}
	}
	requirePhaseSave(t, store.Close())
	store = runTurnPhases(t, path, "update", 88)
	assertMarketAccount(t, store, 1, 1, 360, 0, 0, 0)
	assertMarketAccount(t, store, 2, 2, 66, 0, 0, 0)
	checkMarketFree(t, store, 2, 3, 4, 5, 40)
	for _, recipient := range [][2]int{{1, 1}, {2, 2}} {
		present, err := store.HasTelegrams(recipient[0], recipient[1])
		requirePhaseSave(t, err)
		if present {
			t.Fatalf("restart re-delivered a settled lot to %v", recipient)
		}
	}
}

func marketTurnFixture(t *testing.T, distance float64, cash uint64, lots []model.Commodity) string {
	t.Helper()
	source, destination := newTurnPhaseFixture("Source"), newTurnPhaseFixture("Destination")
	destination.star.XPos = distance
	destination.planet.Sectors[0].Owner, destination.planet.Sectors[0].Race = 2, 2
	source.planet.Sectors[0].Resource, destination.planet.Sectors[0].Resource = 0, 0
	destination.planet.Info[1], destination.planet.Info[0] = destination.planet.Info[0], model.PlInfo{}
	// These fixtures inspect receipts only. Planet production reports
	// would otherwise share the buyer's inbox in the crash case.
	source.planet.Info[0].AutoRep, destination.planet.Info[1].AutoRep = 0, 0
	path := seedTurnPhases(t, []turnPhaseFixture{source, destination}, nil, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { requirePhaseSave(t, store.Close()) }()
	for p := 1; p <= 2; p++ {
		r, err := store.GetRace(p)
		requirePhaseSave(t, err)
		r.Governor[0] = model.Governor{Active: true, Money: uint64(20 + p)}
		r.Governor[p] = model.Governor{Active: true, Money: 40, CostMarket: 80, ProfitMarket: 75, Maintain: 60}
		if p == 2 {
			r.Governor[p].Money, r.Morale = cash, 50
		}
		requirePhaseSave(t, store.PutRace(r))
	}
	for _, lot := range lots {
		requirePhaseSave(t, store.PutCommod(&lot))
	}
	// This slot was freed previously and must follow this turn's frees.
	requirePhaseSave(t, store.PutCommod(&model.Commodity{Number: 40}))
	requirePhaseSave(t, store.DeleteCommod(40))
	return path
}

func assertMarketAccount(t *testing.T, store *db.Store, player, governor int, money, cost, profit, maintain uint64) {
	t.Helper()
	r, err := store.GetRace(player)
	requirePhaseSave(t, err)
	g := r.Governor[governor]
	if g.Money != money || g.CostMarket != cost || g.ProfitMarket != profit || g.Maintain != maintain {
		t.Fatalf("account %d/%d money/cost/profit/maintain: got %d/%d/%d/%d want %d/%d/%d/%d",
			player, governor, g.Money, g.CostMarket, g.ProfitMarket, g.Maintain, money, cost, profit, maintain)
	}
}

func checkMarketFree(t *testing.T, store *db.Store, want ...uint32) {
	t.Helper()
	got, err := store.FreeCommodNums()
	requirePhaseSave(t, err)
	if !slices.Equal(got, want) {
		t.Fatalf("free lot IDs: got %v, want %v", got, want)
	}
}

func TestCR14MarketCrashAndColdOpen(t *testing.T) {
	for _, mode := range []string{"abort", "kill-before", "kill-inside", "kill-after"} {
		t.Run(mode, func(t *testing.T) {
			lot := model.Commodity{Number: 1, Owner: 1, Governor: 1, Deliver: true, Type: model.CommodFuel,
				Amount: 17, Bidder: 2, BidderGov: 2, Bid: 100, StarTo: 1}
			path := marketTurnFixture(t, 100000, 100, []model.Commodity{lot})
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			star, err := store.GetStar(1)
			requirePhaseSave(t, err)
			star.Governor[1] = 2
			requirePhaseSave(t, store.PutStar(star))
			planet, err := store.GetPlanet(1, 0)
			requirePhaseSave(t, err)
			planet.Sectors[0].Troops, planet.Info[1].Troops = 11, 11
			requirePhaseSave(t, store.PutPlanet(planet))
			before := digest(t, store)
			requirePhaseSave(t, store.Close())
			store = runTurnPhases(t, path, mode, 41)
			if mode != "kill-after" {
				if got := digest(t, store); got != before {
					t.Fatalf("market rollback incomplete: %s != %s", got, before)
				}
				checkMarketFree(t, store, 40)
				assertMarketAccount(t, store, 2, 2, 100, 80, 75, 60)
				return
			}
			if rec := commitRecord(t, store); rec.Turn != 1 || rec.CommitSeq != 2 || rec.Kind != db.CommitKindUpdate {
				t.Fatalf("wrong committed record at cold open: %+v", rec)
			}
			assertMarketAccount(t, store, 2, 2, 0, 139, 0, 11)
			assertMarketAccount(t, store, 1, 1, 140, 0, 100, 0)
			race, err := store.GetRace(2)
			requirePhaseSave(t, err)
			planet, err = store.GetPlanet(1, 0)
			requirePhaseSave(t, err)
			if race.Morale != 47 || planet.Info[1].Fuel != 17 {
				t.Fatalf("freight shortfall/delivery: morale=%d, destination fuel=%d", race.Morale, planet.Info[1].Fuel)
			}
			checkMarketFree(t, store, 1, 40)
			for _, recipient := range [][2]int{{1, 1}, {2, 2}} {
				msgs, err := store.ReadAndClearTelegrams(recipient[0], recipient[1])
				requirePhaseSave(t, err)
				if len(msgs) != 1 || !strings.Contains(msgs[0], "17 fuel") {
					t.Fatalf("cold receipt for %v: %v", recipient, msgs)
				}
			}
			requirePhaseSave(t, store.Close())
			store = runTurnPhases(t, path, "update", 41)
			assertMarketAccount(t, store, 2, 2, 0, 0, 0, 11)
			assertMarketAccount(t, store, 1, 1, 140, 0, 0, 0)
			checkMarketFree(t, store, 1, 40)
			planet, err = store.GetPlanet(1, 0)
			requirePhaseSave(t, err)
			if planet.Info[1].Fuel != 17 {
				t.Fatalf("post-restart settlement repeated: %d", planet.Info[1].Fuel)
			}
		})
	}
}

func TestCR14ReceiptsAfterCommit(t *testing.T) {
	lot := model.Commodity{Number: 1, Owner: 1, Governor: 1, Deliver: true,
		Amount: 10, Bidder: 2, BidderGov: 2, Bid: 100, StarTo: 1}
	path := marketTurnFixture(t, 20000, 200, []model.Commodity{lot})
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	reg := &fakeRegistry{online: []net.SessionInfo{{PlayerNum: 1, Governor: 1}, {PlayerNum: 2, Governor: 2}}}
	state, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	state.SetRegistry(reg)
	t.Cleanup(func() { _ = state.Stop(ctxT(t, 5*time.Second)) })
	state.testHooks = &testHooks{
		midTurn: func(bool) {
			if strings.Contains(reg.all(), "Lot 1 ") || store.FencedWrites() != 0 {
				t.Error("receipt escaped buffering or hit the turn write fence")
			}
			has, err := store.HasTelegrams(2, 2)
			if err != nil || has {
				t.Errorf("receipt visible during turn: present=%t err=%v", has, err)
			}
		},
		afterCommit: func(kind string) {
			if kind != commitUpdate {
				return
			}
			if strings.Contains(reg.all(), "Lot 1 ") {
				t.Error("receipt delivered before postcommit release")
			}
			for _, recipient := range [][2]int{{1, 1}, {2, 2}} {
				has, err := store.HasTelegrams(recipient[0], recipient[1])
				if err != nil || !has {
					t.Errorf("online recipient %v lacks committed receipt: present=%t err=%v", recipient, has, err)
				}
			}
		},
	}
	requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 5*time.Second)))
	if out := reg.all(); strings.Count(out, "Lot 1 ") != 2 || !strings.Contains(out, "gov:2/2:Lot 1 purchased") || !strings.Contains(out, "gov:1/1:Lot 1 (") {
		t.Fatalf("wrong live receipts: %s", out)
	}
	requirePhaseSave(t, state.Stop(ctxT(t, 5*time.Second)))
}

func TestCR14InvalidSellerHaltsBeforeCommit(t *testing.T) {
	lot := model.Commodity{Number: 1, Owner: 3, Deliver: true, Amount: 10, Bidder: 2, Bid: 20}
	path := marketTurnFixture(t, 0, 200, []model.Commodity{lot})
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	state, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	before := digest(t, store)
	err = state.TriggerUpdate(ctxT(t, 5*time.Second))
	reason, _ := state.HaltDetails()
	if !errors.Is(err, ErrHalted) || !strings.Contains(reason, "has no seller or source planet") || digest(t, store) != before {
		t.Fatalf("malformed escrow was accepted or changed: %v %s", err, reason)
	}
	if err := state.Stop(ctxT(t, 5*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
		t.Fatal(err)
	}
}

func TestCR14ScheduledGovernorMaintenance(t *testing.T) {
	first, second := newTurnPhaseFixture("Source"), newTurnPhaseFixture("Destination")
	second.star.Governor[1], second.star.Ships = 2, 1
	second.planet.Sectors[0].Owner, second.planet.Sectors[0].Race, second.planet.Sectors[0].Troops = 2, 2, 11
	second.planet.Info[1], second.planet.Info[0] = second.planet.Info[0], model.PlInfo{}
	second.planet.Info[1].Troops = 11
	crew, troops, dead, exempt, other := phaseCargo(1), phaseCargo(2), phaseCargo(3), phaseCargo(4), phaseCargo(5)
	for _, ship := range []*model.Ship{crew, troops, dead, exempt, other} {
		ship.Owner, ship.Race, ship.Governor = 2, 2, 2
		ship.WhatOrbits, ship.StOrbits, ship.NextShip = model.LevelStar, 1, ship.Number+1
	}
	crew.BuildCost = 35
	troops.Popn, troops.Troops, troops.BuildCost = 0, 4, 90
	dead.Alive, dead.BuildCost = false, 400
	exempt.Type, exempt.Troops, exempt.BuildCost = model.OtypeGov, 6, 999
	// An eligible ship charged to another active governor with enough cash.
	other.Governor, other.BuildCost, other.NextShip = 1, 21, 0
	path := seedTurnPhases(t, []turnPhaseFixture{first, second}, []*model.Ship{crew, troops, dead, exempt, other}, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	r, err := store.GetRace(2)
	requirePhaseSave(t, err)
	r.GovShip = 0
	r.Morale = 50
	r.Governor[0] = model.Governor{Active: true, Money: 30}
	r.Governor[1] = model.Governor{Active: true, Money: 100, Maintain: 900}
	r.Governor[2] = model.Governor{Active: true, Money: 9, Maintain: 800, CostMarket: 800, ProfitMarket: 800}
	r.Governor[3] = model.Governor{Money: 11, Maintain: 700}
	requirePhaseSave(t, store.PutRace(r))
	requirePhaseSave(t, store.Close())
	store = runTurnPhases(t, path, "segment", 19)
	assertMarketAccount(t, store, 2, 2, 9, 800, 800, 800)
	assertMarketAccount(t, store, 2, 1, 100, 0, 0, 900)
	requirePhaseSave(t, store.Close())
	store = runTurnPhases(t, path, "update", 19)
	// 35 build + 4 ship troops + 11 sector troops. Shortfall 41 costs 4 morale,
	// offset by one point for the governed race's colony this update.
	assertMarketAccount(t, store, 2, 2, 0, 0, 0, 50)
	assertMarketAccount(t, store, 2, 1, 79, 0, 0, 21)
	assertMarketAccount(t, store, 2, 3, 11, 0, 0, 700)
	r, err = store.GetRace(2)
	requirePhaseSave(t, err)
	if r.Morale != 47 {
		t.Fatalf("maintenance deficit did not reach race morale: %d", r.Morale)
	}
	power, err := store.GetPower()
	requirePhaseSave(t, err)
	if power[1].Money != 109 {
		t.Fatalf("power money was not sampled after maintenance: %d", power[1].Money)
	}
}

func TestCR14MaintenanceSamplesAfterMovement(t *testing.T) {
	for _, tc := range []struct {
		name     string
		nova     uint8
		survives bool
		upkeep   uint64
	}{
		{name: "survives", survives: true, upkeep: 35},
		{name: "dies in ship pass", nova: 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTurnPhaseFixture("Source")
			f.star.Ships, f.star.NovaStage, f.star.Governor[0] = 1, tc.nova, 1
			ship := phaseCargo(1)
			ship.Governor, ship.BuildCost, ship.Damage = 1, 35, 99
			ship.WhatOrbits = model.LevelStar
			path := seedTurnPhases(t, []turnPhaseFixture{f}, []*model.Ship{ship}, 0)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			race, err := store.GetRace(1)
			requirePhaseSave(t, err)
			race.Governor[1] = model.Governor{Active: true, Money: 1000, Maintain: 80}
			requirePhaseSave(t, store.PutRace(race))
			requirePhaseSave(t, store.Close())

			store = runTurnPhases(t, path, "update", 19)
			saved, err := store.GetShip(1)
			requirePhaseSave(t, err)
			if (saved != nil && saved.Alive) != tc.survives || (!tc.survives && saved != nil) {
				t.Fatalf("unexpected ship state after movement: %+v", saved)
			}
			assertMarketAccount(t, store, 1, 1, 1000-tc.upkeep, 0, 0, tc.upkeep)
		})
	}
}

func TestCR14DisabledMarketDoesNotSettleOrBill(t *testing.T) {
	path := marketTurnFixture(t, 0, 100, []model.Commodity{
		{Number: 1, Owner: 1, Governor: 1, Deliver: true, Amount: 10, Bidder: 2, BidderGov: 2, Bid: 100, StarTo: 1},
	})
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	r, err := store.GetRace(1)
	requirePhaseSave(t, err)
	activateFixtureGovernor(r, 1)
	requirePhaseSave(t, store.PutRace(r))
	cfg := testConfig(t, path)
	cfg.Market = false
	state, err := New(cfg, store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	defer func() { _ = state.Stop(ctxT(t, 5*time.Second)) }()
	requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 5*time.Second)))
	assertMarketAccount(t, store, 2, 2, 100, 80, 75, 60)
	got, err := store.GetCommod(1)
	requirePhaseSave(t, err)
	if got == nil || got.Bid != 100 || got.Bidder != 2 {
		t.Fatalf("disabled market touched listing: %+v", got)
	}
	checkMarketFree(t, store, 40)
	for _, command := range []string{"sell r 1", "bid 1 100"} {
		resp := &recordingResponder{}
		requirePhaseSave(t, state.HandleCommand(ctxT(t, 5*time.Second), 1, 1, command, resp))
		if !strings.Contains(resp.text(), "market is not enabled") {
			t.Fatalf("disabled market handled %s: %s", command, resp.text())
		}
	}
}

func TestCR14OwnLotMinimumPrice(t *testing.T) {
	for _, scenario := range []string{"distant self-bid", "listing governor and minimum price"} {
		t.Run(scenario, func(t *testing.T) {
			first, second := newTurnPhaseFixture("Source"), newTurnPhaseFixture("Destination")
			neighbor := newTurnPhaseFixture("Neighbor").planet
			neighbor.Info[0].AutoRep = 0
			first.otherPlanets = []*model.Planet{neighbor}
			first.star.AP[0], first.star.Governor[0] = 20, 1
			second.star.XPos = 100000
			second.star.Governor[0], second.star.Governor[1] = 1, 2
			first.planet.Info[0].Fuel = 18
			second.planet.Sectors[0].Owner, second.planet.Sectors[0].Race = 2, 2
			second.planet.Info[1], second.planet.Info[0] = second.planet.Info[0], model.PlInfo{}
			first.planet.Info[0].AutoRep, second.planet.Info[1].AutoRep = 0, 0
			first.planet.Sectors[0].Resource, second.planet.Sectors[0].Resource = 0, 0
			first.planet.Ships, second.planet.Ships = 1, 2
			ports := []*model.Ship{phaseCargo(1), phaseCargo(2), phaseCargo(3)}
			for _, port := range ports {
				port.Type, port.Docked, port.WhatDest, port.Popn = model.OtypePort, true, model.LevelPlan, 0
			}
			ports[1].StOrbits, ports[1].NextShip = 1, 3
			ports[2].StOrbits, ports[2].Owner, ports[2].Race = 1, 2, 2
			path := seedTurnPhases(t, []turnPhaseFixture{first, second}, ports, 0)
			store, err := db.Open(path)
			requirePhaseSave(t, err)
			for p := 1; p <= 2; p++ {
				r, err := store.GetRace(p)
				requirePhaseSave(t, err)
				r.Governor[0] = model.Governor{Active: true, Money: 200}
				activateFixtureGovernor(r, p)
				r.Governor[p].Money = 200
				requirePhaseSave(t, store.PutRace(r))
			}
			state, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
			requirePhaseSave(t, err)
			t.Cleanup(func() {
				_ = state.Stop(ctxT(t, 5*time.Second))
				_ = store.Close()
			})
			setScope := func(gov int, star, planet uint8) {
				onActor(t, state, func() {
					state.dirs[0][gov] = model.Directory{Level: model.LevelPlan, StarNum: star, PlanetNum: planet}
				})
			}
			issue := func(p, gov int, line string) string {
				resp := &recordingResponder{}
				requirePhaseSave(t, state.HandleCommand(ctxT(t, 5*time.Second), p, gov, line, resp))
				return resp.text()
			}
			const locationRefusal = "You can only set a minimum price for your lot from the location it was sold.\n"
			refuse := func(p, gov int, command, reply string) {
				before := digest(t, store)
				if out := issue(p, gov, command); out != reply || digest(t, store) != before {
					t.Fatalf("%s should refuse with no durable changes: %q", command, out)
				}
			}
			acceptBid := func(p, gov int, line string, value uint64, destination uint8) {
				if out := issue(p, gov, line); !strings.Contains(out, "Bid accepted.") {
					t.Fatalf("%s should be accepted: %q", line, out)
				}
				lot, err := store.GetCommod(1)
				requirePhaseSave(t, err)
				if lot == nil || int(lot.Governor) != 1 || int(lot.Bidder) != p || int(lot.BidderGov) != gov ||
					lot.Bid != value || lot.StarTo != destination || lot.PlanetTo != 0 {
					t.Fatalf("%s persisted the wrong bid: %+v", line, lot)
				}
			}

			setScope(1, 0, 0)
			if out := issue(1, 1, "sell f 12"); !strings.Contains(out, "Lot #1 - 12 units of fuel.") {
				t.Fatal(out)
			}
			if scenario == "distant self-bid" {
				setScope(1, 1, 0)
				refuse(1, 1, "bid 1 0", locationRefusal)
			} else {
				// Governor zero may issue from the source while the listing
				// governor is elsewhere. Neither coordinate may be ignored.
				setScope(0, 0, 0)
				setScope(1, 1, 0)
				refuse(1, 0, "bid 1 0", locationRefusal)
				setScope(1, 0, 1)
				refuse(1, 0, "bid 1 0", locationRefusal)

				setScope(1, 0, 0)
				acceptBid(1, 1, "bid 1 0", 0, 0)
				// C still uses the issuing governor for destination and
				// cash when the listing governor's coordinates match.
				setScope(0, 1, 0)
				acceptBid(1, 0, "bid 1 100", 100, 1)
				refuse(1, 1, "bid 1 109", "You have to bid more than 110.\n")
				acceptBid(1, 1, "bid 1 110", 110, 0)
				onActor(t, state, func() {
					state.dirs[1][2] = model.Directory{Level: model.LevelPlan, StarNum: 1}
				})
				acceptBid(2, 2, "bid 1 121", 121, 1)
			}

			requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 5*time.Second)))
			requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 5*time.Second)))
			// Inspect the update commits on cold open without a final
			// actor flush that could hide incomplete durability.
			onActor(t, state, func() { state.halt("fixture exits without a shutdown flush", "") })
			if err := state.Stop(ctxT(t, 5*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) {
				t.Fatal(err)
			}
			requirePhaseSave(t, store.Close())
			cold, err := db.Open(path)
			requirePhaseSave(t, err)
			defer func() { _ = cold.Close() }()
			if rec := commitRecord(t, cold); rec.Kind != db.CommitKindUpdate || rec.Turn != 2 || rec.CommitSeq != 3 {
				t.Fatalf("unexpected cold commit record: %+v", rec)
			}
			lot, err := cold.GetCommod(1)
			requirePhaseSave(t, err)
			source, err := cold.GetPlanet(0, 0)
			requirePhaseSave(t, err)
			destination, err := cold.GetPlanet(1, 0)
			requirePhaseSave(t, err)
			if source.Info[0].Fuel != 6 || destination.Info[0].Fuel != 0 {
				t.Fatal("source escrow or own destination stock changed after bidding")
			}
			assertMarketAccount(t, cold, 1, 0, 200, 0, 0, 0)
			if scenario == "distant self-bid" {
				want := model.Commodity{Number: 1, Owner: 1, Governor: 1, Type: model.CommodFuel, Amount: 12, Deliver: true}
				if lot == nil || *lot != want || destination.Info[1].Fuel != 0 {
					t.Fatalf("refused bid affected the cold market: lot=%+v buyer fuel=%d", lot, destination.Info[1].Fuel)
				}
				assertMarketAccount(t, cold, 1, 1, 200, 0, 0, 0)
				assertMarketAccount(t, cold, 2, 2, 200, 0, 0, 0)
				checkMarketFree(t, cold)
				has, err := cold.HasTelegrams(1, 1)
				requirePhaseSave(t, err)
				if has {
					t.Fatal("refused self-bid produced a treasury receipt")
				}
				return
			}

			if lot != nil || destination.Info[1].Fuel != 12 {
				t.Fatalf("cross-race bid did not settle durably: lot=%+v buyer fuel=%d", lot, destination.Info[1].Fuel)
			}
			assertMarketAccount(t, cold, 1, 1, 321, 0, 121, 0)
			assertMarketAccount(t, cold, 2, 2, 32, 168, 0, 0)
			checkMarketFree(t, cold, 1)
		})
	}
}

func TestCR14MarketListingDispatcher(t *testing.T) {
	first, second := newTurnPhaseFixture("Source"), newTurnPhaseFixture("Destination")
	first.star.AP[0], first.star.Governor[0] = 20, 1
	second.star.XPos, second.star.Governor[1] = 20000, 2
	second.planet.Sectors[0].Owner, second.planet.Sectors[0].Race = 2, 2
	second.planet.Info[1], second.planet.Info[0] = second.planet.Info[0], model.PlInfo{}
	first.planet.Info[0].Fuel, first.planet.Info[0].Resource = 18, 30
	first.planet.Sectors[0].Resource, second.planet.Sectors[0].Resource = 0, 0
	first.planet.Ships, second.planet.Ships = 1, 2
	ports := []*model.Ship{phaseCargo(1), phaseCargo(2)}
	for i, port := range ports {
		port.Type, port.StOrbits, port.Owner, port.Race = model.OtypePort, uint8(i), uint8(i+1), uint8(i+1)
		port.Docked, port.WhatDest = true, model.LevelPlan
		port.Popn, port.BuildCost = 0, 0
	}
	path := seedTurnPhases(t, []turnPhaseFixture{first, second}, ports, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	for p := 1; p <= 2; p++ {
		r, err := store.GetRace(p)
		requirePhaseSave(t, err)
		activateFixtureGovernor(r, p)
		r.Governor[p].Money = 200
		requirePhaseSave(t, store.PutRace(r))
	}
	for _, n := range []uint32{7, 12} {
		requirePhaseSave(t, store.PutCommod(&model.Commodity{Number: n}))
		requirePhaseSave(t, store.DeleteCommod(n))
	}
	state, err := New(testConfig(t, path), store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	defer func() { _ = state.Stop(ctxT(t, 5*time.Second)) }()
	onActor(t, state, func() {
		state.dirs[0][1] = model.Directory{Level: model.LevelPlan}
		state.dirs[1][2] = model.Directory{Level: model.LevelPlan, StarNum: 1}
	})
	issue := func(p int, line string) string {
		resp := &recordingResponder{}
		requirePhaseSave(t, state.HandleCommand(ctxT(t, 5*time.Second), p, p, line, resp))
		return resp.text()
	}

	before := digest(t, store)
	reg := &fakeRegistry{}
	state.SetRegistry(reg)
	store.SetMetaFault(func(stage string) error {
		if stage == "market-listing.before-commit" {
			return errors.New("listing failed after escrow, free list and news writes")
		}
		return nil
	})
	out := issue(1, "sell f 12")
	if !strings.Contains(out, "was not recorded") || strings.Contains(out, "Lot #") ||
		strings.Contains(reg.all(), "for sale") || digest(t, store) != before {
		t.Fatalf("failed listing published a lot or changed the store: %s", out)
	}
	onActor(t, state, func() {
		if state.planets[0][0].Info[0].Fuel != 18 || state.stars[0].AP[0] != 20 {
			t.Error("failed listing changed actor escrow")
		}
		state.stars[0].AP[0]--
	})
	store.SetMetaFault(nil)
	out = issue(1, "sell f 12")
	if !strings.Contains(out, "pending changes") || digest(t, store) != before {
		t.Fatalf("pending AP was written or insufficiently guarded: %s", out)
	}
	onActor(t, state, func() { state.stars[0].AP[0]++ })

	// AP is now settled. Test the stock witness independently and keep
	// enough stock on both sides so quantity checks cannot mask a lost preimage.
	onActor(t, state, func() { state.planets[0][0].Info[0].Fuel++ })
	out = issue(1, "sell f 12")
	if !strings.Contains(out, "pending changes") || strings.Contains(out, "Lot #") ||
		strings.Contains(reg.all(), "for sale") || digest(t, store) != before {
		t.Fatalf("pending source stock with matching AP was not refused: %s", out)
	}
	onActor(t, state, func() {
		if state.stars[0].AP[0] != 20 || state.planets[0][0].Info[0].Fuel != 19 {
			t.Error("refused listing changed actor stock or AP")
		}
		state.planets[0][0].Info[0].Fuel--
	})

	// After the initial comparison, change only the durable stock. The
	// checked transaction must retain this newer value and publish nothing.
	var newerDigest string
	store.SetMetaFault(func(stage string) error {
		if stage != "market-listing.before" {
			return nil
		}
		planet, err := store.GetPlanet(0, 0)
		if err != nil {
			return err
		}
		planet.Info[0].Fuel--
		if err := store.PutPlanet(planet); err != nil {
			return err
		}
		newerDigest, err = store.WorldDigest()
		return err
	})
	out = issue(1, "sell f 12")
	store.SetMetaFault(nil)
	if !strings.Contains(out, string(db.CommandStale)) || strings.Contains(out, "Lot #") ||
		strings.Contains(reg.all(), "for sale") || newerDigest == "" || newerDigest == before ||
		digest(t, store) != newerDigest {
		t.Fatalf("late source stock change with matching AP was not refused atomically: %s", out)
	}
	onActor(t, state, func() {
		if state.stars[0].AP[0] != 20 || state.planets[0][0].Info[0].Fuel != 18 {
			t.Error("stale listing changed actor stock or AP")
		}
	})
	settled, err := store.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	if settled.Info[0].Fuel != 17 {
		t.Fatalf("stale listing replaced newer stock: %d", settled.Info[0].Fuel)
	}
	settled.Info[0].Fuel = 18
	requirePhaseSave(t, store.PutPlanet(settled))
	if digest(t, store) != before {
		t.Fatal("restoring the source stock left another durable record changed")
	}

	if out = issue(1, "sell f 12"); !strings.Contains(out, "Lot #12 - 12 units of fuel.") {
		t.Fatal(out)
	}
	if got := reg.all(); strings.Count(got, "Lot #12 - 12 units of fuel for sale") != 2 {
		t.Fatalf("sale notices: %s", got)
	}
	news, _, err := store.ReadNewsFrom(model.NewsTransfer, 0)
	requirePhaseSave(t, err)
	if len(news) != 1 || !strings.Contains(news[0], "Lot #12 - 12 units of fuel for sale") {
		t.Fatalf("sale lacks durable transfer news: %v", news)
	}
	planet, err := store.GetPlanet(0, 0)
	requirePhaseSave(t, err)
	star, err := store.GetStar(0)
	requirePhaseSave(t, err)
	if planet.Info[0].Fuel != 6 || star.AP[0] != 8 {
		t.Fatalf("listing lacked durable escrow: fuel=%d AP=%d", planet.Info[0].Fuel, star.AP[0])
	}
	onActor(t, state, func() {
		if state.planets[0][0].Info[0].Fuel != 6 || state.stars[0].AP[0] != 8 {
			t.Error("durable escrow was not installed on the actor")
		}
	})
	checkMarketFree(t, store, 7)
	if rec := commitRecord(t, store); rec.Kind != db.CommitKindInit || rec.CommitSeq != 1 {
		t.Fatalf("market command advanced the turn: %+v", rec)
	}

	before = digest(t, store)
	for _, cmd := range []string{"bid 12 -1", "bid 12 bad", "bid 12 201", "bid 4294967308 100"} {
		if out = issue(2, cmd); out == "" || strings.Contains(out, "accepted") || digest(t, store) != before {
			t.Fatalf("invalid input %q changed the market: %s", cmd, out)
		}
	}
	store.SetMetaFault(func(stage string) error {
		if stage == "market-bid.before-commit" {
			return errors.New("bid transaction aborted")
		}
		return nil
	})
	if out = issue(2, "bid 12 100"); !strings.Contains(out, "was not recorded") || strings.Contains(out, "charged") ||
		strings.Contains(out, "accepted") || digest(t, store) != before {
		t.Fatalf("failed bid affected the auction: %s", out)
	}
	store.SetMetaFault(nil)
	if out = issue(2, "bid 12 100"); !strings.Contains(out, "additional 9") || !strings.Contains(out, "Bid accepted.") {
		t.Fatal(out)
	}
	if out = issue(2, "bid"); !strings.Contains(out, "Dest/Targ") {
		t.Fatal(out)
	}
	assertMarketAccount(t, store, 2, 2, 200, 0, 0, 0)
	requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 5*time.Second)))
	requirePhaseSave(t, state.TriggerSegment(ctxT(t, 5*time.Second)))
	requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 5*time.Second)))
	planet, err = store.GetPlanet(1, 0)
	requirePhaseSave(t, err)
	if planet.Info[1].Fuel != 12 {
		t.Fatalf("command-created lot was not delivered: fuel=%d", planet.Info[1].Fuel)
	}
	checkMarketFree(t, store, 12, 7)
	if out = issue(2, "treasury"); !strings.Contains(out, "Costs last update was: 109") ||
		!strings.Contains(out, "Market:   109") || !strings.Contains(out, "You have: 91") {
		t.Fatal(out)
	}
	if out = issue(1, "treasury"); !strings.Contains(out, "Income last update was: 100") ||
		!strings.Contains(out, "Market:   100") || !strings.Contains(out, "You have: 300") {
		t.Fatal(out)
	}
	if out = issue(1, "sell r 1"); !strings.Contains(out, "Lot #12 - 1 units of resources.") {
		t.Fatalf("re-listing did not use the settled slot: %s", out)
	}
	checkMarketFree(t, store, 7)
	newLot, err := store.GetCommod(12)
	requirePhaseSave(t, err)
	if *newLot != (model.Commodity{Number: 12, Owner: 1, Governor: 1, Amount: 1}) {
		t.Fatalf("reused lot retained old auction state: %+v", newLot)
	}
	store.SetMetaFault(func(stage string) error {
		if stage == "market-bid.commit-error" {
			return errors.New("bid reported a failure after becoming visible")
		}
		return nil
	})
	out = issue(2, "bid 12 1")
	if !strings.Contains(out, "outcome is uncertain") || strings.Contains(out, "accepted") ||
		state.Mode() != ModeHalted || !store.CommandWriteUncertain() {
		t.Fatalf("uncertain bid was reported as success or did not halt: %s", out)
	}
	uncertain := digest(t, store)
	if err := state.Stop(ctxT(t, 5*time.Second)); !errors.Is(err, ErrHaltedNotFlushed) || digest(t, store) != uncertain {
		t.Fatalf("uncertain bid triggered an unsafe shutdown flush: %v", err)
	}
}

func TestCR14MarketBeforePlanetIncomeAndMaintenanceAfter(t *testing.T) {
	first, second := newTurnPhaseFixture("Source"), newTurnPhaseFixture("Destination")
	second.star.Governor[1], second.star.Ships = 2, 1
	second.planet.Sectors[0].Owner, second.planet.Sectors[0].Race, second.planet.Sectors[0].Troops = 2, 2, 11
	second.planet.Info[1], second.planet.Info[0] = second.planet.Info[0], model.PlInfo{}
	second.planet.Info[1].Tax, second.planet.Info[1].NewTax = 5, 5
	capital := phaseCargo(1)
	capital.Type, capital.Owner, capital.Race, capital.Governor = model.OtypeGov, 2, 2, 2
	capital.WhatOrbits, capital.StOrbits = model.LevelStar, 1
	path := seedTurnPhases(t, []turnPhaseFixture{first, second}, []*model.Ship{capital}, 0)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	defer func() { _ = store.Close() }()
	r, err := store.GetRace(2)
	requirePhaseSave(t, err)
	r.Morale, r.Governor[2].Active = 50, true
	requirePhaseSave(t, store.PutRace(r))
	requirePhaseSave(t, store.PutCommod(&model.Commodity{Number: 1, Owner: 1, Deliver: true, Amount: 5,
		Bidder: 2, BidderGov: 2, Bid: 50, StarTo: 1}))
	cfg := testConfig(t, path)
	cfg.IncomeFactor = 1
	state, err := New(cfg, store, Options{Now: func() time.Time { return mirrorTurnClock }})
	requirePhaseSave(t, err)
	defer func() { _ = state.Stop(ctxT(t, 5*time.Second)) }()
	requirePhaseSave(t, state.TriggerUpdate(ctxT(t, 5*time.Second)))
	lot, err := store.GetCommod(1)
	requirePhaseSave(t, err)
	if lot == nil || lot.Bidder != 0 || lot.Amount != 5 {
		t.Fatalf("buyer spent tax income that had not been collected at settlement: %+v", lot)
	}
	r, err = store.GetRace(2)
	requirePhaseSave(t, err)
	g := r.Governor[2]
	if g.Income != 100 || g.Maintain != 11 || g.Money != 89 || r.Morale != 51 {
		t.Fatalf("maintenance must consume collected taxes before running a shortfall: income=%d maintain=%d money=%d morale=%d",
			g.Income, g.Maintain, g.Money, r.Morale)
	}
}

func TestCR14UnsafeDestinationCapacityAndPersistedSelfBid(t *testing.T) {
	// Model an already persisted self-bid. The store has no snapshot of
	// the listing governor's scope at bid time. Settlement follows C's
	// debit/credit-before-freight order for the existing row.
	lots := []model.Commodity{
		{Number: 1, Owner: 1, Governor: 1, Deliver: true, Amount: 2, Bidder: 2, BidderGov: 2, Bid: 1, StarTo: 1},
		{Number: 2, Owner: 2, Governor: 2, Deliver: true, Type: model.CommodDestruct, Amount: 4, Bidder: 2, BidderGov: 2, Bid: 100, StarTo: 1},
	}
	path := marketTurnFixture(t, 100000, 100, lots)
	store, err := db.Open(path)
	requirePhaseSave(t, err)
	p, err := store.GetPlanet(1, 0)
	requirePhaseSave(t, err)
	p.Info[1].Resource = 65534
	requirePhaseSave(t, store.PutPlanet(p))
	requirePhaseSave(t, store.Close())
	store = runTurnPhases(t, path, "update", 41)
	assertMarketAccount(t, store, 2, 2, 61, 139, 100, 0)
	lot, err := store.GetCommod(1)
	requirePhaseSave(t, err)
	if lot == nil || lot.Amount != 2 || lot.Bidder != 0 {
		t.Fatalf("overflowing delivery lost its escrow: %+v", lot)
	}
	p, err = store.GetPlanet(1, 0)
	requirePhaseSave(t, err)
	if p.Info[1].Resource != 65534 || p.Info[1].Destruct != 4 {
		t.Fatalf("wrong durable stock after overflow control: %+v", p.Info[1])
	}
	checkMarketFree(t, store, 2, 40)
}
