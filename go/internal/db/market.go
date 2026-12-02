package db

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/phreddrick/GB/go/internal/model"
	bolt "go.etcd.io/bbolt"
)

// MarketSnapshot is the ordered lot and allocator state observed in one read
// transaction. Lots are in numeric order, free numbers are in pop order.
type MarketSnapshot struct {
	Lots         []model.Commodity
	free         []uint32
	freeSequence uint64
}

// MarketChange advances or clears a bid on a lot, or removes a sold lot
// or legacy owner-zero tombstone when Next is nil.
type MarketChange struct {
	Number uint32
	Next   *model.Commodity
}

type marketListing struct {
	before       MarketSnapshot
	announcement string
}

type MarketSettlement struct {
	Before  MarketSnapshot
	Changes []MarketChange
}

var commodityFields = requiredFields{required: []string{
	"number", "owner", "governor", "type", "amount", "deliver", "bid", "bidder",
	"bidder_gov", "star_from", "planet_from", "star_to", "planet_to",
}}

func decodeCommodity(key, raw []byte) (model.Commodity, error) {
	var lot model.Commodity
	if len(key) != 4 {
		return lot, fmt.Errorf("invalid commodity key length %d", len(key))
	}
	n := binary.BigEndian.Uint32(key)
	if err := strictDecode(raw, commodityFields, &lot); err != nil {
		return lot, fmt.Errorf("commodity lot %d: %w", n, err)
	}
	if err := uniqueCommodityFields(raw); err != nil {
		return lot, fmt.Errorf("commodity lot %d: %w", n, err)
	}
	if n == 0 || lot.Number != n {
		return lot, fmt.Errorf("commodity lot %d has record number %d", n, lot.Number)
	}
	if lot.Owner != 0 && (lot.Owner > model.MaxPlayers || lot.Governor > model.MaxGovernors ||
		lot.Type > model.CommodCrystal || lot.Amount == 0) {
		return lot, fmt.Errorf("commodity lot %d has invalid seller or stock", n)
	}
	return lot, nil
}

// strictDecode validates the record and field types. Check field uniqueness
// too so a duplicated owner cannot turn active escrow into a tombstone.
func uniqueCommodityFields(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return err
	}
	seen := make(map[json.Token]bool, len(commodityFields.required))
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return err
		}
		if seen[name] {
			return fmt.Errorf("duplicate field %q", name)
		}
		seen[name] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ReadMarket() (MarketSnapshot, error) {
	var market MarketSnapshot
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		market, err = marketSnapshotTx(tx)
		return err
	})
	return market, err
}

func marketSnapshotTx(tx *bolt.Tx) (MarketSnapshot, error) {
	var market MarketSnapshot
	lots, free := tx.Bucket(BucketCommodities), tx.Bucket(BucketCommodFree)
	if lots == nil || free == nil {
		return market, fmt.Errorf("market buckets missing")
	}
	market.freeSequence = free.Sequence()
	var available map[uint32]bool
	cur := free.Cursor()
	for k, v := cur.Last(); k != nil; k, v = cur.Prev() {
		if len(k) != 8 || len(v) != 4 || binary.BigEndian.Uint64(k) == 0 || binary.BigEndian.Uint64(k) > market.freeSequence {
			return market, fmt.Errorf("malformed commodity free list")
		}
		n := binary.BigEndian.Uint32(v)
		if n == 0 || available[n] {
			return market, fmt.Errorf("invalid or repeated free lot number %d", n)
		}
		if available == nil {
			available = make(map[uint32]bool)
		}
		available[n] = true
		market.free = append(market.free, n)
	}
	err := lots.ForEach(func(k, v []byte) error {
		lot, err := decodeCommodity(k, v)
		if err != nil {
			return err
		}
		// Some old stores can have an owner-zero row for a number already
		// on the free list. No live lot can share a free number.
		if available[lot.Number] && lot.Owner != 0 {
			return fmt.Errorf("live commodity lot %d is in the free list", lot.Number)
		}
		market.Lots = append(market.Lots, lot)
		return nil
	})
	return market, err
}

func sameMarket(a, b MarketSnapshot) bool {
	return a.freeSequence == b.freeSequence && slices.Equal(a.free, b.free) && slices.Equal(a.Lots, b.Lots)
}

func applyMarketSettlement(tx *bolt.Tx, plan *MarketSettlement, allocated []uint32) error {
	got, err := marketSnapshotTx(tx)
	if err != nil {
		return err
	}
	if !sameMarket(got, plan.Before) {
		return fmt.Errorf("commodity lots or free list changed before turn commit")
	}

	// The game supplies distinct changes in descending lot order. Keep
	// that order when appending recycled IDs to the LIFO list.
	lots, free := tx.Bucket(BucketCommodities), tx.Bucket(BucketCommodFree)
	if err := popFreeNumsTx(free, allocated); err != nil {
		return err
	}
	index := len(got.Lots) - 1
	for _, change := range plan.Changes {
		for index >= 0 && got.Lots[index].Number > change.Number {
			index--
		}
		if index < 0 || got.Lots[index].Number != change.Number {
			return fmt.Errorf("invalid or out-of-order market change for lot %d", change.Number)
		}
		before := got.Lots[index]
		index--
		key := CommodKey(before.Number)
		next := change.Next
		switch {
		case next == nil && (before.Owner == 0 || before.Deliver && before.Bidder != 0):
			if err := lots.Delete(key); err != nil {
				return err
			}
			if !slices.Contains(got.free, before.Number) {
				if free.Sequence() == math.MaxUint64 {
					return fmt.Errorf("commodity free list sequence exhausted")
				}
				if err := appendFreeNum(free, before.Number); err != nil {
					return err
				}
			}
		case next != nil && before.Owner != 0:
			if before.Deliver {
				before.Bidder, before.BidderGov, before.Bid = 0, 0, 0
			} else {
				before.Deliver = true
			}
			if *next != before {
				return fmt.Errorf("invalid market transition for lot %d", change.Number)
			}
			data, err := json.Marshal(next)
			if err != nil {
				return err
			}
			if err := lots.Put(key, data); err != nil {
				return err
			}
		default:
			return fmt.Errorf("invalid market disposition for lot %d", change.Number)
		}
	}
	return nil
}

