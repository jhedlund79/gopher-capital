package autopilot

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
	"github.com/jhedlund79/gopher-capital/backend/internal/tuner"
)

// Limits on the history a run evaluates on.
const (
	// MinSessions is the least stored history a run needs.
	MinSessions = 20
	// maxRangeDays keeps a replay inside the backtest's 13-month limit.
	maxRangeDays = 395
	// oosFinalists is how many in-sample leaders get an out-of-sample
	// replay; the first (in in-sample order) that passes every guardrail
	// is promoted.
	oosFinalists = 3
	// autoPauseRollbacks within autoPauseWindow pause the autopilot.
	autoPauseRollbacks = 2
	autoPauseWindow    = 14 * 24 * time.Hour
	// RecentWindow is how long an automatic change is highlighted.
	RecentWindow = 72 * time.Hour
)

// Config wires an Autopilot.
type Config struct {
	Store      Store
	Sources    []candidates.Source
	Evaluators []Evaluator
	// Prepare, if set, readies data shared by every replay of a cycle (stock
	// splits). An error skips the cycle.
	Prepare   func(ctx context.Context, symbols []string, from, to string) error
	Baseline  Baseline
	History   HistorySource
	Live      LiveMonitor
	Explainer Explainer // optional
	// Calendar returns the stored market calendar (scheduling). Optional:
	// without it weekdays are treated as trading days.
	Calendar func(ctx context.Context) (*market.Calendar, error)
	// Notify raises an alert (optional).
	Notify func(ctx context.Context, title, body string)
	// Audit records an audit event in category "autopilot" (optional).
	Audit  func(ctx context.Context, action string, details map[string]any)
	Now    func() time.Time
	Logger *slog.Logger
	// RealMoney reports whether orders use real money; if so every
	// promotion needs a person's approval (optional; nil = never).
	RealMoney func() bool
}

// Autopilot is the promotion engine.
type Autopilot struct {
	cfg Config

	runMu   sync.Mutex // one cycle at a time
	applyMu sync.Mutex // serializes promotions, rollbacks and reverts

	mu       sync.Mutex
	current  *Run   // the run in progress as last published; shares nothing with the cycle's own
	step     string // what it is doing
	settings Settings
	cancel   context.CancelFunc

	// Used by Loop only: retries of a scheduled run, and when the next is due.
	retries   int
	notBefore time.Time
}

// New builds an Autopilot and loads its settings.
func New(ctx context.Context, cfg Config) (*Autopilot, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Store == nil || cfg.Baseline == nil || cfg.History == nil {
		return nil, errors.New("autopilot: store, baseline and history are required")
	}
	a := &Autopilot{cfg: cfg, settings: DefaultSettings()}
	raw, ok, err := cfg.Store.State(ctx, stateSettings)
	if err != nil {
		return nil, fmt.Errorf("autopilot settings: %w", err)
	}
	if ok {
		s := DefaultSettings()
		err := json.Unmarshal([]byte(raw), &s)
		normalizeLive(&s)
		if err == nil && s.Validate() == nil {
			a.settings = s
		} else {
			cfg.Logger.Warn("stored autopilot settings are invalid; using defaults")
		}
	}
	return a, nil
}

const (
	stateSettings = "settings"
	stateNightly  = "last_nightly" // exchange date of the last nightly run
	stateWeekly   = "last_weekly"  // ISO week of the last weekly run
)

// Settings returns the current settings.
func (a *Autopilot) Settings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings
}

// SetSettings validates and stores new settings.
func (a *Autopilot) SetSettings(ctx context.Context, s Settings) (Settings, error) {
	normalizeLive(&s)
	if err := s.Validate(); err != nil {
		return Settings{}, err
	}
	if !s.Paused {
		s.PausedReason = ""
	}
	b, _ := json.Marshal(s)
	if err := a.cfg.Store.PutState(ctx, stateSettings, string(b)); err != nil {
		return Settings{}, err
	}
	a.mu.Lock()
	a.settings = s
	a.mu.Unlock()
	return s, nil
}

