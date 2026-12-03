package game

import (
	cryptorand "crypto/rand"
	"fmt"
	rand "math/rand/v2"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
)

type gameplayRandom interface {
	Float64() float64
	Intn(int) int
}

type simulationRandom struct {
	source *rand.ChaCha8
	*rand.Rand
}

func (r simulationRandom) Intn(n int) int { return r.IntN(n) }

func (s *State) restoreTurnRandom(rec *db.CommitRecord) error {
	var source *rand.ChaCha8
	if rec != nil && rec.SchemaVersion == db.CommitSchemaVersion {
		var err error
		source, err = db.DecodeTurnRNG(rec.TurnRNG)
		if err != nil {
			return err
		}
	} else {
		// Old worlds never recorded a stream. Derive a repeatable starting
		// point without writing a checkpoint until the next world commit.
		universe, err := s.store.GetUniverseRecord()
		if err != nil {
			return err
		}
		var seed int64
		if universe != nil {
			seed = universe.Seed
		}
		source = db.NewTurnRNG(seed)
	}
	s.turnRandom = simulationRandom{source: source, Rand: rand.New(source)} //nolint:gosec // game simulation only; credentials use crypto/rand
	return nil
}

func (s *State) random() gameplayRandom {
	if s.testRandom != nil {
		return s.testRandom
	}
	if s.effects.active {
		if s.turnRandom.source == nil {
			panic("turn RNG has no verified checkpoint or legacy seed")
		}
		return s.turnRandom
	}
	if s.commandRandom == nil {
		// Legacy command effects and draws are not an atomic unit. Keep
		// their process-local stream away from the durable turn stream.
		var seed [32]byte
		if _, err := cryptorand.Read(seed[:]); err != nil {
			panic(fmt.Sprintf("seed command RNG: %v", err))
		}
		source := rand.NewChaCha8(seed)
		s.commandRandom = simulationRandom{source: source, Rand: rand.New(source)} //nolint:gosec // game simulation only; credentials use crypto/rand
	}
	return s.commandRandom
}

// reportTime uses the engine clock for deterministic reports when supplied.
func (s *State) reportTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// doubleRand returns a uniform random float64 in [0, 1).
// Mirrors double_rand() in rand.c.
func (s *State) doubleRand() float64 {
	return s.random().Float64()
}

// intRand returns a random integer in [low, hi] inclusive.
// Mirrors int_rand() in rand.c.
func (s *State) intRand(low, hi int) int {
	if hi <= low {
		return low
	}
	return low + s.random().Intn(hi-low+1)
}

// roundRand rounds x to an integer stochastically: the fractional part is
// the probability of rounding up rather than down.
// Mirrors round_rand() in rand.c.
func (s *State) roundRand(x float64) int {
	if x < 0 {
		return int(x)
	}
	floor := int(x)
	if s.doubleRand() > x-float64(floor) {
		return floor
	}
	return floor + 1
}

// rposneg returns either -1 or 1 with equal probability.
// Mirrors rposneg() in rand.c.
func (s *State) rposneg() int {
	if s.random().Intn(2) == 0 {
		return -1
	}
	return 1
}

// randFloat returns a random float64 in [low, high].
func (s *State) randFloat(low, high float64) float64 {
	return low + s.random().Float64()*(high-low)
}

// success returns true with the given percent chance (0–100).
// Mirrors the success() macro in vars.h.
func (s *State) success(percent int) bool {
	if percent <= 0 {
		return false
	}
	if percent >= 100 {
		return true
	}
	return s.intRand(1, 100) <= percent
}
