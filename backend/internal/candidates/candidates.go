// Package candidates is the shared contract between the sources that
// propose strategy changes (the parameter tuner and the AI strategy lab) and
// the autopilot that evaluates and promotes them. A candidate is always
// data (parameters or a declarative rule spec), never code.
package candidates

import (
	"context"
	"encoding/json"
	"time"
)

// Kind says what a candidate changes.
type Kind string

const (
	// KindParams changes the parameters of an existing strategy.
	KindParams Kind = "params"
	// KindRules adds or replaces a declarative rule-based strategy
	// (internal/rules). The spec is validated before it is ever run.
	KindRules Kind = "rules"
)

// Candidate is one proposed change.
type Candidate struct {
	ID         string          `json:"id"`
	Kind       Kind            `json:"kind"`
	StrategyID string          `json:"strategy_id"`         // existing strategy (params) or the rule strategy's ID
	Params     map[string]any  `json:"params,omitempty"`    // KindParams
	RuleSpec   json.RawMessage `json:"rule_spec,omitempty"` // KindRules
	Source     string          `json:"source"`              // e.g. "tuner:grid", "tuner:ai", "lab:ai"
	Model      string          `json:"model,omitempty"`     // local model that proposed it, if any
	Rationale  string          `json:"rationale,omitempty"` // the proposer's explanation (untrusted text)
	CreatedAt  time.Time       `json:"created_at"`
}

// History is what a source may look at when proposing: summaries only,
// never credentials or account identifiers.
type History struct {
	From, To   string                    // exchange dates covered by stored bars
	Symbols    []string                  // symbols with stored history
	Strategies map[string]map[string]any // current params by strategy ID
	Summary    string                    // short text summary of recent backtests and live results
}

// Source proposes candidates.
type Source interface {
	Name() string
	Propose(ctx context.Context, h History, max int) ([]Candidate, error)
}