// SourceNames lists the registered candidate sources.
func (a *Autopilot) SourceNames() []string {
	out := make([]string, 0, len(a.cfg.Sources))
	for _, s := range a.cfg.Sources {
		out = append(out, s.Name())
	}
	return out
}

func newRunID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "ap_" + hex.EncodeToString(b)
}

func (a *Autopilot) setStep(s string) {
	a.mu.Lock()
	a.step = s
	a.mu.Unlock()
}

// Running returns a copy of the run in progress (nil if none) and its current
// step. The caller may keep it and read it while the run goes on.
func (a *Autopilot) Running() (*Run, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current == nil {
		return nil, ""
	}
	return a.current.clone(), a.step
}

// Cancel stops the run in progress.
func (a *Autopilot) Cancel() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel == nil {
		return false
	}
	a.cancel()
	return true
}

// Start runs a cycle in the background (for "run now"). It returns the run
// ID, or ErrBusy.
func (a *Autopilot) Start(base context.Context, trigger string) (string, error) {
	if !a.runMu.TryLock() {
		return "", ErrBusy
	}
	ctx, cancel := context.WithCancel(base)
	id := newRunID()
	a.begin(id, trigger, cancel)
	go func() {
		defer a.runMu.Unlock()
		defer cancel()
		a.cycle(ctx, id, trigger)
	}()
	return id, nil
}

// RunCycle runs one cycle synchronously (scheduler and tests).
func (a *Autopilot) RunCycle(ctx context.Context, trigger string) (Run, error) {
	if !a.runMu.TryLock() {
		return Run{}, ErrBusy
	}
	defer a.runMu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	id := newRunID()
	a.begin(id, trigger, cancel)
	return a.cycle(ctx, id, trigger), nil
}

func (a *Autopilot) begin(id, trigger string, cancel context.CancelFunc) {
	a.mu.Lock()
	a.current = &Run{ID: id, Trigger: trigger, StartedAt: a.cfg.Now().UTC(), Status: "running", Candidates: []Scored{}, Sources: map[string]string{}}
	a.step, a.cancel = "starting", cancel
	a.mu.Unlock()
}

// cycle is one full run. It always stores the run record.
func (a *Autopilot) cycle(ctx context.Context, id, trigger string) Run {
	log := a.cfg.Logger.With("autopilot_run", id, "trigger", trigger)
	a.mu.Lock()
	run := *a.current.clone() // only this goroutine uses it; others see what publish copies
	a.mu.Unlock()
	began := a.cfg.Now()
	_ = a.cfg.Store.SaveRun(ctx, run)

	err := a.evaluate(ctx, &run, log)
	now := a.cfg.Now().UTC()
	run.FinishedAt, run.DurationMs = &now, now.Sub(began).Milliseconds()
	switch {
	case errors.Is(err, errSkip):
		run.Status = "skipped"
	case errors.Is(err, context.Canceled):
		run.Status, run.Error, run.Outcome = "cancelled", "cancelled", "Cancelled."
	case err != nil:
		run.Status, run.Error = "failed", err.Error()
		if run.Outcome == "" {
			run.Outcome = "Failed: " + err.Error()
		}
	default:
		run.Status = "done"
	}
	if err := a.cfg.Store.SaveRun(context.WithoutCancel(ctx), run); err != nil {
		log.Error("save autopilot run", "err", err)
	}
	a.mu.Lock()
	a.current, a.step, a.cancel = nil, "", nil
	a.mu.Unlock()
	log.Info("autopilot run finished", "status", run.Status, "outcome", run.Outcome, "candidates", len(run.Candidates), "ms", run.DurationMs)
	return run
}

var errSkip = errors.New("skipped")

