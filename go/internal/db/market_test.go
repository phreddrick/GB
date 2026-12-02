package db

import (
	"slices"
	"strings"
	"testing"

	"github.com/phreddrick/GB/go/internal/model"
	bolt "go.etcd.io/bbolt"
)

func TestCR14MarketPreimagesAndFence(t *testing.T) {
	for _, late := range []string{"lot", "new lot", "free list", "fence"} {
		t.Run(late, func(t *testing.T) {
			s, _, c := fixtureStore(t)
			lot := model.Commodity{Number: 1, Owner: 1, Amount: 10, Deliver: true, Bidder: 1, Bid: 100}
			checkMarketError(t, s.PutCommod(&lot))
			before, err := s.ReadMarket()
			checkMarketError(t, err)
			c.Market = &MarketSettlement{Before: before, Changes: []MarketChange{{Number: 1}}}
			c.Races[0].Motto = "both world and auction must roll back"
			switch late {
			case "lot":
				lot.Bid = 120
				checkMarketError(t, s.PutCommod(&lot))
			case "new lot":
				lot.Number = 2
				checkMarketError(t, s.PutCommod(&lot))
			case "free list":
				checkMarketError(t, s.DeleteCommod(17))
			case "fence":
				s.SetWriteFence(true)
				if _, err := s.CommitMarketBid(&lot, &lot); err == nil ||
					s.FencedWrites() != 1 || s.LastFencedWrite() != "CommitMarketBid" {
					t.Fatalf("ordinary market bid bypassed fence: %v", err)
				}
				if _, _, err := s.CommitMarketListing(lot, c.Stars[0], c.Planets[0][0], 0, "Testers", c.WallTime); err == nil ||
					s.FencedWrites() != 2 || s.LastFencedWrite() != "CommitMarketListing" {
					t.Fatalf("ordinary market listing bypassed fence: %v", err)
				}
			}
			durable, err := s.WorldDigest()
			checkMarketError(t, err)
			_, err = s.CommitWorld(c)
			if late != "fence" {
				if err == nil || !strings.Contains(err.Error(), "lots or free list changed") {
					t.Fatalf("wrong late market outcome: %v", err)
				}
				after, err := s.WorldDigest()
				checkMarketError(t, err)
				if after != durable {
					t.Fatal("failed market check partially committed world records")
				}
				return
			}
			checkMarketError(t, err)
			saved, err := s.GetCommod(1)
			checkMarketError(t, err)
			free, err := s.FreeCommodNums()
			checkMarketError(t, err)
			if saved != nil || !slices.Equal(free, []uint32{1}) {
				t.Fatalf("world commit did not recycle lot while fenced: saved=%+v free=%v", saved, free)
			}
		})
	}
}

