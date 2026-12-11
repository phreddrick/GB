package engine

import "errors"

// ErrSessionRevoked covers an expired or superseded player identity.
var ErrSessionRevoked = errors.New("session authority is no longer valid")

// HomeView is an owned, caller-specific projection. System is nil when the
// governor has no visible home assignment. Neither indexes nor model pointers
// are shared with the actor.
type HomeView struct {
	Race     string      `json:"race"`
	Governor int         `json:"governor"`
	System   *HomeSystem `json:"system"`
}

type HomeSystem struct {
	Name    string       `json:"name"`
	Planets []HomePlanet `json:"planets"`
	Ships   []HomeShip   `json:"ships"`
}

type HomePlanet struct {
	Type    string `json:"type,omitempty"`
	Orbit   int    `json:"orbit"` // one-based, matching the game's displayed orbit
	Name    string `json:"name"`
	Home    bool   `json:"home"`
	Sectors uint16 `json:"sectors"` // caller's controlled sectors only
}

type HomeShip struct {
	Number   uint32 `json:"number"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Location string `json:"location"`
}
