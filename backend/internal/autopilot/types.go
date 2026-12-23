// Package autopilot evaluates strategy candidates on the full stored
// history with a walk-forward split and promotes the winner automatically,
// without human approval, but only when every guardrail passes. After a
// promotion it watches the simulation and rolls back on underperformance
// or a drawdown breach. Every decision is stored, audited and alerted, and
// any promotion can be reverted with one call.
//
// The autopilot changes strategy parameters (and, through an Evaluator,
// strategy selection) only. Risk limits — the daily loss cap, the $5
// per-trade cap, exposure ≤ starting capital, position caps and the kill
// switch — are not reachable from here and are never tuned. The backtest
// numbers decide; the local AI may propose candidates and write the
// explanation, never the verdict.
package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Window is a replay range on stored history.
type Window struct {
	Symbols []string `json:"symbols"`
	From    string   `json:"from"` // exchange date, inclusive
	To      string   `json:"to"`   // inclusive
}

// Evaluator evaluates and applies candidates of the kinds it handles. The
// parameter evaluator (ParamsEvaluator) handles KindParams for built-in
// strategies; the AI strategy lab plugs in its own for KindRules.
type Evaluator interface {
	// Handles reports whether this evaluator owns the candidate.
	Handles(c candidates.Candidate) bool
	// Check validates a candidate before anything runs: bounds, the
	// per-cycle step limit (step is a fraction of each parameter's range),
	// spec validation. A non-nil error rejects the candidate.
	Check(ctx context.Context, c candidates.Candidate, step float64) error
	// Evaluate replays the live configuration with the candidate applied
	// on one window of stored history (never calling a model, never
	// touching the live book).
	Evaluate(ctx context.Context, c candidates.Candidate, w Window) (backtest.Metrics, error)
	// Apply makes the candidate live. before and after describe the state
	// it replaced and the state it set (JSON objects, shown as a diff).
	Apply(ctx context.Context, c candidates.Candidate) (before, after json.RawMessage, err error)
	// Restore puts back before. It returns ErrSuperseded, changing
	// nothing, when the live state is no longer after (someone changed it
	// since).
	Restore(ctx context.Context, c candidates.Candidate, before, after json.RawMessage) error
}

// Baseline replays the current live configuration on a window.
type Baseline func(ctx context.Context, w Window) (backtest.Metrics, error)

// ErrSuperseded is returned by Restore when the promoted state was already
// changed by something else.
var ErrSuperseded = errors.New("the promoted settings were changed since; nothing to restore")

// ErrBusy is returned when a cycle is already running.
var ErrBusy = errors.New("an autopilot run is already in progress")

// ErrNotFound is returned for an unknown change.
var ErrNotFound = errors.New("autopilot change not found")

// HistorySource describes the stored history and what sources may see.
type HistorySource interface {
	// Coverage returns the symbols with stored history to evaluate on and
	// the trading sessions (ascending exchange dates) with stored bars.
	Coverage(ctx context.Context) (symbols []string, sessions []string, err error)
	// Snapshot returns the current strategy parameters (enabled
	// strategies) and a short results summary. No credentials.
	Snapshot(ctx context.Context) candidates.History
}

// Live is how a promoted strategy has done in the simulation since.
type Live struct {
	Sessions    int         `json:"sessions"` // completed simulated sessions since the promotion
	Trades      int         `json:"trades"`
	NetPnL      money.Cents `json:"net_pnl_cents"`
	MaxDrawdown money.Cents `json:"max_drawdown_cents"` // peak-to-trough of cumulative trade P&L
}

// LiveMonitor reports simulated results after a promotion.
type LiveMonitor interface {
	Since(ctx context.Context, strategyID string, since time.Time) (Live, error)
}

// Explainer writes a short plain-English explanation of a change. It only
// describes; it never decides. Errors fall back to a template.
type Explainer interface {
	Explain(ctx context.Context, ch Change) (text, model string, err error)
}

// Store persists autopilot state.
type Store interface {
	State(ctx context.Context, key string) (string, bool, error)
	PutState(ctx context.Context, key, value string) error
	InsertChange(ctx context.Context, ch Change) (int64, error)
	UpdateChange(ctx context.Context, ch Change) error
	Change(ctx context.Context, id int64) (Change, error)
	Changes(ctx context.Context, limit int) ([]Change, error)
	SaveRun(ctx context.Context, r Run) error
	Runs(ctx context.Context, limit int) ([]Run, error)
}

