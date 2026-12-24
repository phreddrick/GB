package engine

type MapOptions struct {
	Unexplored, StarNames, Settlements, OrbitTypes, OrbitNames, Ships, Orders, ProbeOrders, ProbeFuel, StarOrbit, ShipRoutes, ShipDetails, SectorCivilians, SystemHazards bool
}

type MapNavigation struct {
	Probe *MapProbeNavigation `json:"probe,omitempty"`
	Key   string              `json:"key"`
	Speed uint8               `json:"speed"`
}

type MapProbeNavigation struct {
	Mode      string `json:"mode"`
	CanScout  bool   `json:"can_scout"`
	CanSurvey bool   `json:"can_survey"`
	FuelState string `json:"fuel_state,omitempty"`
	RefuelAt  string `json:"refuel_at,omitempty"`
}

// ShipDetails is the selected ship's read-only max report.
type ShipDetails struct {
	Fuel           float64 `json:"fuel"`
	MaxFuel        uint16  `json:"max_fuel"`
	Resources      uint16  `json:"resources"`
	MaxResources   int     `json:"max_resources"`
	Destruct       uint16  `json:"destruct"`
	MaxDestruct    int     `json:"max_destruct"`
	Crew           uint16  `json:"crew"`
	MaxCrew        uint16  `json:"max_crew"`
	Troops         uint16  `json:"troops"`
	Hangar         uint16  `json:"hangar"`
	MaxHangar      uint16  `json:"max_hangar"`
	Speed          uint8   `json:"speed"`
	MaxSpeed       uint16  `json:"max_speed"`
	Damage         uint8   `json:"damage"`
	Mass           float64 `json:"mass"`
	Crystals       uint16  `json:"crystals"`
	MountedCrystal bool    `json:"mounted_crystal"`
}

type MapShip struct {
	Details    *ShipDetails   `json:"details,omitempty"`
	Navigation *MapNavigation `json:"navigation,omitempty"`
	Number     uint32         `json:"number"`
	Name       string         `json:"name"`
	Type       string         `json:"type"`
}

type RouteEndpoint struct {
	StarPosition
	Label string `json:"label"`
}

type InterstellarShip struct {
	Destination *RouteEndpoint `json:"destination,omitempty"`
	MapShip
	StarPosition
}

// The chart uses the game's stable star number; orbit numbers are one-based.
type SystemChart struct {
	Interstellar []InterstellarShip `json:"interstellar,omitempty"`
	Stars        []ChartStar        `json:"stars"`
	Unexplored   []UnexploredStar   `json:"unexplored,omitzero"`
}

type StarPosition struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// UnexploredStar carries no navigation identity. The name is a chart-only opt-in.
type UnexploredStar struct {
	StarPosition
	Name string `json:"name,omitempty"`
}

type ChartStar struct {
	KnownStar
	ID      int   `json:"id"`
	Settled *bool `json:"settled,omitempty"`
}

type SystemMap struct {
	NovaStage *uint8    `json:"nova_stage,omitempty"`
	StarOrbit []MapShip `json:"star_orbit,omitempty"`
	ID        int       `json:"id"`
	Name      string    `json:"name"`
	Planets   []Orbit   `json:"planets"`
}

type Orbit struct {
	// For a valid unexplored planet, distinguish an unnamed orbit from a missing record.
	Name  *string `json:"name,omitempty"`
	Orbit int     `json:"orbit"`
	// Type is opt-in. Known details still require planet exploration.
	Type  string         `json:"type,omitempty"`
	Known *PlanetDetails `json:"known"`
}

type PlanetDetails struct {
	ToxicSectorRisk     bool      `json:"toxic_sector_risk,omitempty"`
	CivilianSupportRisk bool      `json:"civilian_support_risk,omitempty"`
	Orbiting            []MapShip `json:"orbiting,omitempty"`
	Name                string    `json:"name"`
	Type                string    `json:"type"`
	X                   float64   `json:"x"`
	Y                   float64   `json:"y"`
}

type SurfaceMap struct {
	Orbiting []MapShip      `json:"orbiting,omitzero"`
	System   int            `json:"system"`
	Star     string         `json:"star"`
	Planet   string         `json:"planet"`
	Orbit    int            `json:"orbit"`
	Width    int            `json:"width"`
	Height   int            `json:"height"`
	Sectors  []SurfaceCell  `json:"sectors"`
	Ships    []LandedShip   `json:"ships"`
	Holdings SurveyHoldings `json:"holdings"`
}

type SurfaceCell struct {
	SurveySector
	Controlled         bool    `json:"controlled"`
	CivilianPopulation *uint16 `json:"civilian_population,omitempty"`
}

type LandedShip struct {
	Details *ShipDetails `json:"details,omitempty"`
	Number  uint32       `json:"number"`
	Name    string       `json:"name"`
	Type    string       `json:"type"`
	X       int          `json:"x"`
	Y       int          `json:"y"`
}

type BrowserHelp struct {
	Commands  []string       `json:"commands"`
	Topic     *CommandTopic  `json:"topic"`
	ShipTypes []ShipTypeHelp `json:"ship_types,omitempty"`
}

type ShipTypeHelp struct {
	Letter  string `json:"letter"`
	Name    string `json:"name"`
	Details string `json:"details"`
}

type CommandTopic struct {
	Name    string   `json:"name"`
	Usage   string   `json:"usage"`
	Details string   `json:"details"`
	Aliases []string `json:"aliases"`
	Example string   `json:"example"`
	Notes   string   `json:"notes"`
}
