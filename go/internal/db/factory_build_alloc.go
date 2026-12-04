package db

import (
	"encoding/binary"
	"errors"

	"github.com/phreddrick/GB/go/internal/model"
	bolt "go.etcd.io/bbolt"
)

// Construction allocation is deliberately distinct from private enrollment.
// Preserve free-list integrity/sequence and append/absence checks, but only
// structural references reserve an identity. Stale advisory orders must not
// globally block construction. Enrollment's stricter policy is unchanged.
func constructionShipCandidatesTx(tx *bolt.Tx, count int, pinned ShipPins) ([]FactoryAllocation, error) {
	if count < 1 || count > 2 {
		return nil, commandError(CommandInvalid)
	}
	pool, err := readShipAllocator(tx, true)
	if err != nil {
		return nil, commandError(CommandCorrupt)
	}
	tickets := make([]FactoryAllocation, 0, count)
	for range count {
		ticket, err := pool.Next(pinned)
		if errors.Is(err, errShipSlotOccupied) || errors.Is(err, errShipNumberExhausted) {
			return nil, commandError(CommandStale)
		}
		if err != nil {
			return nil, err
		}
		if !ticket.Reclaimed {
			if err := factoryBuildReferences(tx, ticket.Number); err != nil {
				return nil, err
			}
		}
		tickets = append(tickets, ticket)
	}
	return tickets, nil
}

func factoryBuildReferences(tx *bolt.Tx, n uint32) error {
	conflict := func(ref uint32) error {
		if ref == n {
			return commandError(CommandStale)
		}
		return nil
	}
	e := tx.Bucket(BucketShips).ForEach(func(k, v []byte) error {
		var sh model.Ship
		if enrollmentDecode(v, &sh) != nil || len(k) != 4 || binary.BigEndian.Uint32(k) != sh.Number {
			return commandError(CommandCorrupt)
		}
		// NextShip/Ships are list membership, even on dead records awaiting
		// cleanup. DestShipNo is a structural parent ONLY for contained ships.
		// Protection, targets, aims, transporter orders and other DestShipNo
		// uses are advisory orders, not a reservation of an absent identity.
		refs := []uint32{sh.NextShip, sh.Ships}
		if sh.WhatOrbits == model.LevelShip {
			refs = append(refs, sh.DestShipNo)
		}
		for _, ref := range refs {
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
			return commandError(CommandCorrupt)
		}
		return conflict(st.Ships)
	})
	if e != nil {
		return e
	}
	e = tx.Bucket(BucketPlanets).ForEach(func(k, v []byte) error {
		var p model.Planet
		if enrollmentDecode(v, &p) != nil || len(k) != 2 || k[0] != p.StarNum || k[1] != p.PlanetNum {
			return commandError(CommandCorrupt)
		}
		return conflict(p.Ships)
	})
	if e != nil {
		return e
	}
	e = tx.Bucket(BucketRaces).ForEach(func(k, v []byte) error {
		var r model.Race
		if enrollmentDecode(v, &r) != nil || len(k) != 2 || r.PlayerNum < 1 || r.PlayerNum > model.MaxPlayers || binary.BigEndian.Uint16(k) != uint16(r.PlayerNum) {
			return commandError(CommandCorrupt)
		}
		return conflict(r.GovShip)
	})
	if e != nil {
		return e
	}
	if raw := tx.Bucket(BucketSData).Get(starDataKey); raw != nil {
		var sd model.StarData
		if enrollmentDecode(raw, &sd) != nil {
			return commandError(CommandCorrupt)
		}
		if e = conflict(sd.Ships); e != nil {
			return e
		}
	}
	all, e := placementsTx(tx)
	if e != nil {
		return commandError(CommandCorrupt)
	}
	for _, r := range all {
		if e = conflict(r.GovernmentShip); e != nil {
			return e
		}
	}
	return nil
}