// evaluate does the work of a cycle.
func (a *Autopilot) evaluate(ctx context.Context, run *Run, log *slog.Logger) error {
	s := a.Settings()
	a.expireProposals(ctx)
	// Monitoring first: a promotion under watch may need a rollback.
	a.setStep("checking the last promotion")
	if err := a.Monitor(ctx); err != nil {
		log.Warn("autopilot monitor", "err", err)
	}

	a.setStep("reading stored history")
	split, err := a.split(ctx, s)
	if err != nil {
		run.Outcome = err.Error()
		return errSkip
	}
	run.Split = split
	if a.cfg.Prepare != nil {
		in, out := split.in(), split.out()
		if err := a.cfg.Prepare(ctx, in.Symbols, in.From, out.To); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			run.Outcome = "Stock splits could not be checked (" + err.Error() + "), so candidates could be judged on false price jumps. Nothing was changed."
			run.retry = true
			return errSkip
		}
	}

	// Baseline: the current live configuration on both halves.
	a.setStep("replaying current settings · in-sample")
	bIn, err := a.cfg.Baseline(ctx, split.in())
	if err != nil {
		return fmt.Errorf("baseline in-sample: %w", err)
	}
	a.setStep("replaying current settings · out-of-sample")
	bOut, err := a.cfg.Baseline(ctx, split.out())
	if err != nil {
		return fmt.Errorf("baseline out-of-sample: %w", err)
	}
	bi, bo := SegmentOf(bIn, split.in()), SegmentOf(bOut, split.out())
	run.Baseline = Pair{InSample: &bi, OutOfSample: &bo}

	// Collect candidates.
	a.setStep("collecting candidates")
	total := s.NightlyCandidates
	if run.Trigger == "weekly" {
		total = s.WeeklyCandidates
	}
	cands := a.collect(ctx, s, split, total, run)
	if len(cands) == 0 {
		run.Outcome = "No candidates were proposed."
		return nil
	}

	// Static checks, then in-sample replays.
	var evaluated []int
	for i, c := range cands {
		if err := ctx.Err(); err != nil {
			return err
		}
		sc := Scored{Candidate: c, Diff: diffOf(a.snapshotParams(ctx, c.StrategyID), c), Reasons: []string{}}
		ev := a.evaluator(c)
		if ev == nil {
			sc.Status, sc.Reasons = "rejected", []string{"no evaluator handles this candidate"}
		} else if err := ev.Check(ctx, c, s.Step()); err != nil {
			sc.Status, sc.Reasons = "rejected", splitErr(err)
		} else if err := a.checkDrift(ctx, s, c); err != nil {
			sc.Status, sc.Reasons = "rejected", []string{err.Error()}
		} else {
			a.setStep(fmt.Sprintf("candidate %d of %d · in-sample", i+1, len(cands)))
			m, err := ev.Evaluate(ctx, c, split.in())
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				sc.Status, sc.Reasons = "failed", []string{err.Error()}
			} else {
				seg := SegmentOf(m, split.in())
				sc.Result.InSample = &seg
				if r := Screen(s, bi, seg); len(r) > 0 {
					sc.Status, sc.Reasons = "screened_out", r
				} else {
					sc.Status = "eligible"
				}
				evaluated = append(evaluated, len(run.Candidates))
			}
		}
		run.Candidates = append(run.Candidates, sc)
		a.publish(run)
	}

	// Rank by in-sample result (net P&L, then smaller drawdown).
	slices.SortStableFunc(evaluated, func(x, y int) int {
		p, q := run.Candidates[x].Result.InSample, run.Candidates[y].Result.InSample
		if c := cmp.Compare(q.NetPnL, p.NetPnL); c != 0 {
			return c
		}
		return cmp.Compare(p.MaxDrawdown, q.MaxDrawdown)
	})
	for rank, i := range evaluated {
		run.Candidates[i].Rank = rank + 1
	}

	// Out-of-sample: in-sample leaders that passed the screen, in order,
	// within the holdout budget.
	hold, err := a.holdout(ctx, split)
	if err != nil {
		return err
	}
	var winner = -1
	finalists := 0
	blockBase := map[string]money.Cents{}
	for _, i := range evaluated {
		sc := &run.Candidates[i]
		if sc.Status != "eligible" || finalists >= oosFinalists {
			continue
		}
		if hold.Peeks >= s.HoldoutBudget {
			sc.Status, sc.Reasons = "not_applied", []string{fmt.Sprintf(
				"holdout budget used: %d out-of-sample replays on the sessions from %s; waiting for newer sessions before testing more", hold.Peeks, hold.OutFrom)}
			continue
		}
		hold.Peeks++
		if err := a.saveHoldout(ctx, hold); err != nil {
			return err
		}
		finalists++
		a.setStep(fmt.Sprintf("finalist %d · out-of-sample", finalists))
		m, err := a.evaluator(sc.Candidate).Evaluate(ctx, sc.Candidate, split.out())
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sc.Status, sc.Reasons = "failed", []string{err.Error()}
			continue
		}
		seg := SegmentOf(m, split.out())
		sc.Result.OutOfSample = &seg
		if r := Guard(s, run.Baseline, sc.Result); len(r) > 0 {
			sc.Status, sc.Reasons = "failed_guardrails", r
			continue
		}
		a.setStep(fmt.Sprintf("finalist %d · consistency blocks", finalists))
		if r, err := a.consistency(ctx, s, split, a.evaluator(sc.Candidate), sc.Candidate, blockBase); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sc.Status, sc.Reasons = "failed", []string{err.Error()}
			continue
		} else if len(r) > 0 {
			sc.Status, sc.Reasons = "failed_guardrails", r
			continue
		}
		if winner < 0 {
			winner = i
		}
		a.publish(run)
		break
	}

	if winner < 0 {
		run.Outcome = "No change: no candidate passed every guardrail."
		if len(evaluated) == 0 {
			run.Outcome = "No change: no candidate could be replayed (see the reasons per candidate)."
		}
		best := -1 // the in-sample leader that reached out-of-sample, else the leader
		for _, i := range evaluated {
			if run.Candidates[i].Result.OutOfSample != nil {
				best = i
				break
			}
		}
		if best < 0 && len(evaluated) > 0 {
			best = evaluated[0]
		}
		if best >= 0 {
			id, err := a.recordRejection(ctx, run, &run.Candidates[best])
			if err != nil {
				return err
			}
			run.ChangeID = id
		}
		return nil
	}

	// Promotion gates that are not about the numbers.
	sc := &run.Candidates[winner]
	if blocked := a.promotionBlocked(ctx, s); blocked != "" {
		sc.Status = "not_applied"
		sc.Reasons = []string{blocked}
		run.Outcome = "A candidate passed every guardrail but was not applied: " + blocked
		return nil
	}
	if a.approvalRequired(s) {
		a.setStep("proposing the winner")
		id, err := a.propose(ctx, run, sc)
		if err != nil {
			return err
		}
		sc.Status, sc.Reasons = "proposed", []string{"waiting for approval"}
		run.ChangeID = id
		run.Outcome = fmt.Sprintf("Proposed a change to %s from %s (change #%d); it applies only when approved.", sc.Candidate.StrategyID, sc.Candidate.Source, id)
		return nil
	}
	a.setStep("promoting the winner")
	id, err := a.promote(ctx, run, sc)
	if err != nil {
		sc.Status, sc.Reasons = "failed", []string{"apply: " + err.Error()}
		return err
	}
	sc.Status = "promoted"
	run.ChangeID = id
	run.Outcome = fmt.Sprintf("Promoted %s from %s (change #%d).", sc.Candidate.StrategyID, sc.Candidate.Source, id)
	return nil
}

