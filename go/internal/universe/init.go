package universe

import (
	"errors"
	"fmt"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
)

// GeneratorVersion identifies the original numeric or explicit-list generator.
const GeneratorVersion = "makeuniv-go/1"

// ErrAlreadyInitialized is returned when the store already holds a universe.
var ErrAlreadyInitialized = db.ErrAlreadyInitialized

// Init generates a universe from params and seed and writes it, with its
// record, to store in one transaction. It refuses when the store is already
// initialised (there is deliberately no overwrite option: destroying an
// existing universe is an offline operation on disposable data, documented
// in docs/operations/local-server.md). Nothing is written on failure.
func Init(store *db.Store, params Params, seed int64, tool string, now time.Time) (*db.UniverseRecord, error) {
	return initialize(store, params, seed, tool, now, GeneratorVersion, Generate)
}

// InitNamed uses classic or operator-supplied names for a new world.
func InitNamed(store *db.Store, params Params, seed int64, tool string, now time.Time) (*db.UniverseRecord, error) {
	return initialize(store, params, seed, tool, now, "makeuniv-go/2", generateNamed)
}

func initialize(store *db.Store, params Params, seed int64, tool string, now time.Time, version string, generate func(Params, int64) (*Universe, error)) (*db.UniverseRecord, error) {
	params = params.withDefaults()
	if err := params.Validate(); err != nil {
		return nil, fmt.Errorf("universe init: %w", err)
	}
	initialized, err := store.IsInitialized()
	if err != nil {
		return nil, fmt.Errorf("universe init: check store: %w", err)
	}
	if initialized {
		return nil, ErrAlreadyInitialized
	}
	u, err := generate(params, seed)
	if err != nil {
		return nil, fmt.Errorf("universe init: %w", err)
	}
	rec := &db.UniverseRecord{
		Seed:          seed,
		Stars:         params.Stars,
		MinPlanets:    params.MinPlanets,
		MaxPlanets:    params.MaxPlanets,
		Planets:       len(u.Planets),
		Generator:     version,
		InitializedAt: now.UTC(),
		Tool:          tool,
	}
	if err := store.PutUniverse(u.StarData, u.Stars, u.Planets, rec); err != nil {
		if errors.Is(err, db.ErrAlreadyInitialized) {
			return nil, ErrAlreadyInitialized
		}
		return nil, fmt.Errorf("universe init: write: %w", err)
	}
	return rec, nil
}