// Segment is the compact result of one replay.
type Segment struct {
	From           string      `json:"from"`
	To             string      `json:"to"`
	Sessions       int         `json:"sessions"`
	Trades         int         `json:"trades"`
	NetPnL         money.Cents `json:"net_pnl_cents"`
	ReturnPct      float64     `json:"return_pct"`
	WinRate        float64     `json:"win_rate"`
	ProfitFactor   float64     `json:"profit_factor"`
	MaxDrawdown    money.Cents `json:"max_drawdown_cents"`
	MaxDrawdownPct float64     `json:"max_drawdown_pct"`
	Capital        money.Cents `json:"starting_capital_cents"`
}

// SegmentOf compacts backtest metrics.
func SegmentOf(m backtest.Metrics, w Window) Segment {
	return Segment{From: w.From, To: w.To, Sessions: m.Sessions, Trades: m.Trades, NetPnL: m.NetPnL, ReturnPct: m.ReturnPct,
		WinRate: m.WinRate, ProfitFactor: m.ProfitFactor, MaxDrawdown: m.MaxDrawdown, MaxDrawdownPct: m.MaxDrawdownPct,
		Capital: m.StartingCapital}
}

// Pair is an in-sample and an out-of-sample result.
type Pair struct {
	InSample    *Segment `json:"in_sample,omitempty"`
	OutOfSample *Segment `json:"out_of_sample,omitempty"`
}

// Split is the walk-forward split of the full stored history.
type Split struct {
	Symbols     []string `json:"symbols"`
	InFrom      string   `json:"in_from"`
	InTo        string   `json:"in_to"`
	OutFrom     string   `json:"out_from"`
	OutTo       string   `json:"out_to"`
	InSessions  int      `json:"in_sessions"`
	OutSessions int      `json:"out_sessions"`
	// OutDates are the held-out sessions (consistency blocks); dates is
	// every session in the split (holdout budget). Not stored.
	OutDates []string `json:"-"`
	dates    []string
}

func (s Split) in() Window  { return Window{Symbols: s.Symbols, From: s.InFrom, To: s.InTo} }
func (s Split) out() Window { return Window{Symbols: s.Symbols, From: s.OutFrom, To: s.OutTo} }

// Evidence is what a decision was based on.
type Evidence struct {
	Split     *Split `json:"split,omitempty"`
	Baseline  Pair   `json:"baseline"`
	Candidate Pair   `json:"candidate"`
	Live      *Live  `json:"live,omitempty"`
	// Expected is the candidate's out-of-sample P&L per session, for the
	// rollback comparison; Prior is the replaced configuration's.
	ExpectedPerSession float64 `json:"expected_per_session_cents"`
	PriorPerSession    float64 `json:"prior_per_session_cents"`
}

// ParamDiff is one changed value.
type ParamDiff struct {
	Key  string `json:"key"`
	From any    `json:"from"`
	To   any    `json:"to"`
}

// Change actions and statuses.
const (
	ActionPromote  = "promote"
	ActionRollback = "rollback"
	ActionRevert   = "revert"
	ActionReject   = "reject"

	StatusMonitoring = "monitoring" // promoted, watching the simulation
	StatusConfirmed  = "confirmed"  // kept after the monitoring period
	StatusRolledBack = "rolled_back"
	StatusReverted   = "reverted" // undone by hand
	StatusSuperseded = "superseded"
	StatusRejected   = "rejected"
	StatusDone       = "done" // rollback/revert records
)