// publish shares partial run progress with Status.
func (a *Autopilot) publish(run *Run) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current != nil && a.current.ID == run.ID {
		a.current = run.clone()
	}
}

// split builds the walk-forward split over the full stored history (the
// most recent ~13 months when there is more, the backtest's range limit).
func (a *Autopilot) split(ctx context.Context, s Settings) (*Split, error) {
	symbols, sessions, err := a.cfg.History.Coverage(ctx)
	if err != nil {
		return nil, fmt.Errorf("stored history: %w", err)
	}
	if len(symbols) == 0 || len(sessions) == 0 {
		return nil, errors.New("No stored history yet: download history on the Backtesting page first.")
	}
	last, err := time.Parse(time.DateOnly, sessions[len(sessions)-1])
	if err != nil {
		return nil, err
	}
	cut := last.AddDate(0, 0, -maxRangeDays).Format(time.DateOnly)
	i, _ := slices.BinarySearch(sessions, cut)
	sessions = sessions[i:]
	if len(sessions) < MinSessions {
		return nil, fmt.Errorf("Only %d sessions of stored history; the autopilot needs at least %d.", len(sessions), MinSessions)
	}
	out := max(5, (len(sessions)*s.OOSPct+50)/100)
	in := len(sessions) - out
	return &Split{Symbols: symbols, InFrom: sessions[0], InTo: sessions[in-1], OutFrom: sessions[in], OutTo: sessions[len(sessions)-1],
		InSessions: in, OutSessions: out, OutDates: slices.Clone(sessions[in:]), dates: sessions}, nil
}

