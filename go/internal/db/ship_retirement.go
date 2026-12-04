package db

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"

	bolt "go.etcd.io/bbolt"
)

// ShipRetirement carries the row identity observed in the turn's initial
// bbolt view, before movement, destruction, or any other in-memory changes.
type ShipRetirement struct {
	Number   uint32
	Preimage [sha256.Size]byte
}

const shipReclaimedPrefix = "ship/reclaimed/v1/"

func reclaimedShipKey(number uint32) []byte {
	return binary.BigEndian.AppendUint32([]byte(shipReclaimedPrefix), number)
}

func isReclaimedShip(tx *bolt.Tx, number uint32) bool {
	return tx.Bucket(BucketMeta).Get(reclaimedShipKey(number)) != nil
}

func maxReclaimedShip(meta *bolt.Bucket) (uint32, error) {
	var high uint32
	markers := meta.Cursor()
	prefix := []byte(shipReclaimedPrefix)
	for k, value := markers.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, value = markers.Next() {
		if len(k) != len(prefix)+4 || !bytes.Equal(value, []byte{1}) {
			return 0, fmt.Errorf("%w: malformed reclaimed ship marker", ErrInvalidCommit)
		}
		n := binary.BigEndian.Uint32(k[len(prefix):])
		if n == 0 {
			return 0, fmt.Errorf("%w: zero reclaimed ship number", ErrInvalidCommit)
		}
		high = n // big-endian keys sort in ascending number order
	}
	return high, nil
}

func validateShipRetirements(ships *bolt.Bucket, c *WorldCommit) error {
	var last uint32
	for _, candidate := range c.ShipRetirements {
		n := candidate.Number
		row := ships.Get(ShipKey(n))
		dead := c.Ships[n]
		if n <= last || row == nil || dead == nil || dead.Number != n || dead.Alive ||
			sha256.Sum256(row) != candidate.Preimage {
			return fmt.Errorf("%w: invalid retirement or changed ship %d", ErrInvalidCommit, n)
		}
		last = n
	}
	return nil
}

// retireShips runs after the proposed world is written into the transaction
// and after existing staged free-list pops. Scan the final durable graph once,
// including historical placement metadata. Conservatively retain wrecks
// referenced even by another dead row; a later sweep can reconsider them.
func retireShips(tx *bolt.Tx, c *WorldCommit) ([]uint32, error) {
	if len(c.ShipRetirements) == 0 {
		return nil, nil
	}
	reserved := make(map[uint32]bool, len(c.ShipRetirements))
	for _, retirement := range c.ShipRetirements {
		reserved[retirement.Number] = false
	}
	reserve := func(n uint32) error {
		if _, candidate := reserved[n]; candidate {
			reserved[n] = true
		}
		return nil
	}
	for n := range c.LiveShipPins {
		_ = reserve(n)
	}
	if err := visitShipReferences(tx, reserve); err != nil {
		return nil, fmt.Errorf("ship retirement references: %w", err)
	}
	free, ships, meta := tx.Bucket(BucketShipFree), tx.Bucket(BucketShips), tx.Bucket(BucketMeta)
	if _, err := maxReclaimedShip(meta); err != nil {
		return nil, err
	}
	seenFree := make(map[uint32]bool)
	if err := free.ForEach(func(k, v []byte) error {
		if len(k) != 8 || len(v) != 4 {
			return fmt.Errorf("%w: malformed ship free list", ErrInvalidCommit)
		}
		seq, n := binary.BigEndian.Uint64(k), binary.BigEndian.Uint32(v)
		if seq == 0 || seq > free.Sequence() || n == 0 || seenFree[n] || ships.Get(ShipKey(n)) != nil {
			return fmt.Errorf("%w: invalid or occupied ship free number %d", ErrInvalidCommit, n)
		}
		seenFree[n] = true
		return nil
	}); err != nil {
		return nil, err
	}
	var retired []uint32
	for _, retirement := range c.ShipRetirements {
		n := retirement.Number
		if reserved[n] {
			continue
		}
		if err := ships.Delete(ShipKey(n)); err != nil {
			return nil, err
		}
		if free.Sequence() == math.MaxUint64 {
			return nil, fmt.Errorf("%w: ship free-list sequence exhausted", ErrInvalidCommit)
		}
		if err := appendFreeNum(free, n); err != nil {
			return nil, err
		}
		if err := meta.Put(reclaimedShipKey(n), []byte{1}); err != nil {
			return nil, err
		}
		retired = append(retired, n)
	}
	return retired, nil
}

func digestShipReclaims(meta *bolt.Bucket, write func(...[]byte)) {
	prefix := []byte(shipReclaimedPrefix)
	cur := meta.Cursor()
	for k, v := cur.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = cur.Next() {
		write(k, v)
	}
}
