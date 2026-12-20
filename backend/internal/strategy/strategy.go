// Package strategy holds deterministic trading strategies. A strategy looks
// at complete bars and returns an Evaluation with every check it made, so each
// decision can be explained and reproduced. Strategies never place orders.
package strategy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// Action is what a strategy proposes.
type Action string

const (
	ActionNone      Action = "NONE"
	ActionEnterLong Action = "ENTER_LONG"
	ActionExitLong  Action = "EXIT_LONG"
)

// Input is the data a strategy evaluates.
type Input struct {
	Symbol  string
	Bars    []market.Bar // complete bars, chronological, may span several sessions
	Session market.Session
	Now     time.Time
}

// Check is one named rule and whether it passed.
type Check struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

// Evaluation is a strategy's verdict on the latest bar.
type Evaluation struct {
	Symbol     string             `json:"symbol"`
	BarStart   time.Time          `json:"bar_start,omitzero"`
	Price      float64            `json:"price"`
	Action     Action             `json:"action"`
	Score      float64            `json:"score"` // 0..1, higher = stronger setup
	Stop       float64            `json:"stop,omitempty"`
	Target     float64            `json:"target,omitempty"`
	Indicators map[string]float64 `json:"indicators"`
	Entry      []Check            `json:"entry_checks"`
	Exit       []Check            `json:"exit_checks"`
	Note       string             `json:"note,omitempty"` // why nothing could be evaluated
}

// Strategy is a deterministic signal generator.
type Strategy interface {
	ID() string
	Name() string
	Description() string
	Version() int
	// Params returns the current parameters (JSON-serialisable struct).
	Params() any
	// ParamsHash identifies the parameter set for reproducibility.
	ParamsHash() string
	// WarmupBars is the minimum history needed for a meaningful evaluation.
	WarmupBars() int
	Evaluate(in Input) Evaluation
}

func hashJSON(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}
