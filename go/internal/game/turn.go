package game

import (
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/phreddrick/GB/go/internal/db"

	"github.com/phreddrick/GB/go/internal/model"
)

// doUpdate performs a full game update (production, combat, etc.).
// Corresponds to do_update() + do_turn(update=1) in doturn.c / GB_server.c.
// Called exclusively by the actor goroutine, through runTurn (lifecycle.go),
// which handles mode transitions, panic isolation and the atomic commit of
// the world and the schedule (commit.go). Nothing here writes to the store.
func (s *State) doUpdate() {
	s.sched.numUpdates++

	s.sched.nextUpdate = s.sched.nextUpdate.Add(s.updateInterval())
	s.sched.numSegments = 0
	s.sched.nextSegment = s.sched.nextUpdate.Add(-time.Duration(s.cfg.MovesPerUpdate-1) * s.segmentInterval())

	if err := s.doTurn(true); err != nil {
		// A turn that cannot read its inputs must not be skipped silently:
		// fail closed; runTurn reloads the last commit and halts.
		panic(fmt.Sprintf("update %d aborted: %v", s.sched.numUpdates, err))
	}

	s.shout(fmt.Sprintf("\n*** UPDATE %d COMPLETE ***\n", s.sched.numUpdates))
}

// doSegment performs a movement segment between updates.
// Corresponds to do_segment() + do_turn(update=0) in GB_server.c.
// Called exclusively by the actor goroutine, through runTurn.
func (s *State) doSegment() {
	if s.sched.numSegments >= s.cfg.MovesPerUpdate-1 {
		// Already fired all segments for this update cycle; move the segment
		// timer past the update so the loop does not spin on it.
		s.sched.nextSegment = s.sched.nextUpdate
		s.logger.Info("segment skipped: all segments of this cycle already ran", slog.String("op", "turn.segment"),
			slog.Int("segment", s.sched.numSegments), slog.Int("moves_per_update", s.cfg.MovesPerUpdate))
		return
	}
	s.sched.numSegments++

	s.sched.nextSegment = s.sched.nextSegment.Add(s.segmentInterval())

	if err := s.doTurn(false); err != nil {
		panic(fmt.Sprintf("segment %d aborted: %v", s.sched.numSegments, err))
	}

	s.shout(fmt.Sprintf("\n*** MOVEMENT %d DONE ***\n", s.sched.numSegments))
}

