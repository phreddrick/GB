package db

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"

	"github.com/phreddrick/GB/go/internal/commandrules"
	"github.com/phreddrick/GB/go/internal/model"
	bolt "go.etcd.io/bbolt"
)

// FactoryAllocation is an optimistic read-only construction ticket, never a
// reservation. Its complete free-list sequence/content and candidate are
// independently rechecked inside CommitPlanetFactory's write transaction.
type FactoryAllocation struct {
	Number     uint32
	FreeKey    uint64
	FreeDigest string
	Reclaimed  bool
}

func (s *Store) PlanetFactoryCandidate() (FactoryAllocation, error) {
	return s.PlanetFactoryCandidateWithPins(nil)
}

func (s *Store) PlanetFactoryCandidateWithPins(pinned ShipPins) (FactoryAllocation, error) {
	tickets, e := s.constructionShipCandidates(1, pinned)
	if e != nil {
		return FactoryAllocation{}, e
	}
	return tickets[0], nil
}

func (s *Store) constructionShipCandidates(count int, pinned ShipPins) ([]FactoryAllocation, error) {
	var tickets []FactoryAllocation
	e := s.db.View(func(tx *bolt.Tx) error {
		var err error
		tickets, err = constructionShipCandidatesTx(tx, count, pinned)
		return err
	})
	if e != nil {
		var ce *CommandError
		if errors.As(e, &ce) {
			return nil, e
		}
		return nil, commandError(CommandIO)
	}
	return tickets, nil
}

// PlanetFactoryBuild is closed to one new ordinary factory, its planet debit
// and root link, and exact allocator consumption. Star/AP/race/chain immutable.
type PlanetFactoryBuild struct {
	Input      commandrules.PlanetFactoryInput
	Proposed   commandrules.PlanetFactoryChange
	Allocation FactoryAllocation
	Pinned     ShipPins `json:"-"`
}
type preparedFactoryBuild struct {
	checks, writes []commandRecord
	surface        *surfaceLocationCheck
	marketListing  *marketListing
	pinned         ShipPins
}

func (out *preparedFactoryBuild) add(bucket, key []byte, before, after any, write bool) error {
	var b, a []byte
	var e error
	if before != nil {
		b, e = json.Marshal(before)
		if e != nil {
			return e
		}
	}
	if after != nil {
		a, e = json.Marshal(after)
		if e != nil {
			return e
		}
	}
	r := commandRecord{bucket, key, b, a}
	out.checks = append(out.checks, r)
	if write {
		out.writes = append(out.writes, r)
	}
	return nil
}

func prepareFactoryBuild(in PlanetFactoryBuild) (preparedFactoryBuild, error) {
	out := preparedFactoryBuild{pinned: in.Pinned}
	want, e := commandrules.PlanPlanetFactory(in.Input)
	if e != nil || in.Input.Number != in.Allocation.Number || !reflect.DeepEqual(want, in.Proposed) {
		return out, commandError(CommandInvalid)
	}
	f, p, st, r := in.Proposed.Ship, in.Input.Planet, in.Input.Star, in.Input.Race
	if e := out.add(BucketShips, ShipKey(f.Number), nil, f, true); e != nil {
		return out, commandError(CommandInvalid)
	}
	if e := out.add(BucketPlanets, PlanetKey(p.StarNum, p.PlanetNum), p, in.Proposed.Planet, true); e != nil {
		return out, commandError(CommandInvalid)
	}
	if e := out.add(BucketStars, StarKey(st.Number), st, st, false); e != nil {
		return out, commandError(CommandInvalid)
	}
	if e := out.add(BucketRaces, RaceKey(r.PlayerNum), r, r, false); e != nil {
		return out, commandError(CommandInvalid)
	}
	ships := append([]*model.Ship(nil), in.Input.Ships...)
	sort.Slice(ships, func(i, j int) bool { return ships[i].Number < ships[j].Number })
	for _, sh := range ships {
		if e := out.add(BucketShips, ShipKey(sh.Number), sh, sh, false); e != nil {
			return out, commandError(CommandInvalid)
		}
	}
	out.checkFree(in.Allocation)
	return out, nil
}
func (out *preparedFactoryBuild) checkFree(ticket FactoryAllocation) {
	if ticket.FreeKey != 0 {
		value := make([]byte, 4)
		binary.BigEndian.PutUint32(value, ticket.Number)
		out.checks = append(out.checks, commandRecord{BucketShipFree, enrollmentFreeKey(ticket.FreeKey), value, nil})
	}
}

// Faults factory-build.before/check:N/validated/write:1 (ship)/write:2
// (planet)/write:3 (allocator)/before-commit abort; commit-error is uncertain,
// after-commit is confirmed. Readback is diagnostic, never fsync evidence.
func (s *Store) CommitPlanetFactory(in PlanetFactoryBuild) (outcome CommandOutcome, err error) {
	return s.commitConstruction("CommitPlanetFactory", "factory-build", in.Allocation, func() (preparedFactoryBuild, error) { return prepareFactoryBuild(in) })
}

func (s *Store) commitConstruction(method, operation string, allocation FactoryAllocation, prepare func() (preparedFactoryBuild, error)) (CommandOutcome, error) {
	return s.commitShipRecords(method, operation, []FactoryAllocation{allocation}, prepare)
}

