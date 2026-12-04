package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/model"
	bolt "go.etcd.io/bbolt"
)

const wreckNumber uint32 = 7

func stageWreck(t *testing.T, s *Store, c *WorldCommit) {
	t.Helper()
	dead := &model.Ship{Number: wreckNumber, Owner: 1}
	if err := s.PutShip(dead); err != nil {
		t.Fatal(err)
	}
	_, preimages, revision, err := s.TurnShips()
	if err != nil {
		t.Fatal(err)
	}
	c.Ships[wreckNumber] = dead
	c.ShipReadRevision = revision
	c.ShipRetirements = []ShipRetirement{{Number: wreckNumber, Preimage: preimages[wreckNumber]}}
}

func TestCR16RetirementPinsAllShipIdentityFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		pin  func(*WorldCommit)
	}{
		{"universe head", func(c *WorldCommit) { c.StarData.Ships = wreckNumber }},
		{"star head", func(c *WorldCommit) { c.Stars[0].Ships = wreckNumber }},
		{"planet head", func(c *WorldCommit) { c.Planets[0][0].Ships = wreckNumber }},
		{"nested head", func(c *WorldCommit) { c.Ships[1].Ships = wreckNumber }},
		{"next link", func(c *WorldCommit) { c.Ships[1].NextShip = wreckNumber }},
		{"reciprocal or held destination", func(c *WorldCommit) {
			c.Ships[1].Docked = true
			c.Ships[1].WhatDest = model.LevelShip
			c.Ships[1].DestShipNo = wreckNumber
		}},
		{"dormant destination", func(c *WorldCommit) { c.Ships[1].DestShipNo = wreckNumber }},
		{"inactive protect", func(c *WorldCommit) { c.Ships[1].Protect.Ship = uint16(wreckNumber) }},
		{"target", func(c *WorldCommit) { c.Ships[1].Target = uint16(wreckNumber) }},
		{"mirror", func(c *WorldCommit) {
			c.Ships[1].Special.AimedAt = &model.AimedAtSpecial{ShipNo: uint16(wreckNumber)}
		}},
		{"transporter", func(c *WorldCommit) {
			c.Ships[1].Special.Transport = &model.TransportSpecial{Target: uint16(wreckNumber)}
		}},
		{"government", func(c *WorldCommit) { c.Races[0].GovShip = wreckNumber }},
		{"actor-only", func(c *WorldCommit) { c.LiveShipPins = map[uint32]bool{wreckNumber: true} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, c := fixtureStore(t)
			stageWreck(t, s, c)
			tc.pin(c)
			if _, err := s.CommitWorld(c); err != nil {
				t.Fatal(err)
			}
			saved, err := s.GetShip(wreckNumber)
			if err != nil || saved == nil || saved.Alive {
				t.Fatalf("referenced wreck must survive, saved=%+v err=%v", saved, err)
			}
			if free, err := s.FreeShipNums(); err != nil || slices.Contains(free, wreckNumber) {
				t.Fatalf("reference must pin allocator, free=%v err=%v", free, err)
			}
		})
	}
}

func TestCR16RetirementPinsHistoricalPlacement(t *testing.T) {
	s, _, c := fixtureStore(t)
	p := PlacementRecord{
		SchemaVersion: 1, RequestID: "history", CallerID: "operator", Player: 1,
		RequestHash: strings.Repeat("a", 64), ProposalHash: strings.Repeat("b", 64),
		Width: 1, Height: 1, GovernmentShip: wreckNumber, CreatedAt: time.Now().UTC(),
	}
	p.RecordHash = p.checksum()
	encoded, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutMeta([]byte(placementPrefix+p.RequestID), encoded); err != nil {
		t.Fatal(err)
	}
	stageWreck(t, s, c)
	if _, err := s.CommitWorld(c); err != nil {
		t.Fatal(err)
	}
	if ship, err := s.GetShip(wreckNumber); err != nil || ship == nil || len(c.RetiredShips) != 0 {
		t.Fatalf("historical enrollment identity must survive, ship=%+v retired=%v err=%v", ship, c.RetiredShips, err)
	}
}