func TestCR14MarketTombstonesAndMalformedRecords(t *testing.T) {
	t.Run("legacy tombstones", func(t *testing.T) {
		s, _, c := fixtureStore(t)
		checkMarketError(t, s.DeleteCommod(2))
		for _, n := range []uint32{2, 3} {
			checkMarketError(t, s.PutCommod(&model.Commodity{Number: n, Deliver: true}))
		}
		before, err := s.ReadMarket()
		checkMarketError(t, err)
		c.Market = &MarketSettlement{Before: before, Changes: []MarketChange{{Number: 3}, {Number: 2}}}
		_, err = s.CommitWorld(c)
		checkMarketError(t, err)
		after, err := s.ReadMarket()
		checkMarketError(t, err)
		if len(after.Lots) != 0 || !slices.Equal(after.free, []uint32{3, 2}) {
			t.Fatalf("tombstones incorrectly recycled: %+v", after)
		}
	})
	for _, name := range []string{"null", "omitted owner", "mismatched number", "ambiguous owner", "live ID is free", "duplicate free ID", "short free value"} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := fixtureStore(t)
			err := s.db.Update(func(tx *bolt.Tx) error {
				lots, free := tx.Bucket(BucketCommodities), tx.Bucket(BucketCommodFree)
				switch name {
				case "null":
					return lots.Put(CommodKey(1), []byte("null"))
				case "omitted owner":
					return lots.Put(CommodKey(1), []byte(`{"number":1,"governor":0,"type":0,"amount":10,"deliver":false,"bid":0,"bidder":0,"bidder_gov":0,"star_from":0,"planet_from":0,"star_to":0,"planet_to":0}`))
				case "mismatched number":
					return lots.Put(CommodKey(1), []byte(`{"number":2,"owner":1,"governor":0,"type":0,"amount":10,"deliver":false,"bid":0,"bidder":0,"bidder_gov":0,"star_from":0,"planet_from":0,"star_to":0,"planet_to":0}`))
				case "ambiguous owner":
					return lots.Put(CommodKey(1), []byte(`{"number":1,"owner":1,"owner":0,"governor":0,"type":0,"amount":10,"deliver":false,"bid":0,"bidder":0,"bidder_gov":0,"star_from":0,"planet_from":0,"star_to":0,"planet_to":0}`))
				case "live ID is free":
					if err := lots.Put(CommodKey(1), []byte(`{"number":1,"owner":1,"governor":0,"type":0,"amount":10,"deliver":false,"bid":0,"bidder":0,"bidder_gov":0,"star_from":0,"planet_from":0,"star_to":0,"planet_to":0}`)); err != nil {
						return err
					}
					return appendFreeNum(free, 1)
				case "short free value":
					if err := free.SetSequence(1); err != nil {
						return err
					}
					return free.Put(enrollmentFreeKey(1), []byte{1})
				default:
					if err := appendFreeNum(free, 1); err != nil {
						return err
					}
					return appendFreeNum(free, 1)
				}
			})
			checkMarketError(t, err)
			if _, err := s.ReadMarket(); err == nil {
				t.Fatal("malformed market accepted")
			}
		})
	}
}

func checkMarketError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestCR14FreshListingAndExhaustedIDs(t *testing.T) {
	for _, name := range []string{"empty market", "append above live lot", "exhausted"} {
		t.Run(name, func(t *testing.T) {
			s, _, c := fixtureStore(t)
			star, planet := c.Stars[0], c.Planets[0][0]
			star.AP[0], planet.Info[0].Fuel = 8, 17
			checkMarketError(t, s.PutStar(star))
			checkMarketError(t, s.PutPlanet(planet))
			var highest uint32
			if name == "append above live lot" {
				highest = 99
			}
			if name == "exhausted" {
				highest = ^uint32(0)
			}
			if highest != 0 {
				checkMarketError(t, s.PutCommod(&model.Commodity{Number: highest, Owner: 1, Amount: 1}))
			}
			before, err := s.WorldDigest()
			checkMarketError(t, err)
			input := model.Commodity{Owner: 1, Amount: 12, Type: model.CommodFuel}
			number, outcome, err := s.CommitMarketListing(input, star, planet, 8, "Seller", c.WallTime)
			if name == "exhausted" {
				after, readErr := s.WorldDigest()
				checkMarketError(t, readErr)
				if err == nil || outcome != CommandNotCommitted || after != before {
					t.Fatalf("allocator exhaustion wrote state: %d %s %v", number, outcome, err)
				}
				return
			}
			if err != nil || outcome != CommandCommitted || number != highest+1 {
				t.Fatalf("fresh lot number or outcome: %d %s %v", number, outcome, err)
			}
			if highest != 0 {
				other, err := s.GetCommod(highest)
				checkMarketError(t, err)
				if other == nil || other.Amount != 1 {
					t.Fatalf("existing lot overwritten: %+v", other)
				}
			}
			actual, err := s.GetCommod(number)
			checkMarketError(t, err)
			input.Number = number
			if actual == nil || *actual != input {
				t.Fatalf("fresh lot not durable: %+v", actual)
			}
		})
	}
}