// collect asks every source for candidates. Sources whose name ends in
// ":ai" get a quarter of the budget each (they are slower); the rest share
// what remains. Duplicates are dropped. A failing source is logged in the
// run and skipped.
func (a *Autopilot) collect(ctx context.Context, s Settings, sp *Split, total int, run *Run) []candidates.Candidate {
	h := a.cfg.History.Snapshot(ctx)
	h.From, h.To, h.Symbols = sp.InFrom, sp.InTo, sp.Symbols // sources see the in-sample range only
	// Retired strategies are not tuned (D-079), so sources need not see them.
	h.Strategies = maps.Clone(h.Strategies)
	maps.DeleteFunc(h.Strategies, func(id string, _ map[string]any) bool { _, ok := strategy.Retired(id); return ok })
	var aiSrc, other []candidates.Source
	for _, src := range a.cfg.Sources {
		if strings.HasSuffix(src.Name(), ":ai") {
			if s.UseAI {
				aiSrc = append(aiSrc, src)
			} else {
				run.Sources[src.Name()] = "off (local AI disabled in autopilot settings)"
			}
		} else {
			other = append(other, src)
		}
	}
	budget := map[string]int{}
	left := total
	for _, src := range aiSrc {
		n := max(1, total/4)
		budget[src.Name()], left = n, left-n
	}
	left = max(left, len(other))
	for i, src := range other {
		budget[src.Name()] = left / len(other)
		if i < left%len(other) {
			budget[src.Name()]++
		}
	}
	var out []candidates.Candidate
	seen := map[string]bool{}
	for _, src := range append(other, aiSrc...) {
		a.setStep("asking " + src.Name())
		got, err := src.Propose(ctx, h, budget[src.Name()])
		n := 0
		for _, c := range got {
			if c.Source == "" {
				c.Source = src.Name()
			}
			k := string(c.Kind) + "|" + tuner.Key(c.StrategyID, c.Params) + string(c.RuleSpec)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, c)
			n++
		}
		switch {
		case err != nil && n == 0:
			run.Sources[src.Name()] = "error: " + clip(err.Error(), 300)
		case err != nil:
			run.Sources[src.Name()] = fmt.Sprintf("%d candidates (some dropped: %s)", n, clip(err.Error(), 200))
		default:
			run.Sources[src.Name()] = fmt.Sprintf("%d candidates", n)
		}
		a.publish(run)
	}
	return out
}

func (a *Autopilot) evaluator(c candidates.Candidate) Evaluator {
	for _, e := range a.cfg.Evaluators {
		if e.Handles(c) {
			return e
		}
	}
	return nil
}

func (a *Autopilot) snapshotParams(ctx context.Context, strategyID string) map[string]any {
	return a.cfg.History.Snapshot(ctx).Strategies[strategyID]
}