// CommitMarketListing puts newly escrowed stock, its star AP debit and the
// allocated lot in one checked command transaction. Only the source stock and
// AP change. The actor installs those values after a confirmed commit.
func (s *Store) CommitMarketListing(lot model.Commodity, star *model.Star, planet *model.Planet, ap uint8, sellerName string, listedAt time.Time) (uint32, CommandOutcome, error) {
	var number uint32
	outcome, err := s.commitShipRecords("CommitMarketListing", "market-listing", nil, func() (preparedFactoryBuild, error) {
		var out preparedFactoryBuild
		if lot.Number != 0 || lot.Deliver || lot.Bidder != 0 || lot.BidderGov != 0 ||
			lot.Bid != 0 || lot.Amount == 0 || lot.Type > model.CommodCrystal ||
			lot.Owner < 1 || lot.Owner > model.MaxPlayers || lot.Governor > model.MaxGovernors ||
			star == nil || planet == nil || star.Number != lot.StarFrom || planet.StarNum != lot.StarFrom ||
			planet.PlanetNum != lot.PlanetFrom || planet.PlanetNum >= star.NumPlanets {
			return out, commandError(CommandInvalid)
		}
		player := lot.Owner - 1
		if star.AP[player] < ap || (lot.Governor != 0 && star.Governor[player] != lot.Governor) ||
			(planet.SlavedTo != 0 && planet.SlavedTo != lot.Owner) {
			return out, commandError(CommandStale)
		}
		nextPlanet := *planet
		stock := nextPlanet.Info[player].CommodityStock(lot.Type)
		if *stock < lot.Amount {
			return out, commandError(CommandStale)
		}
		*stock -= lot.Amount
		nextStar := *star
		nextStar.AP[player] -= ap

		market, err := s.ReadMarket()
		if err != nil {
			return out, commandError(CommandCorrupt)
		}
		var before any
		switch {
		case len(market.free) > 0:
			number = market.free[0]
			i, ok := slices.BinarySearchFunc(market.Lots, number, func(row model.Commodity, n uint32) int {
				return cmp.Compare(row.Number, n)
			})
			if ok {
				before = market.Lots[i] // validated legacy tombstone
			}
		case len(market.Lots) == 0:
			number = 1
		default:
			last := market.Lots[len(market.Lots)-1].Number
			if last == math.MaxUint32 {
				return out, commandError(CommandInvalid)
			}
			number = last + 1
		}
		lot.Number = number
		out.marketListing = &marketListing{
			before: market,
			announcement: fmt.Sprintf("%2d/%2d %s %s", listedAt.Month(), listedAt.Day(),
				listedAt.Format("15:04:05"), lot.ListingAnnouncement(sellerName)),
		}
		if err := out.add(BucketCommodities, CommodKey(number), before, &lot, true); err != nil {
			return out, err
		}
		if err := out.add(BucketPlanets, PlanetKey(planet.StarNum, planet.PlanetNum), planet, &nextPlanet, true); err != nil {
			return out, err
		}
		err = out.add(BucketStars, StarKey(star.Number), star, &nextStar, ap != 0)
		return out, err
	})
	return number, outcome, err
}

// CommitMarketBid changes only the bidder, price and destination of a
// still-listed lot. The preimage prevents a bid from reviving a recycled lot.
func (s *Store) CommitMarketBid(before, after *model.Commodity) (CommandOutcome, error) {
	return s.commitShipRecords("CommitMarketBid", "market-bid", nil, func() (preparedFactoryBuild, error) {
		var out preparedFactoryBuild
		if before == nil || after == nil || before.Number == 0 || before.Owner == 0 ||
			before.Type > model.CommodCrystal || before.Amount == 0 || after.Bidder == 0 ||
			after.Bidder > model.MaxPlayers || after.BidderGov > model.MaxGovernors {
			return out, commandError(CommandInvalid)
		}
		claimed := *after
		claimed.Bid, claimed.Bidder, claimed.BidderGov = before.Bid, before.Bidder, before.BidderGov
		claimed.StarTo, claimed.PlanetTo = before.StarTo, before.PlanetTo
		if claimed != *before {
			return out, commandError(CommandInvalid)
		}
		err := out.add(BucketCommodities, CommodKey(before.Number), before, after, true)
		return out, err
	})
}
