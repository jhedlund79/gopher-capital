package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
	"github.com/jhedlund79/gopher-capital/backend/internal/tuner"
)

// Replayer runs backtests for evaluators: the same backtest.Run the
// Backtesting page uses, on stored data, in a scratch book. Results are
// not saved to the backtest history (the autopilot keeps its own record).
type Replayer struct {
	Source     backtest.Source
	NewScratch func(context.Context) (backtest.Scratch, error)
	// Config returns the live run configuration (strategies, risk limits,
	// execution costs) at call time.
	Config func() backtest.Config
}

// Replay runs cfg on a window. strategies selects which of cfg's
// strategies run together (empty = cfg.Default).
func (r Replayer) Replay(ctx context.Context, cfg backtest.Config, w Window, strategies []string, name string) (backtest.Metrics, error) {
	cfg.Progress, cfg.RunID = nil, ""
	req := backtest.Request{Name: clip("Autopilot · "+name, 100), Symbols: w.Symbols, From: w.From, To: w.To, Strategies: strategies}
	res, err := backtest.Run(ctx, r.Source, r.NewScratch, cfg, req)
	if err != nil {
		return backtest.Metrics{}, err
	}
	return res.Metrics, nil
}

// Baseline replays the current live configuration.
func (r Replayer) Baseline(ctx context.Context, w Window) (backtest.Metrics, error) {
	return r.Replay(ctx, r.Config(), w, nil, "current settings")
}

// ParamManager is the live strategy registry (strategy.Manager).
type ParamManager interface {
	Get(id string) (strategy.Strategy, bool)
	IsEnabled(id string) bool
	UpdateParams(ctx context.Context, id string, changes map[string]json.RawMessage) (strategy.Strategy, error)
}

// ParamsEvaluator handles KindParams candidates for built-in strategies.
// It only ever changes strategy parameters through the strategy manager's
// validated update; risk limits are outside its reach.
type ParamsEvaluator struct {
	Replayer   Replayer
	Strategies ParamManager
}

// Handles implements Evaluator.
func (p *ParamsEvaluator) Handles(c candidates.Candidate) bool {
	return c.Kind == candidates.KindParams && tuner.Tunable(c.StrategyID)
}

func (p *ParamsEvaluator) current(id string) (map[string]any, error) {
	st, ok := p.Strategies.Get(id)
	if !ok {
		return nil, fmt.Errorf("unknown strategy %q", id)
	}
	return tuner.FieldMap(st.Params()), nil
}

// Check implements Evaluator: bounds, per-cycle step, strategy validation,
// and the strategy must be enabled (this evaluator tunes, it does not
// switch strategies on) and not retired (D-079).
func (p *ParamsEvaluator) Check(_ context.Context, c candidates.Candidate, step float64) error {
	if _, ok := strategy.Retired(c.StrategyID); ok {
		return fmt.Errorf("strategy %s is retired and no longer tuned", c.StrategyID)
	}
	if !p.Strategies.IsEnabled(c.StrategyID) {
		return fmt.Errorf("strategy %s is not enabled", c.StrategyID)
	}
	cur, err := p.current(c.StrategyID)
	if err != nil {
		return err
	}
	return tuner.Check(c.StrategyID, cur, c.Params, step)
}

// Evaluate implements Evaluator: the enabled strategies replayed together,
// with the candidate's parameters for its strategy.
func (p *ParamsEvaluator) Evaluate(ctx context.Context, c candidates.Candidate, w Window) (backtest.Metrics, error) {
	cur, err := p.current(c.StrategyID)
	if err != nil {
		return backtest.Metrics{}, err
	}
	st, err := strategy.Build(c.StrategyID, tuner.ToJSON(tuner.Merge(cur, c.Params)))
	if err != nil {
		return backtest.Metrics{}, err
	}
	cfg := p.Replayer.Config()
	strats := make([]strategy.Strategy, len(cfg.Strategies))
	for i, s := range cfg.Strategies {
		strats[i] = s
		if s.ID() == st.ID() {
			strats[i] = st
		}
	}
	cfg.Strategies = strats
	return p.Replayer.Replay(ctx, cfg, w, nil, c.StrategyID+" candidate "+c.ID)
}

// Apply implements Evaluator.
func (p *ParamsEvaluator) Apply(ctx context.Context, c candidates.Candidate) (json.RawMessage, json.RawMessage, error) {
	cur, err := p.current(c.StrategyID)
	if err != nil {
		return nil, nil, err
	}
	changes := map[string]any{}
	for _, k := range tuner.Diff(cur, c.Params) {
		changes[k] = c.Params[k]
	}
	if len(changes) == 0 {
		return nil, nil, errors.New("candidate changes nothing")
	}
	st, err := p.Strategies.UpdateParams(ctx, c.StrategyID, tuner.ToJSON(changes))
	if err != nil {
		return nil, nil, err
	}
	before, _ := json.Marshal(cur)
	after, _ := json.Marshal(st.Params())
	return before, after, nil
}

// Restore implements Evaluator.
func (p *ParamsEvaluator) Restore(ctx context.Context, c candidates.Candidate, before, after json.RawMessage) error {
	cur, err := p.current(c.StrategyID)
	if err != nil {
		return err
	}
	var want, prev map[string]any
	if err := json.Unmarshal(after, &want); err != nil {
		return fmt.Errorf("stored state: %w", err)
	}
	if err := json.Unmarshal(before, &prev); err != nil {
		return fmt.Errorf("stored state: %w", err)
	}
	if len(tuner.Diff(cur, want)) > 0 {
		return ErrSuperseded
	}
	changes := map[string]any{}
	for _, k := range tuner.Diff(cur, prev) {
		changes[k] = prev[k]
	}
	if len(changes) == 0 {
		return nil
	}
	_, err = p.Strategies.UpdateParams(ctx, c.StrategyID, tuner.ToJSON(changes))
	return err
}
