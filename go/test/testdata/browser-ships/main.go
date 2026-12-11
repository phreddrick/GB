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
	sd, err := s.GetStarData()
	check(err)
	sh := model.Ship{Number: 3, Owner: 2, Race: 2, Type: model.StypeShuttle, Name: "Skylark", Alive: true, Active: true,
		Docked: true, WhatOrbits: model.LevelPlan, WhatDest: model.LevelPlan,
		StOrbits: home.StOrbits, DestStar: home.StOrbits, PNumOrbits: home.PNumOrbits, DestPNum: home.PNumOrbits,
		XPos: home.XPos, YPos: home.YPos, LandX: home.LandX, LandY: home.LandY,
		Mass: 5, BaseMass: 3, Popn: 2, Fuel: 80, MaxFuel: 100, MaxSpeed: 4, NextShip: planet.Ships}
	check(s.PutShip(&sh))
	planet.Ships = sh.Number
	check(s.PutPlanet(planet))
	sh.Number, sh.Name, sh.Docked, sh.Speed = 4, "Far Scout", false, 2
	sh.WhatOrbits, sh.WhatDest, sh.XPos, sh.YPos = model.LevelUniv, model.LevelStar, 14200.25, -12700.5
	sh.NextShip, sd.Ships = sd.Ships, sh.Number
	check(s.PutShip(&sh))
	check(s.PutStarData(sd))
	check(s.Close())
}
