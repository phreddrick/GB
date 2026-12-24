// Seed the Chrome suite's offline copy of its two-player disposable world.
package main

import (
	"log"
	"os"

	"github.com/phreddrick/GB/go/internal/db"
	"github.com/phreddrick/GB/go/internal/model"
)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	probes := len(os.Args) == 2 && os.Args[1] == "probes"
	// Run from the fixture directory, on its copied world only.
	_, err := os.Stat("browser-ships.db")
	check(err)
	s, err := db.Open("browser-ships.db")
	check(err)
	count, err := s.NumShips()
	check(err)
	r, err := s.GetRace(2)
	check(err)
	if count != 2 || r == nil || r.God || r.Name != "Vesper" {
		log.Fatal("expected the enrolled browser fixture")
	}
	home, err := s.GetShip(r.GovShip)
	check(err)
	planet, err := s.GetPlanet(home.StOrbits, home.PNumOrbits)
	check(err)
	// Add a second known destination to this disposable world only.
	targetIndex := uint8(0)
	if home.PNumOrbits == 0 {
		targetIndex = 1
	}
	target, err := s.GetPlanet(home.StOrbits, targetIndex)
	check(err)
	target.Info[1].Explored = true
	if !probes {
		target.Conditions[model.AtmosToxic] = 100
	}
	check(s.PutPlanet(target))
	sd, err := s.GetStarData()
	check(err)
	sh := model.Ship{Number: 3, Owner: 2, Race: 2, Type: model.StypeShuttle, Name: "Skylark", Alive: true, Active: true,
		Docked: true, WhatOrbits: model.LevelPlan, WhatDest: model.LevelPlan,
		StOrbits: home.StOrbits, DestStar: home.StOrbits, PNumOrbits: home.PNumOrbits, DestPNum: home.PNumOrbits,
		XPos: home.XPos, YPos: home.YPos, LandX: home.LandX, LandY: home.LandY,
		Mass: 5, BaseMass: 3, Popn: 2, Fuel: 80, MaxFuel: 100, MaxSpeed: 4, NextShip: planet.Ships}
	if !probes {
		sh.MaxCrew = 10
		// Fund one ordinary planet-built Probe in this disposable player world.
		planet.Info[1].Resource = 24
		r.Tech = max(r.Tech, float64(model.Shipdata[model.OtypeProbe][model.AbilTech]))
		check(s.PutRace(r))
		// Give the two explored planets colliding prefixes in orbit order.
		star, err := s.GetStar(home.StOrbits)
		check(err)
		star.NovaStage = 13
		star.PlanetNames[min(home.PNumOrbits, targetIndex)] = "Arcadia"
		star.PlanetNames[max(home.PNumOrbits, targetIndex)] = "Arc"
		check(s.PutStar(star))
	}
	if probes {
		sh.Name, sh.Type, sh.Docked, sh.Popn = "Survey Probe", model.OtypeProbe, false, 0
		sh.WhatDest, sh.Fuel = model.LevelUniv, 0
		planet.Info[1].Fuel = 20
		star, err := s.GetStar(home.StOrbits)
		check(err)
		star.AP[1] = 10
		check(s.PutStar(star))
	}
	check(s.PutShip(&sh))
	planet.Ships = sh.Number
	check(s.PutPlanet(planet))
	sh.Number, sh.Name, sh.Docked, sh.Speed = 4, "Far Scout", false, 2
	sh.WhatOrbits, sh.WhatDest, sh.XPos, sh.YPos = model.LevelUniv, model.LevelStar, 14200.25, -12700.5
	if sd.NumStars != 2 || home.StOrbits > 1 {
		log.Fatal("expected two stars")
	}
	sh.DestStar = 1 - home.StOrbits
	if probes {
		// Place the deep-space scout just outside its target's center so a
		// single real segment discovers the other star in this two-star fixture.
		other, err := s.GetStar(sh.DestStar)
		check(err)
		if other == nil || other.IsExplored(r.PlayerNum) {
			log.Fatal("expected an unexplored scout target")
		}
		sh.Name, sh.WhatDest, sh.Fuel = "Scout Probe", model.LevelUniv, 80
		sh.XPos, sh.YPos = other.XPos+1, other.YPos
	}
	sh.NextShip, sd.Ships = sd.Ships, sh.Number
	check(s.PutShip(&sh))
	check(s.PutStarData(sd))
	check(s.Close())
}
