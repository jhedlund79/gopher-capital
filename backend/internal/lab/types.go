// Package lab is the AI strategy lab. It asks the local model (and a few
// built-in seeds) for declarative rule strategies (internal/rules), runs
// each candidate on the full stored history with a walk-forward
// in-sample / out-of-sample split, scores it, stores the result, and
// activates or retires rule strategies in the strategy registry. The model
// only proposes data; the rules compiler validates and interprets it, and
// every entry from an active rule strategy still passes the risk engine.
package lab

import (
	"errors"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/rules"
)

// Status is a rule strategy's lifecycle state.
type Status string

const (
	StatusCandidate Status = "candidate" // proposed (and maybe evaluated), not trading
	StatusActive    Status = "active"    // registered with the strategy manager
	StatusRetired   Status = "retired"   // was active, removed
	StatusRejected  Status = "rejected"  // failed the evaluation gates
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	switch s {
	case StatusCandidate, StatusActive, StatusRetired, StatusRejected:
		return true
	}
	return false
}

// Errors.
var (
	ErrNotFound      = errors.New("rule strategy not found")
	ErrRunNotFound   = errors.New("lab run not found")
	ErrBusy          = errors.New("a lab run is already in progress")
	ErrNotRunning    = errors.New("no lab run is in progress")
	ErrNoHistory     = errors.New("not enough stored history to evaluate a strategy: download history on the Backtesting page first")
	ErrNotEvaluated  = errors.New("the strategy has not been evaluated yet")
	ErrInvalidStatus = errors.New("this change is not allowed from the strategy's current status")
)

// Metrics is the compact result of one replay.
type Metrics struct {
	Trades           int         `json:"trades"`
	Wins             int         `json:"wins"`
	Losses           int         `json:"losses"`
	WinRate          float64     `json:"win_rate"`
	ProfitFactor     float64     `json:"profit_factor"`
	NetPnL           money.Cents `json:"net_pnl_cents"`
	ReturnPct        float64     `json:"return_pct"`
	Expectancy       money.Cents `json:"expectancy_cents"`
	MaxDrawdown      money.Cents `json:"max_drawdown_cents"`
	MaxDrawdownPct   float64     `json:"max_drawdown_pct"`
	Fees             money.Cents `json:"fees_cents"`
	Signals          int         `json:"signals"`
	EntriesRejected  int         `json:"entries_rejected"`
	BuyHoldReturnPct float64     `json:"buy_hold_return_pct"`
}

func metricsOf(m backtest.Metrics) Metrics {
	return Metrics{Trades: m.Trades, Wins: m.Wins, Losses: m.Losses, WinRate: m.WinRate, ProfitFactor: m.ProfitFactor,
		NetPnL: m.NetPnL, ReturnPct: m.ReturnPct, Expectancy: m.Expectancy, MaxDrawdown: m.MaxDrawdown,
		MaxDrawdownPct: m.MaxDrawdownPct, Fees: m.Fees, Signals: m.Signals, EntriesRejected: m.EntriesRejected,
		BuyHoldReturnPct: m.BuyHoldReturnPct}
}

// Segment is one side of the walk-forward split.
type Segment struct {
	RunID    string                 `json:"run_id"` // stored backtest run
	From     string                 `json:"from"`
	To       string                 `json:"to"`
	Sessions int                    `json:"sessions"`
	Metrics  Metrics                `json:"metrics"`
	Equity   []backtest.EquityPoint `json:"equity"` // at most 300 points
}

// Evaluation is a candidate's walk-forward result.
type Evaluation struct {
	StrategyID  string      `json:"strategy_id"`
	SpecHash    string      `json:"spec_hash"`
	Symbols     []string    `json:"symbols"`
	From        string      `json:"from"`
	To          string      `json:"to"`
	Feed        market.Feed `json:"feed"`
	OOSPct      int         `json:"oos_pct"`
	InSample    Segment     `json:"in_sample"`
	OutOfSample Segment     `json:"out_of_sample"`
	// Score ranks candidates (higher is better); Passed says whether every
	// gate held. Reasons lists failed gates (empty when Passed).
	Score       float64   `json:"score"`
	Passed      bool      `json:"passed"`
	Reasons     []string  `json:"reasons"`
	ScoreRule   string    `json:"score_rule"`
	Warnings    []string  `json:"warnings"`
	EvaluatedAt time.Time `json:"evaluated_at"`
	DurationMs  int64     `json:"duration_ms"`
}

// RuleStrategy is a stored rule strategy.
type RuleStrategy struct {
	ID           string      `json:"id"`
	SpecHash     string      `json:"spec_hash"`
	Name         string      `json:"name"`
	Spec         rules.Spec  `json:"spec"`
	Rules        []string    `json:"rules"` // plain English (Describe)
	Status       Status      `json:"status"`
	StatusReason string      `json:"status_reason,omitempty"`
	Source       string      `json:"source"`
	Model        string      `json:"model,omitempty"`
	Rationale    string      `json:"rationale,omitempty"`
	LabRunID     string      `json:"lab_run_id,omitempty"`
	Score        *float64    `json:"score"`
	Evaluation   *Evaluation `json:"evaluation,omitempty"`
	EvaluatedAt  *time.Time  `json:"evaluated_at,omitempty"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
	// Enabled is filled from the strategy registry (active strategies only).
	Enabled bool `json:"enabled"`
}

// Attempt is one model call in a lab run (kept for transparency).
type Attempt struct {
	N                int      `json:"n"`
	Model            string   `json:"model"`
	System           string   `json:"system"`
	Prompt           string   `json:"prompt"`
	Response         string   `json:"response"`
	Valid            int      `json:"valid"`  // specs that passed validation
	Errors           []string `json:"errors"` // validation or call errors
	LatencyMs        int64    `json:"latency_ms"`
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
}

// RunCandidate is what happened to one proposal in a run.
type RunCandidate struct {
	StrategyID string   `json:"strategy_id"`
	Name       string   `json:"name"`
	Source     string   `json:"source"`
	Outcome    string   `json:"outcome"` // evaluated | duplicate | failed | skipped
	Status     Status   `json:"status,omitempty"`
	Score      *float64 `json:"score,omitempty"`
	Passed     bool     `json:"passed"`
	Error      string   `json:"error,omitempty"`
}

// Run is one lab run.
type Run struct {
	ID         string         `json:"id"`
	Trigger    string         `json:"trigger"` // manual | autopilot | ...
	Status     string         `json:"status"`  // running | done | failed | cancelled
	StartedAt  time.Time      `json:"started_at"`
	FinishedAt *time.Time     `json:"finished_at,omitempty"`
	UseAI      bool           `json:"use_ai"`
	Model      string         `json:"model,omitempty"`
	Max        int            `json:"max"`
	Candidates []RunCandidate `json:"candidates"`
	Attempts   []Attempt      `json:"attempts,omitempty"`
	Notes      []string       `json:"notes"`
	Error      string         `json:"error,omitempty"`
	// Progress (while running).
	Step       string `json:"step,omitempty"`
	StepsDone  int    `json:"steps_done"`
	StepsTotal int    `json:"steps_total"`
}

// Summary drops the model transcripts (list view).
func (r Run) Summary() Run {
	r.Attempts = nil
	return r
}
