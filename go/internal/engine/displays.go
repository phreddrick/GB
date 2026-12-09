package engine

// Browser projections contain display values only; no underlying game records.
type KnownStar struct {
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

type UniverseView struct {
	Stars []KnownStar `json:"stars"`
}

type RaceProfile struct {
	Player            int     `json:"player"`
	Name              string  `json:"name"`
	Tech              float64 `json:"tech"`
	Morale            int64   `json:"morale,string"`
	ControlledPlanets uint16  `json:"controlled_planets"`
	Fighters          uint8   `json:"fighters"`
	Metabolism        float64 `json:"metabolism"`
	Mass              float64 `json:"mass"`
}