func TestCR16PinnedHeadDoesNotBlockAllocation(t *testing.T) {
	for _, mode := range []string{"durable", "actor-only"} {
		t.Run(mode, func(t *testing.T) {
			s, _, c := fixtureStore(t)
			stageWreck(t, s, c)
			if _, err := s.CommitWorld(c); err != nil || !slices.Equal(c.RetiredShips, []uint32{wreckNumber}) {
				t.Fatalf("could not establish reclaimed free slot: %v %v", c.RetiredShips, err)
			}

			var pinned ShipPins
			witness := c.Ships[1]
			if mode == "durable" {
				witness.Protect.Ship = uint16(wreckNumber)
				if err := s.PutShip(witness); err != nil {
					t.Fatal(err)
				}
			} else {
				pinned = func(n uint32) bool { return n == wreckNumber }
			}
			factory, err := s.PlanetFactoryCandidateWithPins(pinned)
			if err != nil || factory.Number != 8 || factory.FreeKey != 0 {
				t.Fatalf("construction did not find safe fresh number: %+v %v", factory, err)
			}
			enrollment, err := s.EnrollmentShipCandidateWithPins(pinned)
			if err != nil || enrollment.Number != 8 || enrollment.FreeKey != 0 {
				t.Fatalf("enrollment did not find safe fresh number: %+v %v", enrollment, err)
			}
			if id, err := s.AllocShipNum(); err != nil || id != 8 {
				t.Fatalf("ordinary allocator did not find safe fresh number: %d %v", id, err)
			}
			if free, err := s.FreeShipNums(); err != nil || !slices.Equal(free, []uint32{wreckNumber}) {
				t.Fatalf("pinned entry was consumed: %v %v", free, err)
			}

			witness.Protect.Ship = 0
			if err := s.PutShip(witness); err != nil {
				t.Fatal(err)
			}
			factory, err = s.PlanetFactoryCandidate()
			if err != nil || factory.Number != wreckNumber || factory.FreeKey == 0 {
				t.Fatalf("cleared reference did not restore reuse: %+v %v", factory, err)
			}
			enrollment, err = s.EnrollmentShipCandidate()
			if err != nil || enrollment.Number != wreckNumber || enrollment.FreeKey == 0 {
				t.Fatalf("cleared reference did not restore enrollment reuse: %+v %v", enrollment, err)
			}
		})
	}
}

func TestCR16RetirementRejectsLateReferenceWriter(t *testing.T) {
	s, _, c := fixtureStore(t)
	if err := s.PutShip(c.Ships[1]); err != nil {
		t.Fatal(err)
	}
	stageWreck(t, s, c)
	late := *c.Ships[1]
	late.Protect.Ship = uint16(wreckNumber)
	if err := s.PutShip(&late); err != nil {
		t.Fatal(err)
	}
	before, err := s.WorldDigest()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitWorld(c); !errors.Is(err, ErrInvalidCommit) || !strings.Contains(err.Error(), "retirement graph") {
		t.Fatalf("late reference must abort the commit: %v", err)
	}
	if after, err := s.WorldDigest(); err != nil || after != before {
		t.Fatal("retirement failure changed durable world, references or allocator")
	}
}

func TestCR16TurnRejectsLateAllocatorReferenceEvenWithoutRetirement(t *testing.T) {
	s, _, c := fixtureStore(t)
	stageWreck(t, s, c)
	if _, err := s.CommitWorld(c); err != nil {
		t.Fatal(err)
	}
	c.ShipRetirements = nil
	pool, err := s.TurnShipAllocator()
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := pool.Next(nil)
	if err != nil || ticket.Number != wreckNumber || !ticket.Reclaimed {
		t.Fatalf("fixture must reserve a reclaimed ID: %+v %v", ticket, err)
	}
	c.ShipAllocations = []TurnShipReservation{{Ticket: ticket}}
	c.Ships[wreckNumber] = &model.Ship{Number: wreckNumber, Alive: true}

	late := *c.Ships[1]
	late.Protect.Ship = uint16(wreckNumber)
	if err := s.PutShip(&late); err != nil {
		t.Fatal(err)
	}
	before, err := s.WorldDigest()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitWorld(c); !errors.Is(err, ErrFreeListMismatch) {
		t.Fatalf("late allocation reference must abort the world transaction: %v", err)
	}
	if after, err := s.WorldDigest(); err != nil || after != before {
		t.Fatal("reservation failure modified the durable world or free list")
	}
}

