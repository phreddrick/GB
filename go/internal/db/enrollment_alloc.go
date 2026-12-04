package db

import (
	"encoding/binary"
	"errors"

	"github.com/phreddrick/GB/go/internal/model"
	bolt "go.etcd.io/bbolt"
)

func enrollmentFreeKey(n uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], n)
	return b[:]
}

// EnrollmentShipCandidate returns an optimistic allocation ticket.
func (s *Store) EnrollmentShipCandidate() (EnrollmentShip, error) {
	return s.EnrollmentShipCandidateWithPins(nil)
}

func (s *Store) EnrollmentShipCandidateWithPins(pinned ShipPins) (EnrollmentShip, error) {
	var ticket EnrollmentShip
	e := s.db.View(func(tx *bolt.Tx) error { var e error; ticket, e = enrollmentShipTx(tx, pinned); return e })
	return ticket, asEnrollmentOptionalError(e)
}
func asEnrollmentOptionalError(e error) error {
	if e == nil {
		return nil
	}
	return asEnrollmentError(e)
}
func enrollmentShipTx(tx *bolt.Tx, pinned ShipPins) (EnrollmentShip, error) {
	var ticket EnrollmentShip
	pool, err := readShipAllocator(tx, true)
	if err != nil {
		return ticket, enrollmentError(EnrollmentCorrupt)
	}
	slot, err := pool.Next(pinned)
	if errors.Is(err, errShipSlotOccupied) || errors.Is(err, errShipNumberExhausted) {
		return ticket, enrollmentError(EnrollmentConflict)
	}
	if err != nil {
		return ticket, err
	}
	if err := enrollmentReferences(tx, slot.Number); err != nil {
		return ticket, err
	}
	return EnrollmentShip{Number: slot.Number, FreeKey: slot.FreeKey, FreeDigest: slot.FreeDigest}, nil
}

func enrollmentReferences(tx *bolt.Tx, n uint32) error {
	conflict := func(ref uint32) error {
		if ref == n {
			return enrollmentError(EnrollmentConflict)
		}
		return nil
	}
	return visitShipReferences(tx, conflict)
}

func visitShipReferences(tx *bolt.Tx, conflict func(uint32) error) error {
	e := tx.Bucket(BucketShips).ForEach(func(k, v []byte) error {
		var sh model.Ship
		if enrollmentDecode(v, &sh) != nil || len(k) != 4 || binary.BigEndian.Uint32(k) != sh.Number {
			return enrollmentError(EnrollmentCorrupt)
		}
		for _, ref := range sh.ShipNumberReferences() {
			if e := conflict(ref); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		return e
	}
	e = tx.Bucket(BucketStars).ForEach(func(k, v []byte) error {
		var st model.Star
		if enrollmentDecode(v, &st) != nil || len(k) != 2 || k[0] != 0 || k[1] != st.Number {
			return enrollmentError(EnrollmentCorrupt)
		}
		return conflict(st.Ships)
	})
	if e != nil {
		return e
	}
	e = tx.Bucket(BucketPlanets).ForEach(func(k, v []byte) error {
		var p model.Planet
		if enrollmentDecode(v, &p) != nil || len(k) != 2 || k[0] != p.StarNum || k[1] != p.PlanetNum {
			return enrollmentError(EnrollmentCorrupt)
		}
		return conflict(p.Ships)
	})
	if e != nil {
		return e
	}
	e = tx.Bucket(BucketRaces).ForEach(func(k, v []byte) error {
		var r model.Race
		if enrollmentDecode(v, &r) != nil || len(k) != 2 || r.PlayerNum < 1 || r.PlayerNum > model.MaxPlayers || binary.BigEndian.Uint16(k) != uint16(r.PlayerNum) {
			return enrollmentError(EnrollmentCorrupt)
		}
		return conflict(r.GovShip)
	})
	if e != nil {
		return e
	}
	if raw := tx.Bucket(BucketSData).Get(starDataKey); raw != nil {
		var sd model.StarData
		if enrollmentDecode(raw, &sd) != nil {
			return enrollmentError(EnrollmentCorrupt)
		}
		if e = conflict(sd.Ships); e != nil {
			return e
		}
	}
	all, e := placementsTx(tx)
	if e != nil {
		return e
	}
	for _, r := range all {
		if e = conflict(r.GovernmentShip); e != nil {
			return e
		}
	}
	return nil
}

// Reject dangling ownership of the proposed player even when its race record
// is absent. Append allocation alone cannot detect damage by a legacy writer.
func enrollmentPlayerUnused(tx *bolt.Tx, player int) error {
	for _, bucket := range [][]byte{BucketShips, BucketStars, BucketPlanets} {
		if e := tx.Bucket(bucket).ForEach(func(k, v []byte) error {
			switch string(bucket) {
			case string(BucketShips):
				var sh model.Ship
				if e := enrollmentDecode(v, &sh); e != nil {
					return e
				}
				if int(sh.Owner) == player || int(sh.Race) == player {
					return enrollmentError(EnrollmentConflict)
				}
			case string(BucketStars):
				var st model.Star
				if e := enrollmentDecode(v, &st); e != nil {
					return e
				}
				if st.IsInhabited(player) {
					return enrollmentError(EnrollmentConflict)
				}
			case string(BucketPlanets):
				var p model.Planet
				if e := enrollmentDecode(v, &p); e != nil {
					return e
				}
				if p.Info[player-1].NumSectsOwned != 0 {
					return enrollmentError(EnrollmentConflict)
				}
				for _, sec := range p.Sectors {
					if int(sec.Owner) == player || int(sec.Race) == player {
						return enrollmentError(EnrollmentConflict)
					}
				}
			}
			return nil
		}); e != nil {
			return e
		}
	}
	return nil
}
