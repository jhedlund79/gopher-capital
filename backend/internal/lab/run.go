package lab

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jhedlund79/microtrader-ai/backend/internal/candidates"
	"github.com/jhedlund79/microtrader-ai/backend/internal/rules"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// RunOptions configures a lab run.
type RunOptions struct {
	// Max is how many new strategies to ask the model for (1..MaxProposals,
	// default 3). Unstored seeds are added on top.
	Max int `json:"max"`
	// NoAI skips the model (seeds only).
	NoAI bool `json:"no_ai"`
	// Trigger names who started the run (manual, autopilot, ...).
	Trigger string `json:"trigger"`
}

func (o *RunOptions) normalize() {
	if o.Max <= 0 {
		o.Max = 3
	}
	o.Max = min(o.Max, MaxProposals)
	if o.Trigger == "" {
		o.Trigger = "manual"
	}
	o.Trigger = clip(cleanText(o.Trigger, 40), 40)
}

func (r *Run) active() bool { return r != nil && r.Status == "running" }

// Current returns a copy of the running or most recent run (nil if none
// since startup).
func (l *Lab) Current() *Run {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur == nil {
		return nil
	}
	c := *l.cur
	c.Candidates = append([]RunCandidate{}, l.cur.Candidates...)
	c.Notes = append([]string{}, l.cur.Notes...)
	c.Attempts = nil
	return &c
}

func (l *Lab) begin(opts RunOptions) (*Run, context.Context, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cur.active() {
		return nil, nil, ErrBusy
	}
	r := &Run{ID: newID("lab_"), Trigger: opts.Trigger, Status: "running", StartedAt: l.cfg.Now().UTC(), Max: opts.Max,
		Candidates: []RunCandidate{}, Notes: []string{}}
	ctx, cancel := context.WithCancel(l.base)
	l.cur, l.cancel = r, cancel
	return r, ctx, nil
}

// StartRun begins a lab run in the background (one at a time).
func (l *Lab) StartRun(opts RunOptions) (Run, error) {
	opts.normalize()
	r, ctx, err := l.begin(opts)
	if err != nil {
		return Run{}, err
	}
	first := *r
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		l.execute(ctx, opts)
	}()
	return first, nil
}

// RunNow runs the lab synchronously (for the autopilot) and returns the
// finished run. ctx cancels it.
func (l *Lab) RunNow(ctx context.Context, opts RunOptions) (Run, error) {
	opts.normalize()
	_, runCtx, err := l.begin(opts)
	if err != nil {
		return Run{}, err
	}
	stop := context.AfterFunc(ctx, func() { _ = l.Cancel() })
	defer stop()
	l.execute(runCtx, opts)
	r := l.Current()
	if r.Status == "failed" {
		return *r, errors.New(r.Error)
	}
	if r.Status == "cancelled" {
		return *r, context.Canceled
	}
	return *r, nil
}

// Cancel stops the running lab run.
func (l *Lab) Cancel() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.cur.active() || l.cancel == nil {
		return ErrNotRunning
	}
	l.cancel()
	return nil
}

// Wait blocks until a background run has finished (shutdown).
func (l *Lab) Wait() { l.wg.Wait() }

// ListRuns returns stored run summaries, newest first.
func (l *Lab) ListRuns(ctx context.Context, limit int) ([]Run, error) {
	return l.cfg.Store.ListRuns(ctx, limit)
}

// GetRun returns a stored run with its model transcripts.
func (l *Lab) GetRun(ctx context.Context, id string) (Run, error) { return l.cfg.Store.GetRun(ctx, id) }

func (l *Lab) update(fn func(r *Run)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fn(l.cur)
}

func (l *Lab) snapshot() Run {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := *l.cur
	r.Candidates = append([]RunCandidate{}, l.cur.Candidates...)
	r.Notes = append([]string{}, l.cur.Notes...)
	r.Attempts = append([]Attempt{}, l.cur.Attempts...)
	return r
}

