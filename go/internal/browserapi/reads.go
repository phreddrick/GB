// Package browserapi describes the additional private browser read routes
// shared by the loopback adapter and the dedicated game listener.
package browserapi

import (
	"net/http"
	"strconv"

	"github.com/phreddrick/GB/go/internal/model"
)

const (
	ShipDetailsHeader     = "X-GB-Ship-Details"
	SectorCiviliansHeader = "X-GB-Sector-Civilians"
	ShipRoutesHeader      = "X-GB-Ship-Routes"
	StarOrbitHeader       = "X-GB-Star-Orbit-Ships"
	ProbeOrdersHeader     = "X-GB-Probe-Orders"
	ProbeFuelHeader       = "X-GB-Probe-Fuel"
	MapOrdersHeader       = "X-GB-Map-Orders"
	MapShipsHeader        = "X-GB-Map-Ships"
	SettlementsHeader     = "X-GB-Star-Settlements"
	StarNamesHeader       = "X-GB-Unexplored-Names"
	UnexploredHeader      = "X-GB-Unexplored-Positions"
	SystemHazardsHeader   = "X-GB-System-Hazards"
	OrbitNamesHeader      = "X-GB-Orbit-Names"
	OrbitTypesHeader      = "X-GB-Orbit-Types"
	Chart                 = "/api/v1/me/systems"
	System                = Chart + "/{system}"
	Surface               = System + "/planets/{orbit}/surface"
	HomeSurface           = "/api/v1/me/home-system/planets/{orbit}/surface"
	Help                  = "/api/v1/me/help"
	Topic                 = Help + "/{topic}"
	ShipTypesTopic        = "ship-types"
	PlanetBuildTypesTopic = "planet-build-types"
	Completion            = "/api/v1/me/completion"
)

func ReadPatterns() []string {
	return []string{Chart, System, Surface, HomeSurface, Help, Topic, Completion}
}

// Validate captured path segments before they can select a resource or be
// forwarded to the fixed loopback upstream.
func ValidPath(r *http.Request) bool {
	if r.URL.EscapedPath() != r.URL.Path {
		return false
	}
	for _, p := range []struct {
		name     string
		min, max int
	}{{"system", 0, model.NumStars - 1}, {"orbit", 1, model.MaxPlanets}} {
		if v := r.PathValue(p.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || strconv.Itoa(n) != v || n < p.min || n > p.max {
				return false
			}
		}
	}
	t := r.PathValue("topic")
	if t == ShipTypesTopic || t == PlanetBuildTypesTopic {
		return true
	}
	if len(t) > 32 {
		return false
	}
	for _, c := range t {
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}
