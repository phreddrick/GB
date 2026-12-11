package engine

// The chart uses the game's stable star number; orbit numbers are one-based.
type SystemChart struct {
	Stars []ChartStar `json:"stars"`
}

type ChartStar struct {
	KnownStar
	ID int `json:"id"`
}

type SystemMap struct {
	ID      int     `json:"id"`
	Name    string  `json:"name"`
	Planets []Orbit `json:"planets"`
}

type Orbit struct {
	Orbit int `json:"orbit"`
	// Type is opt-in. Known details still require planet exploration.
	Type  string         `json:"type,omitempty"`
	Known *PlanetDetails `json:"known"`
}

type PlanetDetails struct {
	Name string  `json:"name"`
	Type string  `json:"type"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
}

type SurfaceMap struct {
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
	Controlled bool `json:"controlled"`
}

type LandedShip struct {
	Number uint32 `json:"number"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
}

type BrowserHelp struct {
	Commands []string      `json:"commands"`
	Topic    *CommandTopic `json:"topic"`
}

type CommandTopic struct {
	Name    string   `json:"name"`
	Usage   string   `json:"usage"`
	Details string   `json:"details"`
	Aliases []string `json:"aliases"`
	Example string   `json:"example"`
	Notes   string   `json:"notes"`
}