func (l *Lab) save(ctx context.Context) {
	if err := l.cfg.Store.SaveRun(context.WithoutCancel(ctx), l.snapshot()); err != nil {
		l.cfg.Logger.Error("save lab run", "err", err)
	}
}

// execute performs a run: propose, store, evaluate.
func (l *Lab) execute(ctx context.Context, opts RunOptions) {
	log := l.cfg.Logger.With("lab_run", l.snapshot().ID)
	l.save(ctx)
	err := l.propose(ctx, opts, log)
	now := l.cfg.Now().UTC()
	l.update(func(r *Run) {
		r.FinishedAt, r.Step = &now, ""
		switch {
		case err == nil:
			r.Status = "done"
		case errors.Is(err, context.Canceled):
			r.Status, r.Error = "cancelled", "cancelled"
		default:
			r.Status, r.Error = "failed", err.Error()
		}
	})
	l.save(ctx)
	final := l.snapshot()
	l.audit(ctx, "lab_run", map[string]any{"run": final.ID, "trigger": final.Trigger, "status": final.Status,
		"use_ai": final.UseAI, "model": final.Model, "candidates": len(final.Candidates), "error": final.Error})
	log.Info("lab run finished", "status", final.Status, "candidates", len(final.Candidates), "err", final.Error)
	l.mu.Lock()
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.mu.Unlock()
}

func (l *Lab) propose(ctx context.Context, opts RunOptions, log interface{ Info(string, ...any) }) error {
	runID := l.snapshot().ID
	l.update(func(r *Run) { r.Step = "Reading stored history" })
	h, err := l.History(ctx)
	if err != nil {
		return err
	}
	var cands []candidates.Candidate
	// Seeds that were never stored (a one-time starting set).
	seeds, _ := SeedSource{Now: l.cfg.Now}.Propose(ctx, h, len(seedSpecs))
	for _, c := range seeds {
		sp, _ := rules.Parse(c.RuleSpec)
		if _, ok, err := l.cfg.Store.RuleByHash(ctx, sp.Hash()); err != nil {
			return err
		} else if !ok {
			cands = append(cands, c)
		}
	}
	useAI := !opts.NoAI && l.cfg.AI != nil && (l.cfg.AIEnabled == nil || l.cfg.AIEnabled())
	switch {
	case opts.NoAI:
		l.update(func(r *Run) { r.Notes = append(r.Notes, "AI not requested: built-in seed strategies only.") })
	case !useAI:
		l.update(func(r *Run) {
			r.Notes = append(r.Notes, "Local AI is off or unavailable (turn it on in Settings): built-in seed strategies only.")
		})
	default:
		model := ""
		if l.cfg.AI.Model != nil {
			model = l.cfg.AI.Model()
		}
		l.update(func(r *Run) { r.UseAI, r.Model, r.Step = true, model, "Asking "+model+" for strategies" })
		ai, attempts, err := l.cfg.AI.ProposeTrace(ctx, h, opts.Max)
		l.update(func(r *Run) { r.Attempts = append(r.Attempts, attempts...) })
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}
			l.update(func(r *Run) { r.Notes = append(r.Notes, "AI proposals failed: "+err.Error()) })
		}
		cands = append(cands, ai...)
	}
	l.save(ctx)
	if len(cands) == 0 {
		l.update(func(r *Run) { r.Notes = append(r.Notes, "Nothing new to evaluate.") })
		return nil
	}
	l.update(func(r *Run) { r.StepsTotal = len(cands) })
	for i, c := range cands {
		if err := ctx.Err(); err != nil {
			return err
		}
		sp, err := rules.Parse(c.RuleSpec)
		rc := RunCandidate{Source: c.Source}
		if err != nil { // cannot happen: sources validate; fail safe anyway
			rc.Outcome, rc.Error = "failed", err.Error()
			l.update(func(r *Run) { r.Candidates = append(r.Candidates, rc); r.StepsDone = i + 1 })
			continue
		}
		rc.StrategyID, rc.Name = sp.ID(), sp.Name
		if existing, dup, err := l.cfg.Store.RuleByHash(ctx, sp.Hash()); err != nil {
			return err
		} else if dup && existing.Evaluation != nil {
			rc.StrategyID, rc.Name, rc.Outcome, rc.Status, rc.Score = existing.ID, existing.Name, "duplicate", existing.Status, existing.Score
			l.update(func(r *Run) { r.Candidates = append(r.Candidates, rc); r.StepsDone = i + 1 })
			continue
		}
		ev, err := l.evaluateCandidate(ctx, c, runID, func(step string) { l.update(func(r *Run) { r.Step = step }) })
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}
			if errors.Is(err, ErrNoHistory) {
				return err
			}
			rc.Outcome, rc.Error = "failed", err.Error()
		} else {
			score := ev.Score
			rc.Outcome, rc.Score, rc.Passed = "evaluated", &score, ev.Passed
			if rec, err := l.cfg.Store.GetRule(ctx, rc.StrategyID); err == nil {
				rc.Status = rec.Status
			}
		}
		l.update(func(r *Run) { r.Candidates = append(r.Candidates, rc); r.StepsDone = i + 1 })
		l.save(ctx)
		log.Info("lab candidate", "strategy", rc.StrategyID, "outcome", rc.Outcome, "passed", rc.Passed)
	}
	return nil
}