// diffOf lists the parameters a candidate changes.
func diffOf(cur map[string]any, c candidates.Candidate) []ParamDiff {
	out := []ParamDiff{}
	if c.Kind != candidates.KindParams {
		return out
	}
	for _, k := range tuner.Diff(cur, c.Params) {
		out = append(out, ParamDiff{Key: k, From: cur[k], To: c.Params[k]})
	}
	return out
}

func splitErr(err error) []string {
	var out []string
	for _, l := range strings.Split(err.Error(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// promotionBlocked returns why a promotion may not happen now ("" = may).
func (a *Autopilot) promotionBlocked(ctx context.Context, s Settings) string {
	switch {
	case !s.Enabled:
		return "the autopilot is switched off"
	case s.Paused:
		return "the autopilot is paused"
	}
	list, err := a.cfg.Store.Changes(ctx, 50)
	if err != nil {
		return "could not read the change history"
	}
	now := a.cfg.Now()
	for _, c := range list {
		if c.Action == ActionPromote && c.Status == StatusMonitoring {
			return fmt.Sprintf("change #%d is still being monitored", c.ID)
		}
		if c.Action == ActionReject || (c.Action == ActionPromote && c.Status != StatusMonitoring && c.Status != StatusConfirmed &&
			c.Status != StatusRolledBack && c.Status != StatusReverted && c.Status != StatusSuperseded) {
			continue // rejections and proposals never applied do not start a cooldown
		}
		if until := c.CreatedAt.Add(time.Duration(s.CooldownHours) * time.Hour); now.Before(until) {
			return fmt.Sprintf("cooldown after change #%d until %s", c.ID, until.UTC().Format(time.RFC3339))
		}
		break // newest non-rejection change decides the cooldown
	}
	return ""
}

func (a *Autopilot) recordRejection(ctx context.Context, run *Run, sc *Scored) (int64, error) {
	now := a.cfg.Now().UTC()
	ch := Change{CreatedAt: now, UpdatedAt: now, Action: ActionReject, Status: StatusRejected, RunID: run.ID,
		Source: sc.Candidate.Source, Kind: sc.Candidate.Kind, StrategyID: sc.Candidate.StrategyID, Candidate: sc.Candidate,
		Diff: sc.Diff, Evidence: Evidence{Split: run.Split, Baseline: run.Baseline, Candidate: sc.Result},
		Reasons: slices.Clone(sc.Reasons)}
	ch.Explanation = RejectionText(ch)
	id, err := a.cfg.Store.InsertChange(ctx, ch)
	if err != nil {
		return 0, err
	}
	a.audit(ctx, "candidate_rejected", map[string]any{"reason": "best candidate failed: " + strings.Join(ch.Reasons, "; "),
		"change_id": id, "run_id": run.ID, "source": ch.Source, "strategy": ch.StrategyID})
	return id, nil
}

func (a *Autopilot) promote(ctx context.Context, run *Run, sc *Scored) (int64, error) {
	a.applyMu.Lock()
	defer a.applyMu.Unlock()
	ev := a.evaluator(sc.Candidate)
	before, after, err := ev.Apply(ctx, sc.Candidate)
	if err != nil {
		return 0, err
	}
	now := a.cfg.Now().UTC()
	ch := Change{CreatedAt: now, UpdatedAt: now, Action: ActionPromote, Status: StatusMonitoring, RunID: run.ID,
		Source: sc.Candidate.Source, Kind: sc.Candidate.Kind, StrategyID: sc.Candidate.StrategyID, Candidate: sc.Candidate,
		Before: before, After: after, Diff: sc.Diff, Reasons: []string{"passed every guardrail"},
		Evidence: Evidence{Split: run.Split, Baseline: run.Baseline, Candidate: sc.Result,
			ExpectedPerSession: perSession(sc.Result.OutOfSample), PriorPerSession: perSession(run.Baseline.OutOfSample)}}
	ch.Explanation, ch.ExplanationModel = a.explain(ctx, ch)
	id, err := a.cfg.Store.InsertChange(context.WithoutCancel(ctx), ch)
	if err != nil {
		// The change is live but unrecorded: undo it rather than leave an
		// unaudited promotion.
		if rerr := ev.Restore(context.WithoutCancel(ctx), sc.Candidate, before, after); rerr != nil {
			a.cfg.Logger.Error("autopilot: could not undo an unrecorded promotion", "err", rerr)
		}
		return 0, err
	}
	ch.ID = id
	a.audit(ctx, "promoted", map[string]any{"reason": summaryLine(ch), "change_id": id, "run_id": run.ID,
		"source": ch.Source, "strategy": ch.StrategyID, "diff": ch.Diff, "before": json.RawMessage(before), "after": json.RawMessage(after)})
	a.notify(ctx, "Autopilot changed "+ch.StrategyID, summaryLine(ch))
	return id, nil
}

func (a *Autopilot) explain(ctx context.Context, ch Change) (string, string) {
	if a.cfg.Explainer != nil && a.Settings().UseAI {
		ectx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		text, model, err := a.cfg.Explainer.Explain(ectx, ch)
		if err == nil && validExplanation(text) {
			return strings.TrimSpace(text), model
		}
		if err != nil {
			a.cfg.Logger.Info("autopilot explanation falls back to template", "err", err)
		}
	}
	return TemplateText(ch), ""
}

// Monitor checks promotions under watch and rolls back when Assess says so.
func (a *Autopilot) Monitor(ctx context.Context) error {
	if a.cfg.Live == nil {
		return nil
	}
	list, err := a.cfg.Store.Changes(ctx, 50)
	if err != nil {
		return err
	}
	s := a.Settings()
	var errs []error
	for _, ch := range list {
		if ch.Action != ActionPromote || ch.Status != StatusMonitoring {
			continue
		}
		live, err := a.cfg.Live.Since(ctx, ch.StrategyID, ch.CreatedAt)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		verdict, reasons := Assess(s, ch.Evidence, live)
		ch.Evidence.Live = &live
		switch verdict {
		case VerdictWatch:
			ch.UpdatedAt = a.cfg.Now().UTC()
			errs = append(errs, a.cfg.Store.UpdateChange(ctx, ch))
		case VerdictConfirm:
			ch.Status, ch.UpdatedAt = StatusConfirmed, a.cfg.Now().UTC()
			ch.Reasons = append(ch.Reasons, reasons...)
			errs = append(errs, a.cfg.Store.UpdateChange(ctx, ch))
			a.audit(ctx, "confirmed", map[string]any{"reason": strings.Join(reasons, "; "), "change_id": ch.ID, "strategy": ch.StrategyID})
		case VerdictRollback:
			if _, err := a.undo(ctx, ch, ActionRollback, "autopilot", reasons); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// Revert undoes a promotion by hand (one click in the dashboard).
func (a *Autopilot) Revert(ctx context.Context, id int64, actor string) (Change, error) {
	ch, err := a.cfg.Store.Change(ctx, id)
	if err != nil {
		return Change{}, err
	}
	if !ch.Revertible() {
		return Change{}, fmt.Errorf("change #%d is %s %s and cannot be reverted", id, ch.Action, ch.Status)
	}
	return a.undo(ctx, ch, ActionRevert, actor, []string{"reverted by hand from the dashboard"})
}

// undo restores a promotion's previous state and records it.
func (a *Autopilot) undo(ctx context.Context, ch Change, action, actor string, reasons []string) (Change, error) {
	a.applyMu.Lock()
	defer a.applyMu.Unlock()
	ev := a.evaluator(ch.Candidate)
	if ev == nil {
		return Change{}, errors.New("no evaluator can restore this change")
	}
	now := a.cfg.Now().UTC()
	err := ev.Restore(ctx, ch.Candidate, ch.Before, ch.After)
	if errors.Is(err, ErrSuperseded) {
		ch.Status, ch.UpdatedAt = StatusSuperseded, now
		ch.Reasons = append(ch.Reasons, "superseded: the settings were changed after the promotion, so nothing was restored")
		if uerr := a.cfg.Store.UpdateChange(ctx, ch); uerr != nil {
			return Change{}, uerr
		}
		a.audit(ctx, "superseded", map[string]any{"reason": "change #" + fmt.Sprint(ch.ID) + " was already changed by something else", "change_id": ch.ID})
		return ch, err
	}
	if err != nil {
		return Change{}, err
	}
	rec := Change{CreatedAt: now, UpdatedAt: now, Action: action, Status: StatusDone, RunID: ch.RunID, RelatedID: ch.ID,
		Source: actor, Kind: ch.Kind, StrategyID: ch.StrategyID, Candidate: ch.Candidate, Before: ch.After, After: ch.Before,
		Diff: invert(ch.Diff), Evidence: ch.Evidence, Reasons: reasons}
	rec.Explanation = UndoText(rec)
	id, err := a.cfg.Store.InsertChange(ctx, rec)
	if err != nil {
		return Change{}, err
	}
	rec.ID = id
	ch.Status, ch.UpdatedAt = StatusRolledBack, now
	if action == ActionRevert {
		ch.Status = StatusReverted
	}
	ch.Reasons = append(ch.Reasons, reasons...)
	if err := a.cfg.Store.UpdateChange(ctx, ch); err != nil {
		return Change{}, err
	}
	verb := map[string]string{ActionRollback: "rolled_back", ActionRevert: "reverted"}[action]
	a.audit(ctx, verb, map[string]any{"reason": strings.Join(reasons, "; "), "change_id": id, "promotion_id": ch.ID,
		"strategy": ch.StrategyID, "actor": actor, "restored": json.RawMessage(ch.Before)})
	title := "Autopilot rolled back " + ch.StrategyID
	if action == ActionRevert {
		title = "Autopilot change reverted"
	}
	a.notify(ctx, title, fmt.Sprintf("Change #%d undone: %s", ch.ID, strings.Join(reasons, "; ")))
	if action == ActionRollback {
		a.maybeAutoPause(ctx)
	}
	return rec, nil
}

// maybeAutoPause pauses the autopilot after repeated rollbacks.
func (a *Autopilot) maybeAutoPause(ctx context.Context) {
	list, err := a.cfg.Store.Changes(ctx, 50)
	if err != nil {
		return
	}
	n := 0
	since := a.cfg.Now().Add(-autoPauseWindow)
	for _, c := range list {
		if c.Action == ActionRollback && c.CreatedAt.After(since) {
			n++
		}
	}
	if n < autoPauseRollbacks {
		return
	}
	s := a.Settings()
	if s.Paused {
		return
	}
	s.Paused, s.PausedReason = true, fmt.Sprintf("paused itself after %d automatic rollbacks in 14 days", n)
	if _, err := a.SetSettings(ctx, s); err != nil {
		return
	}
	a.audit(ctx, "paused", map[string]any{"reason": s.PausedReason})
	a.notify(ctx, "Autopilot paused", s.PausedReason+". Review the history on the Autopilot page and resume when ready.")
}

func invert(d []ParamDiff) []ParamDiff {
	out := make([]ParamDiff, len(d))
	for i, x := range d {
		out[i] = ParamDiff{Key: x.Key, From: x.To, To: x.From}
	}
	return out
}

func (a *Autopilot) audit(ctx context.Context, action string, details map[string]any) {
	if a.cfg.Audit != nil {
		a.cfg.Audit(context.WithoutCancel(ctx), action, details)
	}
}

func (a *Autopilot) notify(ctx context.Context, title, body string) {
	if a.cfg.Notify != nil {
		a.cfg.Notify(context.WithoutCancel(ctx), title, body)
	}
}

// Changes returns the newest changes.
func (a *Autopilot) Changes(ctx context.Context, limit int) ([]Change, error) {
	return a.cfg.Store.Changes(ctx, limit)
}

// Runs returns the newest runs.
func (a *Autopilot) Runs(ctx context.Context, limit int) ([]Run, error) {
	return a.cfg.Store.Runs(ctx, limit)
}
