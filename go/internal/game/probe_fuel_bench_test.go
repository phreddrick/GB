package game

import (
	"testing"

	"github.com/phreddrick/GB/go/internal/config"
	"github.com/phreddrick/GB/go/internal/model"
)

// BenchmarkProbeRefuelSearch isolates route planning from world persistence.
// Both cases have 100 explored six-colony systems, with no other races needed.
func BenchmarkProbeRefuelSearch(b *testing.B) {
	for _, tc := range []struct {
		name     string
		startX   float64
		damage   uint8
		wantStop bool
	}{
		{"affirmative", 0, 0, true},
		{"damaged_deep_space", -1000000, 99, false},
		{"damaged_near_system", -12000, 99, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s := &State{cfg: config.Default(), stars: make([]*model.Star, 100), planets: make(map[uint8]map[uint8]*model.Planet)}
			for i := range s.stars {
				st := &model.Star{Number: uint8(i), NumPlanets: 6, XPos: float64(i * 16000), Gravity: 1}
				st.SetExplored(1)
				st.AP[0] = 10
				s.stars[i] = st
				s.planets[uint8(i)] = make(map[uint8]*model.Planet)
				for n := uint8(0); n < st.NumPlanets; n++ {
					p := newTurnPhaseFixture("bench").planet
					p.StarNum, p.PlanetNum = st.Number, n
					p.XPos = float64(12 + n*36)
					p.Info[0].Fuel = 100
					s.planets[uint8(i)][n] = p
				}
			}
			p := autoProbe(1, model.LevelUniv, tc.startX, 1)
			p.Damage = tc.damage
			p.Mass = s.getMass(p) + p.Fuel*s.cfg.MassFuel
			race := &model.Race{PlayerNum: 1}
			s.races = make([]*model.Race, model.MaxPlayers)
			s.races[0] = race
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				_, ok := s.findProbeRefuelStop(probeFlight{ship: *p}, race)
				if ok != tc.wantStop {
					b.Fatal("benchmark lost its route witness")
				}
			}
		})
	}
}
