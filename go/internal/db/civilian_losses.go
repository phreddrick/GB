package db

import (
	"fmt"
	"time"
)

// One private meta slot per full update, overwritten even for a quiet update.
// Segments and shutdown commits neither append to nor age the journal.
const civilianLossUpdates = 336

func CivilianLossKey(turn int) []byte {
	return []byte(fmt.Sprintf("civilian-loss/v1/%03d", turn%civilianLossUpdates))
}

type LossCounts struct {
	Events    int64 `json:"events"`
	Civilians int64 `json:"civilians_lost"`
	Control   int64 `json:"control_losses"`
}

type SectorLoss struct {
	X           int    `json:"x"`
	Y           int    `json:"y"`
	Before      uint16 `json:"before"`
	After       uint16 `json:"after"`
	ControlLost bool   `json:"control_lost"`
	// Nova stage, toxicity or local support at the rule, depending on Cause.
	RuleValue int `json:"rule_value"`
}

type LossLocation struct {
	Star   uint8  `json:"star"`
	Planet uint8  `json:"planet"`
	Player uint8  `json:"player"`
	Cause  string `json:"cause"`
}

type CivilianLossGroup struct {
	LossLocation
	LossCounts
	Samples []SectorLoss `json:"samples"`
}

type CivilianLosses struct {
	Groups  []CivilianLossGroup `json:"groups,omitempty"`
	Omitted LossCounts          `json:"omitted"`
}

type CivilianLossRecord struct {
	Turn      int       `json:"turn"`
	Segment   int       `json:"segment"`
	CommitSeq uint64    `json:"commit_seq"`
	WallTime  time.Time `json:"wall_time"`
	CivilianLosses
}
