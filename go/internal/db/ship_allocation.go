package db

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/phreddrick/GB/go/internal/model"
	bolt "go.etcd.io/bbolt"
)

// ShipPins is a read-only test of the actor's state. Callers must serialize
// it with selection, transaction revalidation and installation. It must
// never enter the store, including when called inside a write transaction.
type ShipPins func(uint32) bool

type shipFreeSlot struct {
	number     uint32
	key        uint64
	reclaimed  bool
	referenced bool
	occupied   bool
}

var (
	errShipNumberExhausted = errors.New("ship numbers exhausted")
	errShipSlotOccupied    = errors.New("ship free slot is occupied")
)

// ShipAllocator is an in-memory allocation snapshot. A checked command
// reconstructs it at commit. A turn can hold it across several spawns;
// its allocations remain optimistic until CommitWorld.
type ShipAllocator struct {
	free   []shipFreeSlot // newest first, including pinned entries
	high   uint32
	digest string
}

func (s *Store) TurnShipAllocator() (*ShipAllocator, error) {
	var pool *ShipAllocator
	err := s.db.View(func(tx *bolt.Tx) error {
		var e error
		pool, e = readShipAllocator(tx, true)
		return e
	})
	return pool, err
}

func readShipAllocator(tx *bolt.Tx, includeReferences bool) (*ShipAllocator, error) {
	free, ships, meta := tx.Bucket(BucketShipFree), tx.Bucket(BucketShips), tx.Bucket(BucketMeta)
	if free == nil || ships == nil || meta == nil {
		return nil, ErrInvalidCommit
	}
	// A retired number never becomes a fresh number, even if an old tool
	// removed its free entry. Keep the high water mark across restart.
	high, err := maxReclaimedShip(meta)
	if err != nil {
		return nil, err
	}
	pool := &ShipAllocator{high: high}
	if err := ships.ForEach(func(k, _ []byte) error {
		if len(k) != 4 || binary.BigEndian.Uint32(k) == 0 {
			return fmt.Errorf("%w: malformed ship key", ErrInvalidCommit)
		}
		pool.high = max(pool.high, binary.BigEndian.Uint32(k))
		return nil
	}); err != nil {
		return nil, err
	}

	hash := sha256.New()
	_, _ = hash.Write(enrollmentFreeKey(free.Sequence()))
	byNumber := make(map[uint32]int)
	hasReclaimedFree := false
	if err := free.ForEach(func(k, value []byte) error {
		if len(k) != 8 || len(value) != 4 {
			return fmt.Errorf("%w: malformed ship free list", ErrInvalidCommit)
		}
		seq, number := binary.BigEndian.Uint64(k), binary.BigEndian.Uint32(value)
		if _, dup := byNumber[number]; seq == 0 || seq > free.Sequence() || number == 0 || dup {
			return fmt.Errorf("%w: invalid ship free slot", ErrInvalidCommit)
		}
		reclaimed := isReclaimedShip(tx, number)
		hasReclaimedFree = hasReclaimedFree || reclaimed
		byNumber[number] = len(pool.free)
		pool.free = append(pool.free, shipFreeSlot{
			number: number, key: seq, reclaimed: reclaimed,
			occupied: ships.Get(ShipKey(number)) != nil,
		})
		pool.high = max(pool.high, number)
		_, _ = hash.Write(k)
		_, _ = hash.Write(value)
		return nil
	}); err != nil {
		return nil, err
	}
	if includeReferences && hasReclaimedFree {
		if err := visitShipReferences(tx, func(number uint32) error {
			if i, found := byNumber[number]; found && pool.free[i].reclaimed {
				pool.free[i].referenced = true
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	slices.Reverse(pool.free)
	pool.digest = hex.EncodeToString(hash.Sum(nil))
	return pool, nil
}

// Next reserves one ID in a turn snapshot. Existing ordinary free entries
// retain their historical precedence. Pinned reclaimed entries stay free
// and can be reconsidered on a later allocation.
func (p *ShipAllocator) Next(pinned ShipPins) (FactoryAllocation, error) {
	return p.next(pinned, true)
}

func (p *ShipAllocator) IncludeActorMaximum(number uint32) {
	p.high = max(p.high, number)
}

func (p *ShipAllocator) next(pinned ShipPins, reuseReclaimed bool) (FactoryAllocation, error) {
	for i, slot := range p.free {
		if slot.occupied {
			return FactoryAllocation{}, errShipSlotOccupied
		}
		if slot.reclaimed && (!reuseReclaimed || slot.referenced || pinned != nil && pinned(slot.number)) {
			continue
		}
		p.free = slices.Delete(p.free, i, i+1)
		return FactoryAllocation{Number: slot.number, FreeKey: slot.key, FreeDigest: p.digest, Reclaimed: slot.reclaimed}, nil
	}
	if p.high == math.MaxUint32 {
		return FactoryAllocation{}, errShipNumberExhausted
	}
	p.high++
	return FactoryAllocation{Number: p.high, FreeDigest: p.digest}, nil
}

// TurnShipReservation records only the actor pins encountered by this
// selection. The store reconstructs the choice from the durable state and
// this witness, without consulting gameplay records already changed by the turn.
type TurnShipReservation struct {
	Ticket FactoryAllocation
	Pins   []uint32
}

func validateTurnShipAllocations(tx *bolt.Tx, c *WorldCommit) error {
	if len(c.ShipAllocations) == 0 {
		return verifyNoUnreservedReclaims(tx, c.Ships, nil)
	}
	pool, err := readShipAllocator(tx, true)
	if err != nil {
		return err
	}
	pool.IncludeActorMaximum(c.ShipActorMax)
	ships := tx.Bucket(BucketShips)
	reclaimed := make(map[uint32]bool)
	for _, reservation := range c.ShipAllocations {
		ticket := reservation.Ticket
		want, err := pool.Next(func(n uint32) bool { return slices.Contains(reservation.Pins, n) })
		if err != nil {
			return err
		}
		if want != ticket || ships.Get(ShipKey(ticket.Number)) != nil ||
			c.Ships[ticket.Number] == nil || c.Ships[ticket.Number].Number != ticket.Number {
			return fmt.Errorf("%w: changed turn ship reservation %d", ErrFreeListMismatch, ticket.Number)
		}
		if ticket.Reclaimed {
			reclaimed[ticket.Number] = true
		}
	}
	return verifyNoUnreservedReclaims(tx, c.Ships, reclaimed)
}

func verifyNoUnreservedReclaims(tx *bolt.Tx, ships map[uint32]*model.Ship, reclaimed map[uint32]bool) error {
	stored := tx.Bucket(BucketShips)
	for n, ship := range ships {
		if ship == nil {
			continue
		}
		if n == 0 || n != ship.Number {
			return fmt.Errorf("%w: invalid proposed ship key %d", ErrInvalidCommit, n)
		}
		if !reclaimed[n] && stored.Get(ShipKey(n)) == nil && isReclaimedShip(tx, n) {
			return fmt.Errorf("%w: unreserved reclaimed ship %d", ErrInvalidCommit, n)
		}
	}
	return nil
}