func TestCR16RetirementRejectsWrongFingerprintInCurrentRevision(t *testing.T) {
	s, _, c := fixtureStore(t)
	stageWreck(t, s, c)
	c.ShipRetirements[0].Preimage[0] ^= 0x80
	before, err := s.WorldDigest()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommitWorld(c); !errors.Is(err, ErrInvalidCommit) || !strings.Contains(err.Error(), "invalid retirement or changed ship") {
		t.Fatalf("bad retirement fingerprint with current revision must abort: %v", err)
	}
	if after, err := s.WorldDigest(); err != nil || after != before {
		t.Fatal("wrong fingerprint changed durable state")
	}
}

func TestCR16UnlistedReclaimDoesNotBecomeFresh(t *testing.T) {
	s, _, c := fixtureStore(t)
	stageWreck(t, s, c)
	if _, err := s.CommitWorld(c); err != nil {
		t.Fatal(err)
	}
	// Simulate an older tool removing the free entry while retaining the
	// reclamation marker. Ordinary appends must never cross that identity.
	if err := s.db.Update(func(tx *bolt.Tx) error { return popFreeNumsTx(tx.Bucket(BucketShipFree), []uint32{wreckNumber}) }); err != nil {
		t.Fatal(err)
	}
	if n, err := s.AllocShipNum(); err != nil || n != wreckNumber+1 {
		t.Fatalf("unlisted reclaim was not excluded: %d %v", n, err)
	}
}

func TestCR16MalformedReclaimedMarkerFailsClosed(t *testing.T) {
	s, _, c := fixtureStore(t)
	stageWreck(t, s, c)
	if _, err := s.CommitWorld(c); err != nil {
		t.Fatal(err)
	}
	if err := s.PutMeta(reclaimedShipKey(wreckNumber), []byte{2}); err != nil {
		t.Fatal(err)
	}
	before, err := s.WorldDigest()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AllocShipNum(); !errors.Is(err, ErrInvalidCommit) {
		t.Fatalf("ordinary accepted corrupt marker: %v", err)
	}
	if _, err := s.TurnShipAllocator(); !errors.Is(err, ErrInvalidCommit) {
		t.Fatalf("turn accepted corrupt marker: %v", err)
	}
	var ce *CommandError
	if _, err := s.PlanetFactoryCandidate(); !errors.As(err, &ce) || ce.Code != CommandCorrupt {
		t.Fatalf("checked construction accepted corrupt marker: %v", err)
	}
	var ee *EnrollmentError
	if _, err := s.EnrollmentShipCandidate(); !errors.As(err, &ee) || ee.Code != EnrollmentCorrupt {
		t.Fatalf("enrollment accepted corrupt marker: %v", err)
	}
	if after, err := s.WorldDigest(); err != nil || after != before {
		t.Fatal("a corruption refusal changed the world")
	}
}

func TestCR16WorldRejectsUnreservedReclaimedRow(t *testing.T) {
	for _, key := range []uint32{wreckNumber, 8} {
		t.Run(fmt.Sprint(key), func(t *testing.T) {
			s, _, c := fixtureStore(t)
			stageWreck(t, s, c)
			if _, err := s.CommitWorld(c); err != nil {
				t.Fatal(err)
			}
			delete(c.Ships, wreckNumber)
			c.ShipRetirements = nil
			c.Ships[key] = &model.Ship{Number: wreckNumber, Alive: true}
			before, err := s.WorldDigest()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.CommitWorld(c); !errors.Is(err, ErrInvalidCommit) {
				t.Fatalf("world commit accepted an unreserved reclaimed row: %v", err)
			}
			if after, err := s.WorldDigest(); err != nil || after != before {
				t.Fatal("unreserved replacement changed durable state")
			}
		})
	}
}