// Checked commands share the CAS, maintenance, uncertainty and readback
// boundaries. Ship construction and market listing check their own allocator.
func (s *Store) commitShipRecords(method, operation string, allocations []FactoryAllocation, prepare func() (preparedFactoryBuild, error)) (outcome CommandOutcome, err error) {
	outcome = CommandNotCommitted
	if e := s.writeAllowed(method); e != nil {
		return outcome, commandError(CommandFenced)
	}
	s.commandMu.Lock()
	defer s.commandMu.Unlock()
	if s.CommandWriteUncertain() {
		return CommandUncertain, &CommandError{Code: CommandIO, Outcome: CommandUncertain, Readback: "unavailable"}
	}
	phase := 0
	var prepared preparedFactoryBuild
	defer func() {
		if recover() != nil {
			switch phase {
			case 3:
				outcome = CommandCommitted
			case 2:
				outcome = CommandUncertain
			default:
				outcome = CommandNotCommitted
			}
			err = &CommandError{Code: CommandIO, Outcome: outcome}
		}
		if outcome == CommandUncertain {
			s.commandUncertain.Store(true)
			if ce, ok := err.(*CommandError); ok {
				ce.Readback = s.commandReadback(prepared.checks)
			}
		}
	}()
	var e error
	prepared, e = prepare()
	if e != nil {
		return outcome, e
	}
	if e = s.metaFault(operation + ".before"); e != nil {
		return outcome, commandError(CommandIO)
	}
	e = s.db.Update(func(tx *bolt.Tx) error {
		phase = 1
		if e := s.writeAllowed(method); e != nil {
			return commandError(CommandFenced)
		}
		meta := tx.Bucket(BucketMeta)
		if meta == nil {
			return commandError(CommandCorrupt)
		}
		if raw := meta.Get(KeyMaintenance); raw != nil {
			if _, e := DecodeMaintenanceRecord(raw); e != nil {
				return commandError(CommandCorrupt)
			}
			return commandError(CommandInvalid)
		}
		for i, r := range prepared.checks {
			b := tx.Bucket(r.bucket)
			if b == nil {
				return commandError(CommandCorrupt)
			}
			if !bytes.Equal(b.Get(r.key), r.before) {
				return commandError(CommandStale)
			}
			if e := s.metaFault(fmt.Sprintf(operation+".check:%d", i+1)); e != nil {
				return commandError(CommandIO)
			}
		}
		if prepared.surface != nil {
			if err := prepared.surface.verify(tx); err != nil {
				return err
			}
		}
		if len(allocations) != 0 {
			tickets, e := constructionShipCandidatesTx(tx, len(allocations), prepared.pinned)
			if e != nil {
				return e
			}
			if !slices.Equal(tickets, allocations) {
				return commandError(CommandStale)
			}
		}
		if prepared.marketListing != nil {
			market, err := marketSnapshotTx(tx)
			if err != nil {
				return commandError(CommandCorrupt)
			}
			if !sameMarket(market, prepared.marketListing.before) {
				return commandError(CommandStale)
			}
		}
		if e := s.metaFault(operation + ".validated"); e != nil {
			return commandError(CommandIO)
		}
		for i, r := range prepared.writes {
			if e := tx.Bucket(r.bucket).Put(r.key, r.after); e != nil {
				return commandError(CommandIO)
			}
			if e := s.metaFault(fmt.Sprintf(operation+".write:%d", i+1)); e != nil {
				return commandError(CommandIO)
			}
		}
		for i, allocation := range allocations {
			if allocation.FreeKey != 0 {
				if e := tx.Bucket(BucketShipFree).Delete(enrollmentFreeKey(allocation.FreeKey)); e != nil {
					return commandError(CommandIO)
				}
			}
			if e := s.metaFault(fmt.Sprintf("%s.write:%d", operation, len(prepared.writes)+i+1)); e != nil {
				return commandError(CommandIO)
			}
		}
		if listing := prepared.marketListing; listing != nil {
			if len(listing.before.free) > 0 {
				if e := popFreeNumsTx(tx.Bucket(BucketCommodFree), listing.before.free[:1]); e != nil {
					return commandError(CommandCorrupt)
				}
				if e := s.metaFault(fmt.Sprintf("%s.write:%d", operation, len(prepared.writes)+1)); e != nil {
					return commandError(CommandIO)
				}
			}
			if _, e := appendNewsTx(tx.Bucket(BucketNews), model.NewsTransfer, listing.announcement); e != nil {
				return commandError(CommandIO)
			}
		}
		if e := s.metaFault(operation + ".before-commit"); e != nil {
			return commandError(CommandIO)
		}
		phase = 2
		return nil
	})
	if e != nil {
		if phase == 2 {
			return CommandUncertain, &CommandError{Code: CommandIO, Outcome: CommandUncertain}
		}
		var ce *CommandError
		if errors.As(e, &ce) {
			return outcome, ce
		}
		return outcome, commandError(CommandIO)
	}
	if e = s.metaFault(operation + ".commit-error"); e != nil {
		return CommandUncertain, &CommandError{Code: CommandIO, Outcome: CommandUncertain}
	}
	phase = 3
	outcome = CommandCommitted
	if e = s.metaFault(operation + ".after-commit"); e != nil {
		return outcome, &CommandError{Code: CommandIO, Outcome: outcome}
	}
	return outcome, nil
}
