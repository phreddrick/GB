// makeuniv generates a new Galactic Bloodshed universe and writes it to a
// bbolt database that no server is using. Since Phase 1 the generation code
// lives in internal/universe (the same code the running server uses for
// `gbctl universe init`); this command is the offline wrapper for it.
//
// It refuses to touch a database that already holds a universe (CR-05). To
// recreate a disposable development universe, stop the server and delete the
// database file first; there is no overwrite flag.
//
// Exit status: 0 universe written (or, with -skip-if-initialized, nothing to
// do); 1 usage or generation error; 2 database error; 3 database already
// initialised.
package main

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
	"github.com/phreddrick/GB/go/internal/universe"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("makeuniv", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stars := fs.Int("s", universe.DefaultStars, fmt.Sprintf("number of stars (1-%d)", model.NumStars-1))
	minPlanets := fs.Int("l", universe.DefaultMinPlanets, fmt.Sprintf("minimum planets per system (1-%d)", model.MaxPlanets))
	maxPlanets := fs.Int("m", universe.DefaultMaxPlanets, fmt.Sprintf("maximum planets per system (min-%d)", model.MaxPlanets))
	seed := fs.Int64("seed", 0, "generation seed (0 = choose a random seed and print it)")
	var starList, planetList *string
	fs.Func("starlist", "optional file with one star name per line", func(path string) error {
		starList = &path
		return nil
	})
	fs.Func("planlist", "optional file with one planet name per line", func(path string) error {
		planetList = &path
		return nil
	})
	legacy := fs.Bool("legacy-names", false, "reproduce numeric or explicit-list makeuniv-go/1 naming and RNG")
	dbPath := fs.String("db", "./gb.db", "path to the bbolt database file (must not be open by a server)")
	skipIfInit := fs.Bool("skip-if-initialized", false, "exit 0 without writing when the database already holds a universe (for idempotent bootstrap scripts)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 1
	}

	params := universe.Params{Stars: *stars, MinPlanets: *minPlanets, MaxPlanets: *maxPlanets}
	if err := params.Validate(); err != nil {
		_, _ = fmt.Fprintf(stderr, "makeuniv: %v\n", err)
		return 1
	}
	if *seed == 0 {
		*seed = randomSeed()
	}

	store, err := db.Open(*dbPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "makeuniv: open database %q: %v (is a server running on it?)\n", *dbPath, err)
		return 2
	}
	defer func() { _ = store.Close() }()

	initialized, err := store.IsInitialized()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "makeuniv: %v\n", err)
		return 2
	}
	var rec *db.UniverseRecord
	if initialized {
		err = universe.ErrAlreadyInitialized
	} else {
		if starList != nil {
			params.StarNames, err = universe.ReadNameFile(*starList)
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "makeuniv: star list: %v\n", err)
				return 1
			}
		}
		if planetList != nil {
			params.PlanetNames, err = universe.ReadNameFile(*planetList)
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "makeuniv: planet list: %v\n", err)
				return 1
			}
		}
		initWorld := universe.InitNamed
		if *legacy {
			initWorld = universe.Init
		}
		rec, err = initWorld(store, params, *seed, "makeuniv", time.Now())
	}
	switch {
	case errors.Is(err, universe.ErrAlreadyInitialized):
		if *skipIfInit {
			_, _ = fmt.Fprintf(stdout, "makeuniv: %s already holds a universe; nothing done\n", *dbPath)
			return 0
		}
		_, _ = fmt.Fprintf(stderr, "makeuniv: refusing: %s already holds a universe (CR-05). Stop the server and delete the file to recreate a disposable universe, or pass -skip-if-initialized for idempotent bootstrap.\n", *dbPath)
		return 3
	case err != nil:
		_, _ = fmt.Fprintf(stderr, "makeuniv: %v\n", err)
		return 2
	}
	_, _ = fmt.Fprintf(stdout, "Universe generation complete: %d stars, %d planets written to %s (seed %d, %s)\n",
		rec.Stars, rec.Planets, *dbPath, rec.Seed, rec.InitializedAt.Format(time.RFC3339))
	return 0
}

// randomSeed draws a non-zero seed from the operating system.
func randomSeed() int64 {
	var b [8]byte
	for {
		if _, err := rand.Read(b[:]); err != nil {
			return time.Now().UnixNano()
		}
		//nolint:gosec // G115: masking to 63 bits keeps the seed positive; any value is a valid seed
		if s := int64(binary.LittleEndian.Uint64(b[:]) & (1<<63 - 1)); s != 0 {
			return s
		}
	}
}
