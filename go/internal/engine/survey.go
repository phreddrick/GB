package engine

import "errors"

// ErrSurveyNotFound deliberately covers all unavailable or invisible orbits.
var ErrSurveyNotFound = errors.New("survey not found")

type PlanetSurvey struct {
	Star     string         `json:"star"`
	Planet   string         `json:"planet"`
	Orbit    int            `json:"orbit"`
	Width    int            `json:"width"`
	Height   int            `json:"height"`
	Sectors  []SurveySector `json:"sectors"`
	Holdings SurveyHoldings `json:"holdings"`
}

type SurveySector struct {
	X       int    `json:"x"`
	Y       int    `json:"y"`
	Terrain string `json:"terrain"`
}

type SurveyHoldings struct {
	Population uint32 `json:"population"`
	Troops     uint32 `json:"troops"`
	Resources  uint16 `json:"resources"`
}
