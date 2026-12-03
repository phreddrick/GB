package game

import (
	"fmt"
	"math"
	"math/bits"
	"slices"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func (s *State) settleMarket() error {
	market, err := s.store.ReadMarket()
	if err != nil {
		return fmt.Errorf("read commodity market: %w", err)
	}
	plan := &db.MarketSettlement{Before: market}
	for _, lot := range slices.Backward(market.Lots) {
		s.Progress()
		change := db.MarketChange{Number: lot.Number}
		if lot.Owner != 0 {
			if s.raceByNum(int(lot.Owner)) == nil || s.marketPlanet(lot.StarFrom, lot.PlanetFrom) == nil {
				return fmt.Errorf("market lot %d has no seller or source planet", lot.Number)
			}
			if !lot.Deliver {
				lot.Deliver = true
				change.Next = &lot
			} else {
				sold, err := s.deliverMarketLot(lot)
				if err != nil {
					return fmt.Errorf("market lot %d: %w", lot.Number, err)
				}
				if !sold {
					if lot.Bidder == 0 && lot.BidderGov == 0 && lot.Bid == 0 {
						continue
					}
					lot.Bidder, lot.BidderGov, lot.Bid = 0, 0, 0
					change.Next = &lot
				}
			}
		}
		plan.Changes = append(plan.Changes, change)
	}
	s.effects.market = plan
	return nil
}

func (s *State) marketPlanet(star, planet uint8) *model.Planet {
	if int(star) >= len(s.stars) || s.stars[star] == nil || planet >= model.MaxPlanets || planet >= s.stars[star].NumPlanets {
		return nil
	}
	p := s.planets[star][planet]
	if p != nil && (p.StarNum != star || p.PlanetNum != planet) {
		return nil
	}
	return p
}

func (s *State) deliverMarketLot(lot model.Commodity) (bool, error) {
	buyer := s.raceByNum(int(lot.Bidder))
	planet := s.marketPlanet(lot.StarTo, lot.PlanetTo)
	// A vanished buyer or destination voids the bid, not the escrow.
	if buyer == nil || lot.BidderGov > model.MaxGovernors || planet == nil {
		return false, nil
	}
	buy := &buyer.Governor[lot.BidderGov]
	if buy.Money < lot.Bid {
		return false, nil
	}
	stock := planet.Info[lot.Bidder-1].CommodityStock(lot.Type)
	if *stock > math.MaxUint16-lot.Amount {
		// Leave the lot for a future bid to a destination with room.
		return false, nil
	}

	seller := s.raceByNum(int(lot.Owner))
	sell := &seller.Governor[lot.Governor]
	freight, err := s.shippingCost(int(lot.StarTo), int(lot.StarFrom), lot.Bid)
	if err != nil {
		return false, err
	}
	// Debit and credit the bid before charging freight, as in C. The
	// order matters when buyer and seller are the same governor.
	buy.Money -= lot.Bid
	if err := addMarketAmount(&sell.Money, lot.Bid); err != nil {
		return false, err
	}
	if err := addMarketAmount(&buy.CostMarket, lot.Bid, freight); err != nil {
		return false, err
	}
	if err := addMarketAmount(&sell.ProfitMarket, lot.Bid); err != nil {
		return false, err
	}
	if err := chargeMaintenance(buyer, int(lot.BidderGov), freight); err != nil {
		return false, err
	}
	*stock += lot.Amount
	to := s.stars[lot.StarTo]
	item := model.CommodityName(lot.Type)
	s.marketTelegram(int(lot.Bidder), int(lot.BidderGov),
		fmt.Sprintf("Lot %d purchased from %s [%d] at a cost of %d.\n   %d %s arrived at /%s/%s\n",
			lot.Number, seller.Name, lot.Owner, lot.Bid, lot.Amount, item, to.Name, to.PlanetNames[lot.PlanetTo]))
	s.marketTelegram(int(lot.Owner), int(lot.Governor),
		fmt.Sprintf("Lot %d (%d %s) sold to %s [%d] at a cost of %d.\n",
			lot.Number, lot.Amount, item, buyer.Name, lot.Bidder, lot.Bid))
	return true, nil
}

func (s *State) marketTelegram(player, governor int, msg string) {
	// The receipt is durable even for a connected governor. Live notices
	// are best effort and go out through the existing postcommit queue.
	s.effects.telegrams = append(s.effects.telegrams, db.TelegramEntry{Player: player, Governor: governor, Text: s.timestampedMsg(msg)})
	if s.governorOnline(player, governor) {
		s.notify(player, governor, msg)
	} else if governor != 0 && s.governorOnline(player, 0) {
		s.notify(player, 0, msg)
	}
}

func addMarketAmount(target *uint64, amounts ...uint64) error {
	sum := *target
	for _, amount := range amounts {
		var carry uint64
		sum, carry = bits.Add64(sum, amount, 0)
		if carry != 0 {
			return fmt.Errorf("market or maintenance amount overflow")
		}
	}
	*target = sum
	return nil
}

func chargeMaintenance(race *model.Race, governor int, amount uint64) error {
	account := &race.Governor[governor]
	if account.Money >= amount {
		account.Money -= amount
		return nil
	}
	deficit := (amount - account.Money) / 10
	if deficit > math.MaxInt64 {
		return fmt.Errorf("unrepresentable maintenance deficit for race %d", race.PlayerNum)
	}
	penalty := int64(deficit)
	if race.Morale < math.MinInt64+penalty {
		return fmt.Errorf("maintenance morale underflow for race %d", race.PlayerNum)
	}
	race.Morale -= penalty
	account.Money = 0
	return nil
}

// Alive, maintenance-eligible ships are sampled after ship movement and
// before the late weapons passes. Troops count even on an uncrewed ship.
func (s *State) accrueShipMaintenance(shipIDs []uint32) error {
	for _, id := range shipIDs {
		ship := s.ships[id]
		if ship == nil || !ship.Alive || model.Shipdata[ship.Type][model.AbilMaintain] == 0 {
			continue
		}
		race := s.raceByNum(int(ship.Owner))
		if race == nil || ship.Governor > model.MaxGovernors {
			return fmt.Errorf("invalid maintenance account for ship %d", ship.Number)
		}
		build := uint64(0)
		if ship.Popn != 0 {
			build = uint64(ship.BuildCost)
		}
		if err := s.addMaintenance(&race.Governor[ship.Governor], build, ship.Troops); err != nil {
			return err
		}
	}
	return nil
}

// Sector and ship troop charges use the same configurable rate. Reject
// unrepresentable charges before a balance or accumulated cost wraps.
func (s *State) addMaintenance(account *model.Governor, build uint64, troops uint16) error {
	if s.cfg.UpdateTroopCost < 0 {
		return fmt.Errorf("negative troop maintenance rate")
	}
	high, troopCost := bits.Mul64(uint64(s.cfg.UpdateTroopCost), uint64(troops))
	if high != 0 {
		return fmt.Errorf("troop maintenance charge overflow")
	}
	return addMarketAmount(&account.Maintain, build, troopCost)
}