// Change is one stored autopilot decision.
type Change struct {
	ID               int64                `json:"id"`
	CreatedAt        time.Time            `json:"created_at"`
	UpdatedAt        time.Time            `json:"updated_at"`
	Action           string               `json:"action"`
	Status           string               `json:"status"`
	RunID            string               `json:"run_id,omitempty"`
	RelatedID        int64                `json:"related_id,omitempty"`
	Source           string               `json:"source"`
	Kind             candidates.Kind      `json:"kind"`
	StrategyID       string               `json:"strategy_id"`
	Candidate        candidates.Candidate `json:"candidate"`
	Before           json.RawMessage      `json:"before"`
	After            json.RawMessage      `json:"after"`
	Diff             []ParamDiff          `json:"diff"`
	Evidence         Evidence             `json:"evidence"`
	Reasons          []string             `json:"reasons"`
	Explanation      string               `json:"explanation"`
	ExplanationModel string               `json:"explanation_model,omitempty"` // "" = template text
}

// Revertible reports whether the change is a promotion still in effect.
func (c Change) Revertible() bool {
	return c.Action == ActionPromote && (c.Status == StatusMonitoring || c.Status == StatusConfirmed)
}

// Scored is one candidate's outcome in a run.
type Scored struct {
	Candidate candidates.Candidate `json:"candidate"`
	Diff      []ParamDiff          `json:"diff"`
	Result    Pair                 `json:"result"`
	// Status: rejected (static check), failed (replay error), screened_out
	// (in-sample), failed_guardrails (out-of-sample), eligible, promoted,
	// not_applied (passed but promotion was blocked).
	Status  string   `json:"status"`
	Reasons []string `json:"reasons"`
	Rank    int      `json:"rank,omitempty"` // in-sample rank among evaluated candidates
}

// Run is one autopilot cycle.
type Run struct {
	ID         string            `json:"id"`
	Trigger    string            `json:"trigger"` // nightly | weekly | manual
	StartedAt  time.Time         `json:"started_at"`
	FinishedAt *time.Time        `json:"finished_at,omitempty"`
	Status     string            `json:"status"` // running | done | failed | skipped | cancelled
	Error      string            `json:"error,omitempty"`
	Outcome    string            `json:"outcome"`
	Split      *Split            `json:"split,omitempty"`
	Baseline   Pair              `json:"baseline"`
	Candidates []Scored          `json:"candidates"`
	Sources    map[string]string `json:"sources"` // source → "n candidates" or the error
	ChangeID   int64             `json:"change_id,omitempty"`
	DurationMs int64             `json:"duration_ms"`

	retry bool // skipped for a passing reason: worth trying again soon
}

// clone copies the run with everything in it that a cycle changes.
func (r *Run) clone() *Run {
	c := *r
	c.FinishedAt = copyOf(r.FinishedAt)
	c.Sources = maps.Clone(r.Sources)
	c.Baseline = r.Baseline.clone()
	if c.Split = copyOf(r.Split); c.Split != nil {
		c.Split.Symbols, c.Split.OutDates, c.Split.dates = slices.Clone(r.Split.Symbols), slices.Clone(r.Split.OutDates), slices.Clone(r.Split.dates)
	}
	c.Candidates = slices.Clone(r.Candidates)
	for i := range c.Candidates {
		x := &c.Candidates[i]
		x.Candidate.Params, x.Diff, x.Reasons, x.Result = maps.Clone(x.Candidate.Params), slices.Clone(x.Diff), slices.Clone(x.Reasons), x.Result.clone()
	}
	return &c
}

func (p Pair) clone() Pair {
	return Pair{InSample: copyOf(p.InSample), OutOfSample: copyOf(p.OutOfSample)}
}

