package universe

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"regexp"
	"strings"

	"github.com/phreddrick/GB/go/internal/model"
)

const (
	maxNames     = (model.NumStars - 1) * model.MaxPlanets // one name per possible planet
	maxListBytes = 64 << 10
)

var placeName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9'_\-]{0,16}$`)
var fallbackName = regexp.MustCompile(`(?i)^(star|planet)-[0-9]+$`)

// ValidateNames checks one supplied pool. A nil slice means the operator omitted it.
func ValidateNames(names []string) error {
	if names == nil {
		return nil
	}
	if len(names) == 0 || len(names) > maxNames {
		return fmt.Errorf("expected 1..%d names", maxNames)
	}
	seen := make(map[string]bool, len(names))
	for i, name := range names {
		if !placeName.MatchString(name) || fallbackName.MatchString(name) {
			return fmt.Errorf("invalid or reserved place name at entry %d", i+1)
		}
		key := strings.ToLower(name)
		if seen[key] {
			return fmt.Errorf("duplicate place name at entry %d", i+1)
		}
		seen[key] = true
	}
	return nil
}

func readNames(r io.Reader) ([]string, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxListBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxListBytes {
		return nil, fmt.Errorf("list exceeds %d bytes", maxListBytes)
	}
	names := []string{}
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if name := string(bytes.TrimSpace(line)); name != "" {
			names = append(names, name)
		}
	}
	if err := ValidateNames(names); err != nil {
		return nil, err
	}
	return names, nil
}

// ReadNameFile is used by local command-line tools only.
func ReadNameFile(path string) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: explicit operator-local input
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readNames(f)
}

func namePool(defaults fs.FS, file string, supplied []string) ([]string, error) {
	if supplied != nil {
		return supplied, ValidateNames(supplied)
	}
	f, err := defaults.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readNames(f)
}

// Allocate names on independent streams after generating the numeric world.
// The legacy Generate/Init paths keep their original name-dependent RNG.
func generateNamed(p Params, seed int64) (*Universe, error) {
	defaults := defaultLists()
	stars, err := namePool(defaults, "star.list", p.StarNames)
	if err != nil {
		return nil, fmt.Errorf("star names: %w", err)
	}
	planets, err := namePool(defaults, "planet.list", p.PlanetNames)
	if err != nil {
		return nil, fmt.Errorf("planet names: %w", err)
	}
	p.StarNames, p.PlanetNames = nil, nil
	u, err := Generate(p, seed)
	if err != nil {
		return nil, err
	}
	starNames := allocateNames(stars, len(u.Stars), "Star", seed^0x53544152)
	planetNames := allocateNames(planets, len(u.Planets), "Planet", seed^0x504c414e4554)
	prefixOrder(starNames)
	for i, star := range u.Stars {
		star.Name = starNames[i]
		n := int(star.NumPlanets)
		prefixOrder(planetNames[:n])
		copy(star.PlanetNames[:n], planetNames[:n])
		planetNames = planetNames[n:]
	}
	return u, nil
}

func allocateNames(pool []string, count int, kind string, seed int64) []string {
	rng := rand.New(rand.NewSource(seed)) //nolint:gosec // G404: reproducible names, independent of physics
	order := rng.Perm(len(pool))
	names := make([]string, count)
	for i := range names {
		if i < len(order) {
			names[i] = pool[order[i]]
		} else {
			names[i] = fmt.Sprintf("%s-%04d", kind, i+1)
		}
	}
	return names
}

// The place parser takes the first case-insensitive prefix match. A shorter
// sibling must precede any name beginning with it, even for full-name input.
func prefixOrder(names []string) {
	for i := range names {
		for j := i + 1; j < len(names); j++ {
			if len(names[j]) < len(names[i]) && strings.EqualFold(names[i][:len(names[j])], names[j]) {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
}
