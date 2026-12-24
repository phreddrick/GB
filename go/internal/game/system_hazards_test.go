package game

import (
	"errors"
	"testing"
	"time"

	"github.com/phreddrick/GB/go/internal/engine"
	"github.com/phreddrick/GB/go/internal/model"
	gbnet "github.com/phreddrick/GB/go/internal/net"
)

func TestSystemHazardsAreCurrentAndPlayerScoped(t *testing.T) {
	s, _, cfg := newTestEngine(t, true)
	const threshold = 42
	var owner, neighbor gbnet.Identity
	onActor(t, s, func() {
		cfg.EnvirDamageTox = threshold
		s.races[1] = fixtureRace(t, 2, "Neighbor", "fixture")
		for i, id := range []*gbnet.Identity{&owner, &neighbor} {
			r := s.races[i]
			*id = gbnet.Identity{PlayerNum: i + 1, Revision: authRevision(r, 0, false), ExpiresAt: s.now().Add(time.Hour).Unix()}
		}
		st := s.stars[0]
		st.Explored = 0
		st.SetExplored(1)
		st.NovaStage = 13
		p := s.planet(0, 0)
		p.Info[0].Explored = true
		p.Info[1].Explored = false
		p.Conditions[model.AtmosToxic] = threshold + 1
		p.Sectors[0] = model.Sector{Owner: 1, Popn: 3, Fert: 0, Condition: model.SectorLand}
	})
	opts := engine.MapOptions{SystemHazards: true}
	read := func(id gbnet.Identity, opts engine.MapOptions) engine.SystemMap {
		t.Helper()
		got, err := s.SystemMap(t.Context(), id, 0, opts)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if _, err := s.SystemMap(t.Context(), neighbor, 0, opts); !errors.Is(err, engine.ErrSurveyNotFound) {
		t.Fatalf("unexplored star: %v", err)
	}
	legacy := read(owner, engine.MapOptions{})
	if legacy.NovaStage != nil || legacy.Planets[0].Known.ToxicSectorRisk || legacy.Planets[0].Known.CivilianSupportRisk {
		t.Fatal("unrequested hazard fields")
	}
	active := read(owner, opts)
	if active.NovaStage == nil || *active.NovaStage != 13 || !active.Planets[0].Known.ToxicSectorRisk || active.Planets[0].Known.CivilianSupportRisk {
		t.Fatal("nova, toxic sector rule and suspended population production")
	}
	onActor(t, s, func() { s.stars[0].SetExplored(2) })
	hidden := read(neighbor, opts)
	if hidden.NovaStage == nil || *hidden.NovaStage != 13 || hidden.Planets[0].Known != nil {
		t.Fatal("unexplored planet disclosed environmental or population information")
	}
	onActor(t, s, func() {
		s.stars[0].NovaStage = 0
		p := s.planet(0, 0)
		p.Info[1].Explored = true
		p.Conditions[model.AtmosToxic] = threshold
	})
	clear := read(owner, opts)
	if *clear.NovaStage != 0 || *active.NovaStage != 13 || clear.Planets[0].Known.ToxicSectorRisk || !clear.Planets[0].Known.CivilianSupportRisk {
		t.Fatal("inactive nova, independent snapshot, threshold equality or positive support pressure")
	}
	if read(neighbor, opts).Planets[0].Known.CivilianSupportRisk {
		t.Fatal("other race's population signaled")
	}
	onActor(t, s, func() {
		p := s.planet(0, 0)
		p.Conditions = s.races[0].Conditions
		s.races[0].Likes[model.SectorLand] = 1
		sec := &p.Sectors[0]
		sec.Fert, sec.Eff = 3, 0 // with full compatibility this sector supports exactly three
	})
	if read(owner, opts).Planets[0].Known.CivilianSupportRisk {
		t.Fatal("civilian population exactly at capacity signaled starvation")
	}
	onActor(t, s, func() { s.planet(0, 0).Sectors[0].Popn = 0 })
	if read(owner, opts).Planets[0].Known.CivilianSupportRisk {
		t.Fatal("empty sector signaled starvation")
	}
	stale := owner
	stale.Revision = ""
	if _, err := s.SystemMap(t.Context(), stale, 0, opts); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("stale session: %v", err)
	}
}