// History summarises what a source may look at: the stored data range and
// symbols, the current strategies' parameters, recent backtests and the
// lab's own results so far. It never includes credentials or account data.
func (l *Lab) History(ctx context.Context) (candidates.History, error) {
	h := candidates.History{Strategies: map[string]map[string]any{}}
	p, err := l.Plan(ctx)
	if err != nil {
		return h, err
	}
	h.From, h.To, h.Symbols = p.From, p.To, p.Symbols
	if l.cfg.BaseConfig != nil {
		for _, st := range l.cfg.BaseConfig().Strategies {
			m := map[string]any{}
			for k, v := range strategy.ParamsToJSON(st.Params()) {
				m[k] = v
			}
			h.Strategies[st.ID()] = m
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Walk-forward split: in-sample %s..%s (%d sessions), out-of-sample %s..%s (%d sessions).\n",
		p.InFrom, p.InTo, p.InSessions, p.OutFrom, p.OutTo, p.OutSessions)
	if l.cfg.RecentBacktests != nil {
		if bts, err := l.cfg.RecentBacktests(ctx, 6); err == nil && len(bts) > 0 {
			b.WriteString("Recent backtests:\n")
			for _, s := range bts {
				m := s.Metrics
				fmt.Fprintf(&b, "- %s on %s..%s (%d symbols): %d trades, return %.2f%%, profit factor %.2f, max drawdown %.2f%%, buy-and-hold %.2f%%\n",
					s.StrategyID, s.From, s.To, len(s.Symbols), m.Trades, m.ReturnPct, m.ProfitFactor, m.MaxDrawdownPct, m.BuyHoldReturnPct)
			}
		}
	}
	if rs, err := l.cfg.Store.ListRules(ctx, "", 12); err == nil && len(rs) > 0 {
		b.WriteString("Rule strategies already tested (do not repeat them):\n")
		for _, r := range rs {
			line := fmt.Sprintf("- %q [%s]: %s", r.Name, r.Status, strings.Join(rules.Describe(r.Spec), " "))
			if ev := r.Evaluation; ev != nil {
				line += fmt.Sprintf(" → in-sample %d trades %.2f%%; out-of-sample %d trades %.2f%%, PF %.2f, drawdown %.2f%%",
					ev.InSample.Metrics.Trades, ev.InSample.Metrics.ReturnPct, ev.OutOfSample.Metrics.Trades,
					ev.OutOfSample.Metrics.ReturnPct, ev.OutOfSample.Metrics.ProfitFactor, ev.OutOfSample.Metrics.MaxDrawdownPct)
			}
			b.WriteString(clip(line, 700) + "\n")
		}
	}
	h.Summary = b.String()
	return h, nil
}
