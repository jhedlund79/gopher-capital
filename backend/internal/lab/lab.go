package lab

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/rules"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Store persists rule strategies and lab runs.
type Store interface {
	// InsertRule stores a new rule strategy; it returns false (and stores
	// nothing) when a strategy with the same spec hash exists.
	InsertRule(ctx context.Context, r RuleStrategy) (bool, error)
	GetRule(ctx context.Context, id string) (RuleStrategy, error) // ErrNotFound
	RuleByHash(ctx context.Context, hash string) (RuleStrategy, bool, error)
	// ListRules returns rule strategies, best score first ("" = any status).
	ListRules(ctx context.Context, status Status, limit int) ([]RuleStrategy, error)
	SaveEvaluation(ctx context.Context, id string, ev Evaluation, status Status, reason string) error
	SetStatus(ctx context.Context, id string, status Status, reason string) error
	SaveRun(ctx context.Context, r Run) error // insert or replace
	ListRuns(ctx context.Context, limit int) ([]Run, error)
	GetRun(ctx context.Context, id string) (Run, error) // ErrRunNotFound
}

// Registry is the strategy manager (strategy.Manager).
type Registry interface {
	Register(ctx context.Context, st strategy.Strategy, defaultEnabled bool) error
	Unregister(ctx context.Context, id string) error
	SetEnabled(ctx context.Context, id string, on bool) (strategy.Strategy, error)
	IsEnabled(id string) bool
}

// Coverage is the stored bar history of one symbol.
type Coverage struct {
	Symbol string
	First  time.Time
	Last   time.Time
	Bars   int
}

// Gates are the thresholds a candidate must meet to stay a candidate
// (otherwise it is rejected). They never activate anything by themselves.
type Gates struct {
	MinTrades          int     `json:"min_trades"` // in-sample + out-of-sample
	MinOOSTrades       int     `json:"min_oos_trades"`
	MinOOSProfitFactor float64 `json:"min_oos_profit_factor"` // ignored when there are no losing trades
	MaxOOSDrawdownPct  float64 `json:"max_oos_drawdown_pct"`
	RequireISProfit    bool    `json:"require_is_profit"`
	RequireOOSProfit   bool    `json:"require_oos_profit"`
}

// DefaultGates are deliberately strict: an AI-designed strategy has to make
// money out of sample, with enough trades to mean something.
func DefaultGates() Gates {
	return Gates{MinTrades: 10, MinOOSTrades: 5, MinOOSProfitFactor: 1.1, MaxOOSDrawdownPct: 15,
		RequireISProfit: true, RequireOOSProfit: true}
}

// Config wires a Lab.
type Config struct {
	Store      Store
	Registry   Registry
	Source     backtest.Source
	NewScratch func(context.Context) (backtest.Scratch, error)
	// BaseConfig is the backtest configuration of the live simulation
	// (limits, execution assumptions, history feed). Strategies are replaced.
	BaseConfig func() backtest.Config
	// Coverage lists stored bars per symbol for the configured timeframe.
	Coverage func(ctx context.Context) ([]Coverage, error)
	// Universe is the configured symbol list, preferred when choosing which
	// stored symbols to replay (optional).
	Universe func() []string
	// SaveBacktest stores each replay as a backtest run (optional).
	SaveBacktest func(ctx context.Context, r backtest.Result) error
	// RecentBacktests feeds the prompt's history summary (optional).
	RecentBacktests func(ctx context.Context, n int) ([]backtest.Summary, error)
	// AI proposes strategies with the local model; AIEnabled says whether
	// it may be called now (both optional: without them only seeds run).
	AI        *AISource
	AIEnabled func() bool
	// Audit records lifecycle changes (optional).
	Audit func(ctx context.Context, action string, details map[string]any)
	Gates Gates
	// OOSPct is the out-of-sample share of sessions (default 30).
	OOSPct int
	// MaxSymbols caps the replayed universe (default and max backtest.MaxSymbols).
	MaxSymbols int
	// MaxDays caps the replayed range (default 395 calendar days).
	MaxDays int
	Logger  *slog.Logger
	Now     func() time.Time
}