// doTurn executes one game turn on the in-memory world.
// If update is true, performs full production + movement; otherwise movement only.
// Corresponds to do_turn() in doturn.c. It returns an error only when the
// turn's inputs could not be read. It performs no store write: the whole
// world is committed by runTurn in one transaction after it returns, and the
// store's write fence refuses anything else while it runs (CR-18).
func (s *State) orderedShipIDs() []uint32 {
	ids := make([]uint32, 0, len(s.ships))
	for id, ship := range s.ships {
		if ship != nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (s *State) doTurn(update bool) error {
	// Reload ships from DB to pick up any changes made by player commands
	// since the last turn. Stars and races are kept in memory.
	ships, preimages, revision, err := s.store.TurnShips()
	if err != nil {
		return fmt.Errorf("reload ships: %w", err)
	}
	s.turnAlloc.shipPins = s.shipPinsBeforeReload(ships)
	s.turnAlloc.shipReadRevision = revision
	s.ships = ships

	if s.testHooks != nil && s.testHooks.afterTurnShipLoad != nil {
		s.testHooks.afterTurnShipLoad()
	}

	// The early fleet passes see the same IDs in the same order. Each pass
	// checks current liveness/speed after earlier actions. New ships from
	// planet work are created after these passes, as in C.
	shipIDs := s.orderedShipIDs()

	if update {
		// Reset per-turn accumulators.
		s.power = [model.MaxPlayers]model.Power{}
		// Recount exclusive control from the current update's census.
		for i := range s.blocks {
			s.blocks[i].SystemsOwned = 0
		}
		// Reset per-turn stinfo scratch data.
		s.stinfo = [model.NumStars][model.MaxPlanets]StarPlanetInfo{}
	}

	// --- Mine pre-pass: trigger auto-detonation for armed mines ---
	// Corresponds to `for(i=1;i<=Num_ships;i++) domine(i,0)` in doturn.c.
	for _, shipNo := range shipIDs {
		ship := s.ships[shipNo]
		if ship != nil && ship.Alive && ship.Type == model.StypeMine {
			s.doMine(shipNo, false)
		}
	}

	// --- Star stability and planetary motion before ship actions ---
	// planetCount counts non-asteroid planets (mirrors Planet_count in C).
	planetCount := 0
	for i, star := range s.stars {
		if star == nil {
			continue
		}
		s.Progress()
		starPlanets := s.planets[uint8(i)]

		if update {
			s.fixStability(star)
		}

		for pnum := uint8(0); pnum < star.NumPlanets; pnum++ {
			planet := starPlanets[pnum]
			if planet == nil {
				continue
			}
			if planet.Type != model.PlanetAsteroid {
				planetCount++
			}
			if update {
				s.movePlanet(star, planet, i, int(pnum))
			}
		}
	}

	if update {
		// Reset VN brain accumulators.
		s.vnTotalMad = 0
		s.vnMostMad = 0

		// Accumulate VN brain from sdata hit-list, and reset per-race counters.
		// Mirrors the race pre-pass in doturn.c lines 109-138.
		if s.sdata != nil {
			for i, r := range s.races {
				if r == nil {
					continue
				}
				s.vnTotalMad += s.sdata.VNHitList[i]
				if s.vnMostMad == 0 ||
					s.sdata.VNHitList[s.vnMostMad-1] <= s.sdata.VNHitList[i] {
					s.vnMostMad = uint8(i + 1)
				}
			}
		}

		// Reset per-race counters that are recalculated each update.
		for _, r := range s.races {
			if r == nil {
				continue
			}
			r.ControlledPlanets = 0
			r.PlanetPoints = 0
			for j := 0; j <= model.MaxGovernors; j++ {
				if r.Governor[j].Active {
					r.Governor[j].CostTech = 0
					r.Governor[j].Income = 0
					if s.cfg.Market {
						r.Governor[j].Maintain = 0
						r.Governor[j].CostMarket = 0
						r.Governor[j].ProfitMarket = 0
					}
				}
			}
		}
	}

	// Report prior ground assaults after mines and orbital motion, before ships.
	s.outputGroundAttacks()
	if update && s.cfg.Market {
		if err := s.settleMarket(); err != nil {
			return err
		}
	}

	// C interleaves domass and doown in ascending ship order before
	// movement, for both updates and segments.
	if err := s.prepareShipMassAndOwnership(shipIDs); err != nil {
		return err
	}

	var presence []turnStarPresence
	if update {
		presence = make([]turnStarPresence, len(s.stars))
	}

	// --- Per-ship processing: slower ships first (speed 0..9) ---
	for speed := 0; speed <= 9; speed++ {
		for _, id := range shipIDs {
			ship := s.ships[id]
			if ship == nil || !ship.Alive {
				continue
			}
			if int(ship.OrderedSpeed()) != speed {
				continue
			}
			s.doShip(ship, update, presence)
			// Missiles not aimed at a planet fire now (planet-aimed ones fire later).
			if ship.Type == model.StypeMissile && !s.shipAttacksPlanet(ship) {
				s.doMissile(ship)
			}
		}
	}

	if update && s.cfg.Market {
		if err := s.accrueShipMaintenance(shipIDs); err != nil {
			return err
		}
	}

	// C samples dead hulls before orbit rebuild and late weapons. Hold this
	// batch until commit, so later actions cannot find a replacement at
	// an old ID. Late casualties become eligible on the next turn.
	for _, number := range shipIDs {
		if ship := s.ships[number]; ship != nil && !ship.Alive {
			s.turnAlloc.retirements = append(s.turnAlloc.retirements, db.ShipRetirement{
				Number: number, Preimage: preimages[number],
			})
		}
	}

	// --- Rebuild orbit chains ---
	// Clear all nextship/ships pointers, then re-insert every alive ship.
	// Mirrors the orbit rebuild block in do_turn() in doturn.c.
	s.rebuildOrbitChains(shipIDs)

	// --- ABM pass: ABMs defend their planet ---
	for _, id := range shipIDs {
		ship := s.ships[id]
		if ship != nil && ship.Alive && ship.Type == model.OtypeABM {
			s.doABM(ship)
		}
	}

	// --- Missile attack-planet pass ---
	for _, id := range shipIDs {
		ship := s.ships[id]
		if ship != nil && ship.Alive && ship.Type == model.StypeMissile && s.shipAttacksPlanet(ship) {
			s.doMissile(ship)
		}
	}

	// Finish each star before the next star's planet pass. Occupation is
	// sampled before production, while AP uses the census from production
	// plus ship presence sampled during the earlier ship pass.
	for i, star := range s.stars {
		if star == nil {
			continue
		}
		s.Progress()
		var occupied uint64
		for pnum := uint8(0); pnum < star.NumPlanets; pnum++ {
			planet := s.planets[uint8(i)][pnum]
			if planet == nil {
				continue
			}
			// As in doturn.c, segments also accrue this census. Only a
			// full update resets it, pays it out and advances victory.
			half := uint16(planet.MaxX) * uint16(planet.MaxY) / 2
			for player := range planet.Info {
				owned := planet.Info[player].NumSectsOwned
				if owned == 0 {
					continue
				}
				occupied |= 1 << uint(player)
				race := s.races[player]
				if race == nil {
					continue
				}
				if planet.Type != model.PlanetAsteroid && owned > half {
					race.ControlledPlanets++
				}
				// Draw separately for every occupying race, even without a capital.
				if points := s.planetPoints(planet.Type); points > 0 {
					race.PlanetPoints += uint64(points)
				}
			}
			star.Inhabited |= occupied
			if update {
				s.doPlanet(star, planet, i, int(pnum), update)
				for player := range planet.Info {
					presence[i].popn[player] += uint64(planet.Info[player].Popn)
				}
			}
		}
		if update {
			s.finishStarAccounting(star, presence[i], occupied)
		}
	}

	// Test-only fault point: local ship and planet work is complete, before
	// global accounting and the atomic commit.
	if s.testHooks != nil && s.testHooks.midTurn != nil {
		s.testHooks.midTurn(update)
	}

	if update {
		// --- Sdata AP update ---
		// Add planet_points APs to universe-level sdata, for governed races.
		for i := 0; i < len(s.races); i++ {
			r := s.races[i]
			if r == nil {
				continue
			}
			s.blocks[i].VPs = 0 // finalized below

			if s.governed(r) {
				aps := int(s.sdata.AP[i]) + int(r.PlanetPoints)
				if aps > 255 {
					aps = 255
				}
				s.sdata.AP[i] = uint8(aps)
			}
		}

		// --- Victory score calculation ---
		type victCalc struct {
			numSects int64
			shipCost int64
			shipTech int64
			res      int64
			des      int64
			fuel     int64
			money    int64
			morale   int64
		}
		vcs := make([]victCalc, model.MaxPlayers)

		for i := 0; i < model.MaxPlayers; i++ {
			if i < len(s.races) && s.races[i] != nil {
				vcs[i].morale = s.races[i].Morale
				vcs[i].money = int64(s.races[i].Governor[0].Money)
				for j := 1; j <= model.MaxGovernors; j++ {
					if s.races[i].Governor[j].Active {
						vcs[i].money += int64(s.races[i].Governor[j].Money)
					}
				}
			}
		}

		// Accumulate sectors, resources from planets.
		for _, byPlanet := range s.planets {
			for _, planet := range byPlanet {
				if planet == nil {
					continue
				}
				for j := 0; j < model.MaxPlayers; j++ {
					pi := &planet.Info[j]
					if !pi.Explored {
						continue
					}
					vcs[j].numSects += int64(pi.NumSectsOwned)
					vcs[j].res += int64(pi.Resource)
					vcs[j].des += int64(pi.Destruct)
					vcs[j].fuel += int64(pi.Fuel)
				}
			}
		}

		// Accumulate ship costs and tech.
		for _, ship := range s.ships {
			if ship == nil || !ship.Alive {
				continue
			}
			idx := int(ship.Owner) - 1
			if idx < 0 || idx >= model.MaxPlayers {
				continue
			}
			vcs[idx].shipCost += int64(ship.BuildCost)
			vcs[idx].shipTech += int64(ship.Tech)
			vcs[idx].res += int64(ship.Resource)
			vcs[idx].des += int64(ship.Destruct)
			vcs[idx].fuel += int64(ship.Fuel)
		}

		// Compute victory_score for each race.
		// Mirrors doturn.c lines 402-415.
		const (
			victSect    = 1000
			victShip    = 333
			victTech    = 0.10
			victRes     = 100
			victFuel    = 15
			victMoney   = 5
			victDivisor = 10000
		)
		for i := 0; i < len(s.races); i++ {
			r := s.races[i]
			if r == nil {
				continue
			}
			vc := &vcs[i]
			raw := victSect*vc.numSects +
				victShip*(vc.shipCost+int64(victTech*float64(vc.shipTech))) +
				victRes*(vc.res+vc.des) +
				victFuel*vc.fuel +
				victMoney*vc.money
			raw /= victDivisor
			raw = int64(moraleFactor(float64(vc.morale)) * float64(raw))
			r.VictoryScore = uint64(raw)
		}

		// --- Per-race post-update ---
		const (
			victoryPercent = 10 // from tweakables.h
			victoryUpdates = 5  // from tweakables.h
			mesoPop        = 20000.0
		)
		for i := 0; i < len(s.races); i++ {
			r := s.races[i]
			if r == nil {
				continue
			}

			// Collective intelligence update.
			if r.CollectiveIQ {
				x := (2.0 / math.Pi) * math.Atan(float64(s.power[i].Popn)/mesoPop)
				r.IQ = uint8(float64(r.IQLimit) * x * x)
			}

			r.Tech += float64(r.IQ) / 100.0
			r.Morale += int64(s.power[i].PlanetsOwned)
			s.makeDiscoveries(r)
			r.Turn++

			// Victory turn tracking.
			threshold := uint16(planetCount) * victoryPercent / 100
			if r.ControlledPlanets >= threshold {
				r.VictoryTurns++
			} else {
				r.VictoryTurns = 0
			}

			// C's floor-rounded half-victory threshold unlocks translation.
			halfThreshold := uint16(planetCount) * victoryPercent / 200
			if r.ControlledPlanets >= halfThreshold {
				for j := 0; j < len(s.races); j++ {
					if s.races[j] != nil {
						s.races[j].Translate[i] = 100
					}
				}
			}

			// Block VPs = 10 * systems_owned.
			s.blocks[i].VPs = uint64(s.blocks[i].SystemsOwned) * 10
			if s.cfg.Market {
				for gov := range r.Governor {
					if r.Governor[gov].Active {
						if err := chargeMaintenance(r, gov, r.Governor[gov].Maintain); err != nil {
							return err
						}
					}
				}
			}
		}

		// --- Handle victory ---
		s.handleVictory(planetCount, victoryPercent, victoryUpdates)

		// --- Power money: accumulate from governor accounts ---
		for i := 0; i < len(s.races); i++ {
			r := s.races[i]
			if r == nil {
				continue
			}
			s.power[i].Money = 0
			for _, governor := range r.Governor {
				if governor.Active {
					if err := addMarketAmount(&s.power[i].Money, governor.Money); err != nil {
						return fmt.Errorf("power balance for race %d: %w", r.PlayerNum, err)
					}
				}
			}
		}

		s.computePowerBlocks()
	}

	// Notify all races. These notices are buffered and delivered only after
	// the turn has committed (commit.go), so "finished" means durable.
	for _, r := range s.races {
		if r == nil {
			continue
		}
		if update {
			s.notifyRace(r.PlayerNum, "Finished with update.\n")
		} else {
			s.notifyRace(r.PlayerNum, "Finished with movement segment.\n")
		}
	}
	return nil
}

// planetPoints returns the original C weights from tweakables.h.
func (s *State) planetPoints(kind uint8) int {
	switch kind {
	case model.PlanetAsteroid:
		return 1
	case model.PlanetEarth:
		return s.intRand(5, 8)
	case model.PlanetGasGiant:
		return s.intRand(8, 20)
	case model.PlanetMars, model.PlanetIceball, model.PlanetWater, model.PlanetForest, model.PlanetDesert:
		return s.intRand(2, 3)
	default:
		return 0
	}
}

// turnStarPresence holds the in-turn inputs to per-star AP generation.
type turnStarPresence struct {
	popn  [model.MaxPlayers]uint64
	ships [model.MaxPlayers]uint16
}

func (s *State) finishStarAccounting(star *model.Star, presence turnStarPresence, occupied uint64) {
	for i, popn := range presence.popn {
		if popn == 0 {
			star.ClearInhabited(i + 1)
			continue
		}
		star.SetInhabited(i + 1)
		if popn > math.MaxInt {
			popn = math.MaxInt
		}
		aps := int(star.AP[i]) + s.apAdd(int(presence.ships[i]), int(popn), s.races[i])
		if aps > 255 {
			aps = 255
		}
		star.AP[i] = uint8(aps)
	}

	if occupied == 0 {
		return
	}
	for i := range s.races {
		bl := &s.blocks[i]
		members := bl.Invite & bl.Pledge
		if members != 0 && occupied&^members == 0 {
			bl.SystemsOwned++
		}
	}
}

// rebuildOrbitChains clears all nextship/ships linked-list pointers and
// re-inserts every alive ship into the appropriate orbit list.
// Mirrors the orbit rebuild block in do_turn() in doturn.c.
func (s *State) rebuildOrbitChains(shipIDs []uint32) {
	// Track Carrier occupancy from the same live members as the rebuilt lists.
	carrierSpace := make(map[*model.Ship]uint64)
	// Clear all pointers.
	for _, ship := range s.ships {
		if ship == nil {
			continue
		}
		if ship.Alive && ship.Type == model.StypeCarrier {
			carrierSpace[ship] = 0
		}
		ship.NextShip = 0
		ship.Ships = 0
	}
	if s.sdata != nil {
		s.sdata.Ships = 0
	}
	for _, star := range s.stars {
		if star != nil {
			star.Ships = 0
		}
	}
	for _, byPlanet := range s.planets {
		for _, planet := range byPlanet {
			if planet != nil {
				planet.Ships = 0
			}
		}
	}

	// Reverse a canonical ascending list to match C prepend behaviour.
	for _, n := range slices.Backward(shipIDs) {
		ship := s.ships[n]
		if ship == nil || !ship.Alive {
			continue
		}
		switch ship.WhatOrbits {
		case model.LevelUniv:
			if s.sdata != nil {
				ship.NextShip = s.sdata.Ships
				s.sdata.Ships = ship.Number
			}
		case model.LevelStar:
			if int(ship.StOrbits) < len(s.stars) && s.stars[ship.StOrbits] != nil {
				star := s.stars[ship.StOrbits]
				ship.NextShip = star.Ships
				star.Ships = ship.Number
			}
		case model.LevelPlan:
			starMap := s.planets[ship.StOrbits]
			if starMap != nil {
				planet := starMap[ship.PNumOrbits]
				if planet != nil {
					ship.NextShip = planet.Ships
					planet.Ships = ship.Number
				}
			}
		case model.LevelShip:
			parent := s.ships[ship.DestShipNo]
			if parent != nil {
				ship.NextShip = parent.Ships
				parent.Ships = ship.Number
				if _, ok := carrierSpace[parent]; ok {
					carrierSpace[parent] += uint64(ship.Size)
				}
			}
		}
	}
	for carrier, occupied := range carrierSpace {
		// An unrepresentable hold remains ineligible for construction. Never
		// turn an overflow into a small, apparently available hangar.
		if occupied <= math.MaxUint16 {
			carrier.Hanger = uint16(occupied)
		}
	}
}

// computePowerBlocks aggregates per-player Power[] totals into PowerBlocks.
// Corresponds to compute_power_blocks() in GB_server.c.
func (s *State) computePowerBlocks() {
	pb := &s.powerBlocks
	pb.Time = s.reportTime().Format(time.RFC1123)

	n := len(s.races)
	for i := 0; i < n && i < model.MaxPlayers; i++ {
		bl := s.blocks[i]
		members := bl.Invite & bl.Pledge // full members: both invited and pledged

		pb.Members[i] = 0
		pb.SectorsOwned[i] = 0
		pb.Money[i] = 0
		pb.Popn[i] = 0
		pb.ShipsOwned[i] = 0
		pb.Resource[i] = 0
		pb.Fuel[i] = 0
		pb.Destruct[i] = 0
		pb.SystemsOwned[i] = bl.SystemsOwned
		pb.VPs[i] = uint16(bl.VPs)

		for j := 0; j < n && j < model.MaxPlayers; j++ {
			if members&(1<<uint(j)) != 0 {
				pb.Members[i]++
				pb.SectorsOwned[i] += s.power[j].SectorsOwned
				pb.Money[i] += s.power[j].Money
				pb.Popn[i] += s.power[j].Popn
				pb.ShipsOwned[i] += s.power[j].ShipsOwned
				pb.Resource[i] += s.power[j].Resource
				pb.Fuel[i] += s.power[j].Fuel
				pb.Destruct[i] += s.power[j].Destruct
			}
		}
	}
}

// fixStability adjusts a star's stability / nova stage at the start of an update.
// Corresponds to fix_stability() in doturn.c.
func (s *State) fixStability(star *model.Star) {
	if star.NovaStage > 0 {
		if star.NovaStage > 14 {
			// Nova is over.
			star.Stability = 20
			star.NovaStage = 0
			msg := fmt.Sprintf("Notice\n\n  Scientists report that star %s\nis no longer undergoing nova.\n", star.Name)
			for i := range s.races {
				if s.races[i] != nil {
					s.notifyRaceWithInbox(s.races[i].PlayerNum, msg)
				}
			}
		} else {
			star.NovaStage++
		}
	} else if star.Stability > 20 {
		a := s.intRand(-1, 3)
		if int(star.Stability)+a > 100 {
			star.Stability = 100
			star.NovaStage = 1
			msg := fmt.Sprintf("***** BULLETIN! ******\n\n  Scientists report that star %s\nis undergoing nova.\n", star.Name)
			for i := range s.races {
				if s.races[i] != nil {
					s.notifyRaceWithInbox(s.races[i].PlayerNum, msg)
				}
			}
		} else {
			newStab := int(star.Stability) + a
			if newStab < 0 {
				newStab = 0
			}
			star.Stability = uint8(newStab)
		}
	} else {
		a := s.intRand(-1, 1)
		newStab := int(star.Stability) + a
		if newStab < 0 {
			newStab = 0
		}
		star.Stability = uint8(newStab)
	}
}

// apAdd computes how many APs to add for a player in a star system.
// Corresponds to APadd() in doturn.c.
// sh = number of ships, popn = population, r = race.
func (s *State) apAdd(sh, popn int, r *model.Race) int {
	aps := s.roundRand(float64(sh)/10.0 + 5.0*math.Log10(1.0+float64(popn)))
	if s.governed(r) {
		return aps
	}
	return s.roundRand(float64(aps) / 20.0)
}

// governed implements the planet and Habitat cases in doturn.c. The
// actor requires the actual planet orbit and a live Habitat, so stale
// destination fields and destroyed hosts cannot confer government.
func (s *State) governed(r *model.Race) bool {
	if r == nil || r.GovShip == 0 {
		return false
	}
	gov := s.ships[r.GovShip]
	if gov == nil || !gov.Alive || !gov.Docked {
		return false
	}
	if gov.WhatOrbits == model.LevelPlan && gov.WhatDest == model.LevelPlan {
		return true
	}
	// Gov ship docked on a Habitat that is itself on a planet or star.
	if gov.WhatOrbits == model.LevelShip {
		hab := s.ships[gov.DestShipNo]
		if hab != nil && hab.Alive && hab.Type == model.StypeHabitat &&
			(hab.WhatOrbits == model.LevelPlan || hab.WhatOrbits == model.LevelStar) {
			return true
		}
	}
	return false
}

// makeDiscoveries checks tech thresholds and notifies the race of new
// technology discoveries.  Corresponds to make_discoveries() in doturn.c.
func (s *State) makeDiscoveries(r *model.Race) {
	type discovery struct {
		idx     int
		techReq float64
		name    string
	}
	discoveries := []discovery{
		{model.DiscHyperDrive, model.TechHyperDrive, "HYPERDRIVE"},
		{model.DiscLaser, model.TechLaser, "LASER"},
		{model.DiscCEW, model.TechCEW, "CEW"},
		{model.DiscVN, model.TechVN, "VN"},
		{model.DiscTractorBeam, model.TechTractorBeam, "TRACTOR BEAM"},
		{model.DiscTransporter, model.TechTransporter, "TRANSPORTER"},
		{model.DiscAVPM, model.TechAVPM, "AVPM"},
		{model.DiscCloak, model.TechCloak, "CLOAK"},
		{model.DiscWormhole, model.TechWormhole, "WORMHOLE"},
		{model.DiscCrystal, model.TechCrystal, "CRYSTAL"},
	}
	for _, d := range discoveries {
		if !r.HasDiscovery(d.idx) && r.Tech >= d.techReq {
			r.Discoveries[d.idx] = 1
			s.notifyRaceWithInbox(r.PlayerNum,
				fmt.Sprintf("You have discovered %s technology.\n", d.name))
		}
	}
}

// handleVictory checks victory conditions and notifies all races if the game
// is over.  Corresponds to handle_victory() in doturn.c.
func (s *State) handleVictory(planetCount, victoryPercent, victoryUpdates int) {
	if !s.cfg.Victory {
		return
	}

	const bigWinner = 1
	const littleWinner = 2

	type winInfo struct {
		category int
		name     string
		num      int
	}
	wins := make([]winInfo, len(s.races))
	gameOver := 0

	for i, r := range s.races {
		if r == nil {
			continue
		}
		threshold := uint16(planetCount) * uint16(victoryPercent) / 100
		if r.ControlledPlanets >= threshold {
			wins[i] = winInfo{littleWinner, r.Name, r.PlayerNum}
		}
		if r.VictoryTurns >= uint16(victoryUpdates) {
			gameOver++
			wins[i] = winInfo{bigWinner, r.Name, r.PlayerNum}
		}
	}

	if gameOver == 0 {
		return
	}

	for _, r := range s.races {
		if r == nil {
			continue
		}
		s.notifyRaceWithInbox(r.PlayerNum, "*** Attention ***\n")
		s.notifyRaceWithInbox(r.PlayerNum, "This game of Galactic Bloodshed is now *over*\n")
		if gameOver == 1 {
			s.notifyRaceWithInbox(r.PlayerNum, "The big winner is\n")
		} else {
			s.notifyRaceWithInbox(r.PlayerNum, "The big winners are\n")
		}
		for _, w := range wins {
			if w.category == bigWinner {
				s.notifyRaceWithInbox(r.PlayerNum, fmt.Sprintf("*** [%2d] %-30.30s ***\n", w.num, w.name))
			}
		}
		s.notifyRaceWithInbox(r.PlayerNum, "Lesser winners:\n")
		for _, w := range wins {
			if w.category == littleWinner {
				s.notifyRaceWithInbox(r.PlayerNum, fmt.Sprintf("+++ [%2d] %-30.30s +++\n", w.num, w.name))
			}
		}
	}
}

// shipAttacksPlanet returns true if a missile ship is aimed at a planet.
// Mirrors attack_planet() in doturn.c.
func (s *State) shipAttacksPlanet(ship *model.Ship) bool {
	return ship.WhatDest == model.LevelPlan
}

// outputGroundAttacks posts news entries for all inter-race ground assaults
// accumulated since the last turn, then clears the counters.
// Mirrors output_ground_attacks() in doturn.c.
func (s *State) outputGroundAttacks() {
	for star, system := range s.stars {
		if system == nil {
			continue
		}
		for i, attacker := range s.races {
			if attacker == nil {
				continue
			}
			for j, defender := range s.races {
				if defender == nil {
					continue
				}
				n := s.groundAssaults[i][j][star]
				if n == 0 {
					continue
				}
				msg := fmt.Sprintf("%s: %s [%d] assaults %s [%d] %d time(s).\n",
					system.Name, attacker.Name, i+1, defender.Name, j+1, n)
				s.post(model.NewsCombat, msg)
				s.groundAssaults[i][j][star] = 0
			}
		}
	}
}