func copyOf[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Settings are the autopilot's own knobs. None of them reaches a risk
// limit; each is held inside hard bounds (see Validate).
type Settings struct {
	Enabled bool `json:"enabled"`
	Paused  bool `json:"paused"`
	// PausedReason says why (set when the autopilot pauses itself).
	PausedReason string `json:"paused_reason,omitempty"`
	Nightly      bool   `json:"nightly"` // after the close on trading days
	Weekly       bool   `json:"weekly"`  // deeper search on Saturdays
	UseAI        bool   `json:"use_ai"`  // local-model candidates and explanations
	// Candidates per run.
	NightlyCandidates int `json:"nightly_candidates"`
	WeeklyCandidates  int `json:"weekly_candidates"`
	// OOSPct is the share of the most recent sessions held out.
	OOSPct int `json:"oos_pct"`
	// MinTrades is the fewest trades a candidate needs in each half.
	MinTrades int `json:"min_trades"`
	// The candidate must beat the current settings out-of-sample by at
	// least max(MarginCents, MarginPct% of |current|).
	MarginPct   float64     `json:"margin_pct"`
	MarginCents money.Cents `json:"margin_cents"`
	// MaxDrawdownWorsenPct is how much larger the out-of-sample drawdown
	// may be (plus 1% of capital slack).
	MaxDrawdownWorsenPct float64 `json:"max_drawdown_worsen_pct"`
	// MaxStepPct limits each parameter's move per cycle (% of its range).
	MaxStepPct float64 `json:"max_step_pct"`
	// CooldownHours between promotions (and after a rollback).
	CooldownHours int `json:"cooldown_hours"`
	// MonitorSessions is how many simulated sessions a promotion is
	// watched before it is confirmed.
	MonitorSessions int `json:"monitor_sessions"`
	// RollbackDrawdownMult: roll back when the live drawdown exceeds this
	// multiple of the backtest's out-of-sample drawdown.
	RollbackDrawdownMult float64 `json:"rollback_drawdown_mult"`
	// Real-money rules (live.go, D-047).
	// RequireApproval stores winners as proposals that a person approves.
	// Always in force when real money is at stake.
	RequireApproval bool `json:"require_approval"`
	// MaxDriftPct caps each parameter's distance from its anchor (% of
	// its range), however many steps it takes.
	MaxDriftPct float64 `json:"max_drift_pct"`
	// HoldoutBudget is how many out-of-sample replays one holdout allows
	// before promotions wait for it to roll forward.
	HoldoutBudget int `json:"holdout_budget"`
	// ConsistencyBlocks cuts the holdout into blocks; the winner may trail
	// the current settings in at most one (0 = off).
	ConsistencyBlocks int `json:"consistency_blocks"`
}

// DefaultSettings: on (Jason wants autonomy), nightly and weekly.
func DefaultSettings() Settings {
	return Settings{Enabled: true, Nightly: true, Weekly: true, UseAI: true, NightlyCandidates: 8, WeeklyCandidates: 24,
		OOSPct: 30, MinTrades: 6, MarginPct: 10, MarginCents: 200, MaxDrawdownWorsenPct: 10, MaxStepPct: 25,
		CooldownHours: 72, MonitorSessions: 5, RollbackDrawdownMult: 1.5,
		MaxDriftPct: 50, HoldoutBudget: 40, ConsistencyBlocks: 3}
}

// Validate keeps every knob inside hard bounds.
func (s Settings) Validate() error {
	var errs []error
	rng := func(name string, v, lo, hi float64) {
		if v < lo || v > hi {
			errs = append(errs, fmt.Errorf("%s must be between %g and %g", name, lo, hi))
		}
	}
	rng("nightly_candidates", float64(s.NightlyCandidates), 1, 24)
	rng("weekly_candidates", float64(s.WeeklyCandidates), 1, 60)
	rng("oos_pct", float64(s.OOSPct), 20, 50)
	rng("min_trades", float64(s.MinTrades), 3, 200)
	rng("margin_pct", s.MarginPct, 0, 100)
	rng("margin_cents", float64(s.MarginCents), 0, 100_000)
	rng("max_drawdown_worsen_pct", s.MaxDrawdownWorsenPct, 0, 50)
	rng("max_step_pct", s.MaxStepPct, 5, 50)
	rng("cooldown_hours", float64(s.CooldownHours), 0, 720)
	rng("monitor_sessions", float64(s.MonitorSessions), 1, 30)
	rng("rollback_drawdown_mult", s.RollbackDrawdownMult, 1, 5)
	errs = append(errs, s.validateLive()...)
	if len(s.PausedReason) > 300 {
		errs = append(errs, errors.New("paused_reason is too long"))
	}
	return errors.Join(errs...)
}

// Step is the per-cycle step as a fraction.
func (s Settings) Step() float64 { return s.MaxStepPct / 100 }

// NeverTuned lists what the autopilot can never change (shown in the UI).
var NeverTuned = []string{
	"Daily loss limit", "Per-trade risk cap ($5)", "Max exposure (≤ starting capital)", "Max position value",
	"Max open positions", "Max trades per day", "Emergency stop / kill switch", "Live trading (always off)",
}
