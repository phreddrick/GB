package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/phreddrick/GB/go/internal/db"
)

func TestMakeunivRefusesInitializedDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "gb.db")
	devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = devnull.Close() }()

	if code := run([]string{"-db", dbPath, "-s", "4", "-l", "1", "-m", "2", "-seed", "99"}, devnull, devnull); code != 0 {
		t.Fatalf("first run exit %d", code)
	}
	if code := run([]string{"-db", dbPath, "-s", "4", "-l", "1", "-m", "2", "-seed", "100"}, devnull, devnull); code != 3 {
		t.Fatalf("second run must refuse with exit 3, got %d", code)
	}
	if code := run([]string{"-db", dbPath, "-skip-if-initialized"}, devnull, devnull); code != 0 {
		t.Fatalf("-skip-if-initialized must exit 0, got %d", code)
	}
	store, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	rec, err := store.GetUniverseRecord()
	if err != nil || rec == nil || rec.Seed != 99 || rec.Stars != 4 || rec.Tool != "makeuniv" {
		t.Fatalf("record after refusals = %+v err=%v", rec, err)
	}
	if code := run([]string{"-db", dbPath, "-s", "300"}, devnull, devnull); code != 1 {
		t.Fatalf("bad params must exit 1, got %d", code)
	}
}

func TestStandaloneNamedAndLegacyWorlds(t *testing.T) {
	dir := t.TempDir()
	list := filepath.Join(dir, "planets")
	if err := os.WriteFile(list, []byte("O'Brien\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "world.db")
		args := []string{"-db", path, "-s", "2", "-l", "1", "-m", "1", "-seed", "7", "--planlist", list}
		if legacy {
			args = append(args, "--legacy-names")
		}
		if code := run(args, os.Stdout, os.Stderr); code != 0 {
			t.Fatal("generation", code)
		}
		if code := run([]string{"-db", path, "-skip-if-initialized", "--starlist", list + ".missing"}, os.Stdout, os.Stderr); code != 0 {
			t.Fatal("existing DB read list", code)
		}
		store, err := db.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		a, err := store.GetStar(0)
		if err != nil {
			t.Fatal(err)
		}
		b, err := store.GetStar(1)
		if err != nil {
			t.Fatal(err)
		}
		if a.PlanetNames[0] != "O'Brien" {
			t.Fatal("missing override", a.Name, a.PlanetNames)
		}
		if legacy {
			if a.Name != "Star-1" || b.PlanetNames[0] != "1" {
				t.Fatal("legacy", a, b)
			}
		} else if a.Name == "Star-1" || b.PlanetNames[0] != "Planet-0002" {
			t.Fatal("named", a, b)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
