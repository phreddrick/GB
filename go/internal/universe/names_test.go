package universe

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func TestClassicAssetsAndOverrideValidation(t *testing.T) {
	// Pin the bytes of the canonical source lists. The Go module's tests
	// also run in reduced checkouts without source/. The hosted image gate
	// independently compares the packaged files against source/.
	defaultsFS := defaultLists()
	for _, tc := range []struct{ file, sha string }{
		{"star.list", "d28fd06f33434aff6e73de92efec96cf6c332693cebb71040bb63271b85a847a"},
		{"planet.list", "958ec9f683206b164bffed0a3a54f708a74cb06b19c13056f3644466964e71e8"},
	} {
		content, err := fs.ReadFile(defaultsFS, tc.file)
		if err != nil {
			t.Fatalf("read default %s: %v", tc.file, err)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(content)); got != tc.sha {
			t.Errorf("classic %s SHA-256 = %s, want %s", tc.file, got, tc.sha)
		}
	}
	good, err := readNames(strings.NewReader("  Alpha\r\n\nR'lyeh \nX-1\nA_B"))
	if err != nil || !slices.Equal(good, []string{"Alpha", "R'lyeh", "X-1", "A_B"}) {
		t.Fatal(good, err)
	}
	for _, bad := range []string{"", " \r\n", "A\na", "Mars/Moon", "Moon Base", "..", "-d", "#1", "*", "1", "Star-10", "PLANET-0001", "Hi\x00", strings.Repeat("a", 18), strings.Repeat(" ", maxListBytes) + "A"} {
		if _, err := readNames(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted malformed list of length %d", len(bad))
		}
	}
	if err := ValidateNames(make([]string, maxNames+1)); err == nil {
		t.Error("accepted oversized array")
	}
	// Operator values bypass the default file for this category only.
	defaults := fstest.MapFS{}
	if _, err := namePool(defaults, "star.list", nil); err == nil {
		t.Error("missing packaged default accepted")
	}
	if names, err := namePool(defaults, "star.list", good); err != nil || !slices.Equal(names, good) {
		t.Error(names, err)
	}
}

func TestNamedGenerationStreams(t *testing.T) {
	p := Params{Stars: 8, MinPlanets: 2, MaxPlanets: 4}
	const seed = 752
	numeric, err := Generate(p, seed)
	if err != nil {
		t.Fatal(err)
	}
	classic, err := generateNamed(p, seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []struct{ stars, planets []string }{{nil, nil}, {[]string{"Listed"}, nil}, {nil, []string{"Listed"}}, {[]string{"Listing", "List"}, []string{"Bright", "Bri"}}} {
		p.StarNames, p.PlanetNames = args.stars, args.planets
		u, err := generateNamed(p, seed)
		if err != nil {
			t.Fatal(err)
		}
		repeated, err := generateNamed(p, seed)
		if err != nil || digest(t, u) != digest(t, repeated) {
			t.Fatal("non-deterministic names", err)
		}
		for i, st := range u.Stars {
			if args.stars == nil && st.Name != classic.Stars[i].Name {
				t.Fatal("planet overrides changed star names")
			}
			if args.planets == nil && st.PlanetNames != classic.Stars[i].PlanetNames {
				t.Fatal("star overrides changed planet names")
			}
			st.Name, st.PlanetNames = numeric.Stars[i].Name, numeric.Stars[i].PlanetNames
		}
		if !reflect.DeepEqual(u, numeric) {
			t.Fatal("names changed the physical universe")
		}
	}
	p.StarNames, p.PlanetNames = nil, nil
	other, _ := generateNamed(p, seed+1)
	if classic.Stars[0].Name == other.Stars[0].Name && classic.Stars[0].PlanetNames == other.Stars[0].PlanetNames {
		t.Error("naming ignored the seed")
	}
}

func TestFullSizedNameAllocation(t *testing.T) {
	// Check the full-sized allocation without allocating thousands of sector maps.
	for _, tc := range []struct {
		file, kind string
		count      int
	}{{"star.list", "Star", model.NumStars - 1}, {"planet.list", "Planet", maxNames}} {
		pool, err := namePool(defaultLists(), tc.file, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, inputs := range [][]string{pool, {"One"}} {
			names := allocateNames(inputs, tc.count, tc.kind, 41)
			seen := map[string]bool{}
			for i, n := range names {
				k := strings.ToLower(n)
				if seen[k] || !placeName.MatchString(n) {
					t.Fatal("duplicate or invalid", n)
				}
				if i >= len(inputs) && n != fmt.Sprintf("%s-%04d", tc.kind, i+1) {
					t.Fatal("fallback", n)
				}
				seen[k] = true
			}
		}
	}
	siblings := []string{"Helle", "hell", "HEL", "Unrelated", "Planetary", "Planet"}
	prefixOrder(siblings)
	for i, n := range siblings {
		for _, earlier := range siblings[:i] {
			if strings.HasPrefix(strings.ToLower(earlier), strings.ToLower(n)) {
				t.Fatal("shadowed", n)
			}
		}
	}
}

func TestNamedInitPersistsAndRefusesReinit(t *testing.T) {
	p := Params{Stars: 3, MinPlanets: 2, MaxPlanets: 2, StarNames: []string{"Aurora"}, PlanetNames: []string{"Dawn"}}
	path := filepath.Join(t.TempDir(), "test.db")
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	record, err := InitNamed(store, p, 42, "test", time.Now())
	if err != nil || record.Generator != "makeuniv-go/2" {
		t.Fatal(record, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err = InitNamed(store, Params{StarNames: []string{".."}}, 333, "test", time.Now()); !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatal(err)
	}
	want, err := generateNamed(p, 42)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range want.Stars {
		got, err := store.GetStar(w.Number)
		if err != nil || got.Name != w.Name || got.PlanetNames != w.PlanetNames {
			t.Fatal(got, err)
		}
	}
}