// Lab runs the strategy lab.
type Lab struct {
	cfg  Config
	base context.Context
	sem  chan struct{} // one evaluation at a time

	mu     sync.Mutex
	cur    *Run
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New builds a Lab. Background runs stop when base is done.
func New(base context.Context, cfg Config) *Lab {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Gates == (Gates{}) {
		cfg.Gates = DefaultGates()
	}
	if cfg.OOSPct < backtest.MinOOSPct || cfg.OOSPct > backtest.MaxOOSPct {
		cfg.OOSPct = 30
	}
	if cfg.MaxSymbols <= 0 || cfg.MaxSymbols > backtest.MaxSymbols {
		cfg.MaxSymbols = backtest.MaxSymbols
	}
	if cfg.MaxDays <= 0 || cfg.MaxDays > 395 {
		cfg.MaxDays = 395
	}
	return &Lab{cfg: cfg, base: base, sem: make(chan struct{}, 1)}
}

func (l *Lab) audit(ctx context.Context, action string, d map[string]any) {
	if l.cfg.Audit != nil {
		l.cfg.Audit(context.WithoutCancel(ctx), action, d)
	}
}

func newID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// decorate fills the derived fields of a stored rule strategy.
func (l *Lab) decorate(r *RuleStrategy) {
	r.Rules = rules.Describe(r.Spec)
	r.Enabled = r.Status == StatusActive && l.cfg.Registry != nil && l.cfg.Registry.IsEnabled(r.ID)
}

// List returns stored rule strategies ("" = any status), best score first.
func (l *Lab) List(ctx context.Context, status Status, limit int) ([]RuleStrategy, error) {
	rs, err := l.cfg.Store.ListRules(ctx, status, limit)
	if err != nil {
		return nil, err
	}
	for i := range rs {
		l.decorate(&rs[i])
	}
	return rs, nil
}

// Get returns one rule strategy.
func (l *Lab) Get(ctx context.Context, id string) (RuleStrategy, error) {
	r, err := l.cfg.Store.GetRule(ctx, id)
	if err != nil {
		return r, err
	}
	l.decorate(&r)
	return r, nil
}

// LoadActive registers every active rule strategy with the registry (at
// startup). A stored spec that no longer compiles is skipped and logged.
func (l *Lab) LoadActive(ctx context.Context) error {
	rs, err := l.cfg.Store.ListRules(ctx, StatusActive, 1000)
	if err != nil {
		return err
	}
	for _, r := range rs {
		st, err := rules.Compile(r.Spec)
		if err != nil {
			l.cfg.Logger.Error("stored rule strategy no longer compiles; not loaded", "id", r.ID, "err", err)
			continue
		}
		if err := l.cfg.Registry.Register(ctx, st, true); err != nil {
			return fmt.Errorf("load rule strategy %s: %w", r.ID, err)
		}
	}
	l.cfg.Logger.Info("rule strategies loaded", "active", len(rs))
	return nil
}

// Activate registers an evaluated rule strategy with the strategy manager
// and enables it, so the scanner, the simulation and backtests can run it.
// The risk engine still decides every entry. by names who decided (for the
// audit trail), e.g. "api" or "autopilot".
func (l *Lab) Activate(ctx context.Context, id, by, reason string) error {
	r, err := l.cfg.Store.GetRule(ctx, id)
	if err != nil {
		return err
	}
	if r.Evaluation == nil {
		return ErrNotEvaluated
	}
	if r.Status != StatusActive && (r.Status == StatusRejected || !r.Evaluation.Passed) {
		return fmt.Errorf("%w: %s did not pass the evaluation gates (%s)", ErrInvalidStatus, id, strings.Join(r.Evaluation.Reasons, "; "))
	}
	st, err := rules.Compile(r.Spec)
	if err != nil {
		return fmt.Errorf("compile %s: %w", id, err)
	}
	if st.ID() != r.ID {
		return fmt.Errorf("stored ID %s does not match its spec (%s)", r.ID, st.ID())
	}
	if err := l.cfg.Registry.Register(ctx, st, true); err != nil {
		return err
	}
	if _, err := l.cfg.Registry.SetEnabled(ctx, id, true); err != nil {
		return err
	}
	if reason == "" {
		reason = "activated by " + by
	}
	if err := l.cfg.Store.SetStatus(ctx, id, StatusActive, reason); err != nil {
		return err
	}
	l.audit(ctx, "rule_strategy_activated", map[string]any{"strategy": id, "by": by, "reason": reason,
		"from_status": r.Status, "score": r.Score, "spec_hash": r.SpecHash})
	return nil
}

// Retire disables and unregisters a rule strategy and marks it retired.
// Retiring a strategy that is already retired does nothing.
func (l *Lab) Retire(ctx context.Context, id, by, reason string) error {
	r, err := l.cfg.Store.GetRule(ctx, id)
	if err != nil {
		return err
	}
	if r.Status == StatusRetired {
		return nil
	}
	if err := l.cfg.Registry.Unregister(ctx, id); err != nil {
		return err
	}
	if reason == "" {
		reason = "retired by " + by
	}
	if err := l.cfg.Store.SetStatus(ctx, id, StatusRetired, reason); err != nil {
		return err
	}
	l.audit(ctx, "rule_strategy_retired", map[string]any{"strategy": id, "by": by, "reason": reason, "from_status": r.Status})
	return nil
}

// ensureStored stores a candidate's spec as a rule strategy unless the same
// logic is stored already (then the stored one is returned, dup = true).
func (l *Lab) ensureStored(ctx context.Context, sp rules.Spec, c candidates.Candidate, runID string) (RuleStrategy, bool, error) {
	if r, ok, err := l.cfg.Store.RuleByHash(ctx, sp.Hash()); err != nil || ok {
		return r, ok, err
	}
	now := l.cfg.Now().UTC()
	source := c.Source
	if source == "" {
		source = "unknown"
	}
	r := RuleStrategy{ID: sp.ID(), SpecHash: sp.Hash(), Name: sp.Name, Spec: sp, Status: StatusCandidate, Source: clip(source, 40),
		Model: clip(c.Model, 100), Rationale: cleanText(c.Rationale, maxRationale), LabRunID: runID, CreatedAt: now, UpdatedAt: now}
	inserted, err := l.cfg.Store.InsertRule(ctx, r)
	if err != nil {
		return r, false, err
	}
	if !inserted { // lost a race with an identical spec
		r, _, err = l.cfg.Store.RuleByHash(ctx, sp.Hash())
		return r, true, err
	}
	l.audit(ctx, "rule_strategy_proposed", map[string]any{"strategy": r.ID, "source": r.Source, "model": r.Model, "lab_run": runID})
	return r, false, nil
}

// Evaluate stores the candidate's rule spec (if new) and runs it on the
// full stored history with a walk-forward split, then saves the result. A
// candidate or rejected strategy becomes candidate when every gate holds
// and rejected otherwise; an active or retired strategy keeps its status.
// Evaluations run one at a time; Evaluate waits for its turn or for ctx.
func (l *Lab) Evaluate(ctx context.Context, c candidates.Candidate) (Evaluation, error) {
	return l.evaluateCandidate(ctx, c, "", nil)
}

func (l *Lab) evaluateCandidate(ctx context.Context, c candidates.Candidate, runID string, progress func(string)) (Evaluation, error) {
	if c.Kind != candidates.KindRules {
		return Evaluation{}, fmt.Errorf("the lab evaluates %q candidates, got %q", candidates.KindRules, c.Kind)
	}
	sp, err := rules.Parse(c.RuleSpec)
	if err != nil {
		return Evaluation{}, fmt.Errorf("invalid rule spec: %w", err)
	}
	st, err := rules.Compile(sp)
	if err != nil {
		return Evaluation{}, err
	}
	rec, _, err := l.ensureStored(ctx, sp, c, runID)
	if err != nil {
		return Evaluation{}, err
	}
	select {
	case l.sem <- struct{}{}:
	case <-ctx.Done():
		return Evaluation{}, ctx.Err()
	}
	defer func() { <-l.sem }()
	ev, err := l.evaluate(ctx, st, progress)
	if err != nil {
		return ev, err
	}
	status, reason := rec.Status, rec.StatusReason
	switch rec.Status {
	case StatusCandidate, StatusRejected:
		if ev.Passed {
			status, reason = StatusCandidate, "passed every evaluation gate"
		} else {
			status, reason = StatusRejected, strings.Join(ev.Reasons, "; ")
		}
	}
	if err := l.cfg.Store.SaveEvaluation(ctx, rec.ID, ev, status, reason); err != nil {
		return ev, err
	}
	l.audit(ctx, "rule_strategy_evaluated", map[string]any{"strategy": rec.ID, "score": ev.Score, "passed": ev.Passed,
		"status": status, "oos_trades": ev.OutOfSample.Metrics.Trades, "oos_net_pnl_cents": ev.OutOfSample.Metrics.NetPnL})
	return ev, nil
}

// AIReady reports whether a lab run would ask the local model now.
func (l *Lab) AIReady() bool {
	return l.cfg.AI != nil && l.cfg.AI.Provider != nil && (l.cfg.AIEnabled == nil || l.cfg.AIEnabled())
}

// Model returns the local model the lab would ask ("" if none).
func (l *Lab) Model() string {
	if l.cfg.AI == nil || l.cfg.AI.Model == nil {
		return ""
	}
	return l.cfg.AI.Model()
}

// Gates returns the evaluation gates.
func (l *Lab) Gates() Gates { return l.cfg.Gates }

// OOSPct returns the out-of-sample share of sessions.
func (l *Lab) OOSPct() int { return l.cfg.OOSPct }
