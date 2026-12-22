package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/autopilot"
	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/lab"
	"github.com/jhedlund79/gopher-capital/backend/internal/rules"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// The AI strategy lab plugged into the autopilot: rule strategies the local
// AI (or the built-in seeds) design are proposed every cycle, replayed with
// the same walk-forward guardrails as parameter changes, and activated or
// rolled back by the autopilot. A rule strategy is data compiled by
// internal/rules, never model-written code, and the risk engine still gates
// every entry.

// maxActiveRuleStrategies caps how many AI-designed strategies may run at
// once.
const maxActiveRuleStrategies = 3

// labSources returns the lab's candidate sources for the autopilot,
// filtered so a spec that was already evaluated is not proposed again.
func (a *App) labSources() []candidates.Source {
	ai := &lab.AISource{Provider: a.aiProvider, Model: a.analyzer.Model, NumCtx: a.analyzer.NumCtx}
	return []candidates.Source{
		freshRules{inner: ai, lab: a.lab},
		freshRules{inner: lab.SeedSource{Now: time.Now}, lab: a.lab},
	}
}

// freshRules drops rule candidates whose spec the lab already stored.
type freshRules struct {
	inner candidates.Source
	lab   *lab.Lab
}

func (f freshRules) Name() string { return f.inner.Name() }

func (f freshRules) Propose(ctx context.Context, h candidates.History, n int) ([]candidates.Candidate, error) {
	cs, err := f.inner.Propose(ctx, h, n)
	out := cs[:0]
	for _, c := range cs {
		sp, perr := rules.Parse(c.RuleSpec)
		if perr != nil {
			continue
		}
		if _, gerr := f.lab.Get(ctx, sp.ID()); gerr == nil {
			continue // already evaluated (candidate, active, retired or rejected)
		}
		c.StrategyID = sp.ID()
		out = append(out, c)
	}
	return out, err
}

// rulesEvaluator handles KindRules candidates for the autopilot.
type rulesEvaluator struct {
	app *App
	rp  autopilot.Replayer
}

func (e *rulesEvaluator) Handles(c candidates.Candidate) bool { return c.Kind == candidates.KindRules }

func (e *rulesEvaluator) compile(c candidates.Candidate) (strategy.Strategy, error) {
	sp, err := rules.Parse(c.RuleSpec)
	if err != nil {
		return nil, err
	}
	return rules.Compile(sp)
}

// Check validates the spec and the cap on active AI strategies.
func (e *rulesEvaluator) Check(ctx context.Context, c candidates.Candidate, _ float64) error {
	st, err := e.compile(c)
	if err != nil {
		return err
	}
	if e.app.strats.IsEnabled(st.ID()) {
		return fmt.Errorf("%s is already active", st.ID())
	}
	active, err := e.app.lab.List(ctx, lab.StatusActive, 100)
	if err != nil {
		return err
	}
	if len(active) >= maxActiveRuleStrategies {
		return fmt.Errorf("already %d AI-designed strategies active (the limit)", len(active))
	}
	return nil
}

// Evaluate replays the enabled strategies plus the candidate together.
func (e *rulesEvaluator) Evaluate(ctx context.Context, c candidates.Candidate, w autopilot.Window) (backtest.Metrics, error) {
	st, err := e.compile(c)
	if err != nil {
		return backtest.Metrics{}, err
	}
	cfg := e.rp.Config()
	cfg.Strategies = append(append([]strategy.Strategy{}, cfg.Strategies...), st)
	ids := append(append([]string{}, cfg.Default...), st.ID())
	return e.rp.Replay(ctx, cfg, w, ids, st.ID()+" candidate "+c.ID)
}

type ruleState struct {
	Strategy string `json:"strategy"`
	Active   bool   `json:"active"`
}

// Apply stores the spec, runs the lab's own full-history gates as a second
// check, and activates it.
func (e *rulesEvaluator) Apply(ctx context.Context, c candidates.Candidate) (json.RawMessage, json.RawMessage, error) {
	st, err := e.compile(c)
	if err != nil {
		return nil, nil, err
	}
	ev, err := e.app.lab.Evaluate(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	if !ev.Passed {
		return nil, nil, fmt.Errorf("the lab's gates refused %s: %v", st.ID(), ev.Reasons)
	}
	if err := e.app.lab.Activate(ctx, st.ID(), "autopilot", "promoted by the autopilot after walk-forward guardrails"); err != nil {
		return nil, nil, err
	}
	before, _ := json.Marshal(ruleState{Strategy: st.ID(), Active: false})
	after, _ := json.Marshal(ruleState{Strategy: st.ID(), Active: true})
	return before, after, nil
}

// Restore retires the strategy unless someone already changed it.
func (e *rulesEvaluator) Restore(ctx context.Context, c candidates.Candidate, _, after json.RawMessage) error {
	var s ruleState
	if err := json.Unmarshal(after, &s); err != nil || s.Strategy == "" {
		return errors.New("stored state is not a rule strategy change")
	}
	r, err := e.app.lab.Get(ctx, s.Strategy)
	if err != nil {
		return err
	}
	if r.Status != lab.StatusActive {
		return autopilot.ErrSuperseded
	}
	return e.app.lab.Retire(ctx, s.Strategy, "autopilot", "rolled back by the autopilot")
}
