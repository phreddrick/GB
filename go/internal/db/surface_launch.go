package db

import (
	"encoding/binary"
	"encoding/json"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/model"
	bolt "go.etcd.io/bbolt"
)

// CommitSurfaceLaunch accepts derived changes to one Shuttle or Space Probe, its
// star AP, and optional planet exploration. A fuel refusal writes just the star.
func (s *Store) CommitSurfaceLaunch(in commandrules.SurfaceLaunch, cfg *config.Config) (CommandOutcome, error) {
	return s.commitShipRecords("CommitSurfaceLaunch", "surface-launch", nil, func() (preparedFactoryBuild, error) {
		var out preparedFactoryBuild
		change, err := commandrules.PlanSurfaceLaunch(in, cfg)
		if err != nil {
			return out, commandError(CommandInvalid)
		}
		out.surface = &surfaceLocationCheck{selected: in.Selected, star: in.Star.Number, planet: in.Planet.PlanetNum}
		for _, before := range in.Orbit {
			after := before
			write := before.Number == in.Selected && change.Ship != nil
			if write {
				after = change.Ship
			}
			if err = out.add(BucketShips, ShipKey(before.Number), before, after, write); err != nil {
				return out, err
			}
		}
		if err = out.add(BucketStars, StarKey(in.Star.Number), in.Star, change.Star, true); err != nil {
			return out, err
		}
		planet := *in.Planet
		planet.Explored = planet.Explored || change.Explore
		if err = out.add(BucketPlanets, PlanetKey(planet.StarNum, planet.PlanetNum), in.Planet, &planet, change.Explore); err != nil {
			return out, err
		}
		err = out.add(BucketRaces, RaceKey(in.Player), in.Race, in.Race, false)
		return out, err
	})
}

type surfaceLocationCheck struct {
	selected     uint32
	star, planet uint8
}

func (check surfaceLocationCheck) verify(tx *bolt.Tx) error {
	membership, err := surfaceMembershipTx(tx, check.selected)
	if err != nil {
		return err
	}
	roots := membership.Roots
	if len(membership.Children) != 0 || len(roots) != 1 || roots[0] != (commandrules.ShipListRoot{Level: model.LevelPlan, Star: check.star, Planet: check.planet}) {
		return commandError(CommandStale)
	}
	return nil
}

// SurfaceLaunchMembership finds list ownership and child claims without decoding irrelevant
// ship fields or planet sectors. The checked write repeats this read in its
// own transaction so a new competing head cannot slip between observations.
func (s *Store) SurfaceLaunchMembership(selected uint32) (commandrules.SurfaceMembership, error) {
	return s.SurfaceMembershipForShips(map[uint32]bool{selected: true})
}

// SurfaceMembershipForShips reads combined roots and child claims for the
// verified hulls in one transaction.
func (s *Store) SurfaceMembershipForShips(selected map[uint32]bool) (commandrules.SurfaceMembership, error) {
	var membership commandrules.SurfaceMembership
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		membership, err = surfaceMembershipSetTx(tx, selected)
		return err
	})
	return membership, err
}

func surfaceMembershipTx(tx *bolt.Tx, selected uint32) (commandrules.SurfaceMembership, error) {
	return surfaceMembershipSetTx(tx, map[uint32]bool{selected: true})
}

func surfaceMembershipSetTx(tx *bolt.Tx, selected map[uint32]bool) (commandrules.SurfaceMembership, error) {
	var membership commandrules.SurfaceMembership
	ships, stars, planets, data := tx.Bucket(BucketShips), tx.Bucket(BucketStars), tx.Bucket(BucketPlanets), tx.Bucket(BucketSData)
	if ships == nil || stars == nil || planets == nil || data == nil {
		return membership, commandError(CommandCorrupt)
	}
	links := make(map[uint32]uint32)
	heads := make(map[commandrules.ShipListRoot]uint32)
	if err := ships.ForEach(func(k, v []byte) error {
		var row *struct {
			Number     uint32 `json:"number"`
			NextShip   uint32 `json:"next_ship"`
			Ships      uint32 `json:"ships"`
			WhatOrbits uint8  `json:"what_orbits"`
			DestShipNo uint32 `json:"dest_ship_no"`
		}
		if json.Unmarshal(v, &row) != nil || row == nil || len(k) != 4 || row.Number == 0 || binary.BigEndian.Uint32(k) != row.Number {
			return commandError(CommandCorrupt)
		}
		links[row.Number] = row.NextShip
		if row.WhatOrbits == model.LevelShip && selected[row.DestShipNo] {
			membership.Children = append(membership.Children, row.Number)
		}
		if row.Ships != 0 {
			heads[commandrules.ShipListRoot{Level: model.LevelShip, Holder: row.Number}] = row.Ships
		}
		return nil
	}); err != nil {
		return membership, err
	}
	if err := stars.ForEach(func(k, v []byte) error {
		var row *struct {
			Number uint8  `json:"number"`
			Ships  uint32 `json:"ships"`
		}
		if json.Unmarshal(v, &row) != nil || row == nil || len(k) != 2 || k[0] != 0 || k[1] != row.Number {
			return commandError(CommandCorrupt)
		}
		if row.Ships != 0 {
			heads[commandrules.ShipListRoot{Level: model.LevelStar, Star: row.Number}] = row.Ships
		}
		return nil
	}); err != nil {
		return membership, err
	}
	if err := planets.ForEach(func(k, v []byte) error {
		var row *struct {
			StarNum   uint8  `json:"star_num"`
			PlanetNum uint8  `json:"planet_num"`
			Ships     uint32 `json:"ships"`
		}
		if json.Unmarshal(v, &row) != nil || row == nil || len(k) != 2 || k[0] != row.StarNum || k[1] != row.PlanetNum {
			return commandError(CommandCorrupt)
		}
		if row.Ships != 0 {
			heads[commandrules.ShipListRoot{Level: model.LevelPlan, Star: row.StarNum, Planet: row.PlanetNum}] = row.Ships
		}
		return nil
	}); err != nil {
		return membership, err
	}
	var universe *struct {
		Ships uint32 `json:"ships"`
	}
	if json.Unmarshal(data.Get(starDataKey), &universe) != nil || universe == nil {
		return membership, commandError(CommandCorrupt)
	}
	heads[commandrules.ShipListRoot{Level: model.LevelUniv}] = universe.Ships
	membership.Roots, membership.SharedPredecessor = commandrules.ShipListMembership(selected, links, heads)
	return membership, nil
}
