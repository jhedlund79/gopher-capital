package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// --- fakes ---

type memStore struct {
	mu      sync.Mutex
	state   map[string]string
	changes []Change
	runs    []Run
}

func newMem() *memStore { return &memStore{state: map[string]string{}} }

func (m *memStore) State(_ context.Context, k string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.state[k]
	return v, ok, nil
}
func (m *memStore) PutState(_ context.Context, k, v string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state[k] = v
	return nil
}
func (m *memStore) InsertChange(_ context.Context, c Change) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.ID = int64(len(m.changes) + 1)
	m.changes = append(m.changes, c)
	return c.ID, nil
}
func (m *memStore) UpdateChange(_ context.Context, c Change) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.changes {
		if m.changes[i].ID == c.ID {
			m.changes[i] = c
			return nil
		}
	}
	return ErrNotFound
}
func (m *memStore) Change(_ context.Context, id int64) (Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.changes {
		if c.ID == id {
			return c, nil
		}
	}
	return Change{}, ErrNotFound
}
func (m *memStore) Changes(_ context.Context, limit int) ([]Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.changes)
	slices.Reverse(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (m *memStore) SaveRun(_ context.Context, r Run) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.runs {
		if m.runs[i].ID == r.ID {
			m.runs[i] = r
			return nil
		}
	}
	m.runs = append(m.runs, r)
	return nil
}
func (m *memStore) Runs(_ context.Context, limit int) ([]Run, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Clone(m.runs)
	slices.Reverse(out)
	return out[:min(limit, len(out))], nil
}

type src struct {
	name  string
	cands []candidates.Candidate
	err   error
	saw   candidates.History
}

func (s *src) Name() string { return s.name }
func (s *src) Propose(_ context.Context, h candidates.History, max int) ([]candidates.Candidate, error) {
	s.saw = h
	return s.cands[:min(max, len(s.cands))], s.err
}

// res is a candidate's (or the baseline's) replay result per half.
type res struct{ in, out backtest.Metrics }

func m(pnl, dd money.Cents, trades, sessions int) backtest.Metrics {
	return backtest.Metrics{NetPnL: pnl, MaxDrawdown: dd, Trades: trades, Sessions: sessions, StartingCapital: 100_000}
}

type fakeEval struct {
	mu       sync.Mutex
	results  map[string]res
	live     string // ID of the candidate whose params are live ("" = original)
	applied  []string
	restored int
	evals    map[string]int
	// blockResult, when set, overrides results for other windows
	// (consistency blocks); ok=false falls back to the normal result.
	blockResult func(w Window) (backtest.Metrics, bool)
}

func (f *fakeEval) Handles(c candidates.Candidate) bool { return c.Kind == candidates.KindParams }
func (f *fakeEval) Check(_ context.Context, c candidates.Candidate, step float64) error {
	if c.Params["bad"] != nil {
		return errors.New("rsi_min moves too far\nstop_atr outside range")
	}
	return nil
}
func (f *fakeEval) Evaluate(_ context.Context, c candidates.Candidate, w Window) (backtest.Metrics, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.evals[c.ID+"|"+w.From]++
	r, ok := f.results[c.ID]
	if !ok {
		return backtest.Metrics{}, errors.New("replay failed")
	}
	if f.blockResult != nil {
		if m, ok := f.blockResult(w); ok {
			return m, nil
		}
	}
	if w.From == "2026-01-02" {
		return r.in, nil
	}
	return r.out, nil
}
func (f *fakeEval) Apply(_ context.Context, c candidates.Candidate) (json.RawMessage, json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	before := fmt.Sprintf(`{"live":%q}`, f.live)
	f.live = c.ID
	f.applied = append(f.applied, c.ID)
	return json.RawMessage(before), json.RawMessage(fmt.Sprintf(`{"live":%q}`, c.ID)), nil
}
func (f *fakeEval) Restore(_ context.Context, _ candidates.Candidate, before, after json.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var a, b struct{ Live string }
	_ = json.Unmarshal(after, &a)
	_ = json.Unmarshal(before, &b)
	if a.Live != f.live {
		return ErrSuperseded
	}
	f.live = b.Live
	f.restored++
	return nil
}

type hist struct{ sessions []string }

func (h hist) Coverage(context.Context) ([]string, []string, error) {
	return []string{"SPY", "QQQ"}, h.sessions, nil
}
func (h hist) Snapshot(context.Context) candidates.History {
	return candidates.History{Strategies: map[string]map[string]any{"momentum": {"rsi_min": 50.0}, "orb": {"target_r": 2.0}}}
}

type liveFake struct {
	mu sync.Mutex
	l  Live
}

func (l *liveFake) Since(context.Context, string, time.Time) (Live, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.l, nil
}

func sessions(n int) []string {
	out := make([]string, n)
	d := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := range out {
		out[i] = d.AddDate(0, 0, i).Format(time.DateOnly)
	}
	return out
}

func cand(id string, extra ...string) candidates.Candidate {
	p := map[string]any{"rsi_min": 52.0, "variant": id}
	for _, e := range extra {
		p[e] = 1.0
	}
	return candidates.Candidate{ID: id, Kind: candidates.KindParams, StrategyID: "momentum", Params: p, Source: "tuner:search"}
}

type rig struct {
	ap      *Autopilot
	store   *memStore
	ev      *fakeEval
	live    *liveFake
	src     *src
	audits  []string
	alerts  []string
	now     time.Time
	auditMu sync.Mutex
}

// baseline: in-sample +$20 over 20 trades, out-of-sample +$10, drawdown $10.
var base = res{in: m(2000, 1000, 20, 70), out: m(1000, 1000, 10, 30)}

func newRig(t *testing.T, results map[string]res, cands ...candidates.Candidate) *rig {
	t.Helper()
	r := &rig{store: newMem(), ev: &fakeEval{results: results, evals: map[string]int{}}, live: &liveFake{},
		src: &src{name: "tuner:search", cands: cands}, now: time.Date(2026, 7, 1, 22, 0, 0, 0, time.UTC)}
	ap, err := New(context.Background(), Config{
		Store: r.store, Sources: []candidates.Source{r.src}, Evaluators: []Evaluator{r.ev}, History: hist{sessions(100)}, Live: r.live,
		Baseline: func(_ context.Context, w Window) (backtest.Metrics, error) {
			if w.From == "2026-01-02" {
				return base.in, nil
			}
			return base.out, nil
		},
		Audit: func(_ context.Context, action string, d map[string]any) {
			r.auditMu.Lock()
			r.audits = append(r.audits, action)
			r.auditMu.Unlock()
		},
		Notify: func(_ context.Context, title, _ string) { r.alerts = append(r.alerts, title) },
		Now:    func() time.Time { return r.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	r.ap = ap
	return r
}

// lastSplitOut is the out-of-sample start of the 100-session test history.
func (r *rig) lastSplitOut() string { return sessions(100)[70] }

func (r *rig) run(t *testing.T) Run {
	t.Helper()
	run, err := r.ap.RunCycle(context.Background(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// --- guardrails ---

func seg(pnl, dd money.Cents, trades, sessions int) *Segment {
	s := SegmentOf(m(pnl, dd, trades, sessions), Window{})
	return &s
}

func TestGuard(t *testing.T) {
	s := DefaultSettings()
	b := Pair{InSample: seg(2000, 1000, 20, 70), OutOfSample: seg(1000, 1000, 10, 30)}
	ok := Pair{InSample: seg(3000, 900, 22, 70), OutOfSample: seg(1300, 1000, 10, 30)}
	if r := Guard(s, b, ok); len(r) != 0 {
		t.Fatalf("should pass: %v", r)
	}
	cases := map[string]Pair{
		"in-sample: net P&L":      {InSample: seg(1900, 900, 22, 70), OutOfSample: seg(1300, 900, 10, 30)},
		"in-sample: 3 trades":     {InSample: seg(3000, 900, 3, 70), OutOfSample: seg(1300, 900, 10, 30)},
		"out-of-sample: 2 trades": {InSample: seg(3000, 900, 22, 70), OutOfSample: seg(1300, 900, 2, 30)},
		"is not positive":         {InSample: seg(3000, 900, 22, 70), OutOfSample: seg(0, 900, 10, 30)},
		"required margin":         {InSample: seg(3000, 900, 22, 70), OutOfSample: seg(1150, 900, 10, 30)},
		"max drawdown":            {InSample: seg(3000, 900, 22, 70), OutOfSample: seg(1300, 2101, 10, 30)},
		"incomplete":              {InSample: seg(3000, 900, 22, 70)},
	}
	for want, c := range cases {
		r := Guard(s, b, c)
		if !strings.Contains(strings.Join(r, "|"), want) {
			t.Errorf("%s: got %v", want, r)
		}
	}
	// Margin is the larger of the absolute and relative margins.
	s.MarginPct = 50
	if Margin(s, 1000) != 500 || Margin(s, -1000) != 500 || Margin(DefaultSettings(), 1000) != 200 {
		t.Fatal("margin")
	}
	// Drawdown allowance: +10% plus 1% of capital.
	if got := DrawdownAllowance(DefaultSettings(), *b.OutOfSample); got != 1100+1000 {
		t.Fatalf("allowance %v", got)
	}
}

func TestAssess(t *testing.T) {
	s := DefaultSettings()
	ev := Evidence{Candidate: Pair{OutOfSample: seg(1300, 1000, 10, 30)}, ExpectedPerSession: 1300.0 / 30, PriorPerSession: 1000.0 / 30}
	if v, _ := Assess(s, ev, Live{Sessions: 2, NetPnL: -100, MaxDrawdown: 500}); v != VerdictWatch {
		t.Fatalf("watch: %s", v)
	}
	if v, r := Assess(s, ev, Live{Sessions: 1, NetPnL: -1600, MaxDrawdown: 1600}); v != VerdictRollback || !strings.Contains(r[0], "drawdown breach") {
		t.Fatalf("breach: %s %v", v, r)
	}
	if v, r := Assess(s, ev, Live{Sessions: 5, Trades: 4, NetPnL: -300, MaxDrawdown: 600}); v != VerdictRollback || !strings.Contains(r[0], "underperformed") {
		t.Fatalf("underperform: %s %v", v, r)
	}
	if v, _ := Assess(s, ev, Live{Sessions: 5, Trades: 4, NetPnL: 50, MaxDrawdown: 600}); v != VerdictConfirm {
		t.Fatalf("confirm: %s", v)
	}
	// A loss that is still better than what the old settings were expected
	// to do (they were expected to lose too) is kept.
	ev.PriorPerSession = -100
	if v, _ := Assess(s, ev, Live{Sessions: 5, NetPnL: -200, MaxDrawdown: 300}); v != VerdictConfirm {
		t.Fatalf("relative: %s", v)
	}
	// Small backtest drawdowns still allow a $5 live drawdown.
	ev.Candidate.OutOfSample = seg(1300, 100, 10, 30)
	if v, _ := Assess(s, ev, Live{Sessions: 1, MaxDrawdown: 450}); v != VerdictWatch {
		t.Fatalf("floor: %s", v)
	}
}

func TestSettingsValidate(t *testing.T) {
	if err := DefaultSettings().Validate(); err != nil {
		t.Fatal(err)
	}
	s := DefaultSettings()
	s.MaxStepPct, s.OOSPct, s.MonitorSessions = 90, 5, 0
	err := s.Validate()
	for _, k := range []string{"max_step_pct", "oos_pct", "monitor_sessions"} {
		if err == nil || !strings.Contains(err.Error(), k) {
			t.Errorf("want %s error, got %v", k, err)
		}
	}
	if !DefaultSettings().Enabled {
		t.Fatal("autopilot must default to on")
	}
}

// --- cycles ---

func TestCyclePromotesTheInSampleLeaderThatPassesOutOfSample(t *testing.T) {
	r := newRig(t, map[string]res{
		"a": {in: m(5000, 900, 25, 70), out: m(-200, 900, 10, 30)}, // in-sample leader, fails out-of-sample
		"b": {in: m(4000, 900, 25, 70), out: m(1500, 900, 10, 30)}, // promoted
		"c": {in: m(3500, 900, 25, 70), out: m(3000, 900, 10, 30)}, // better out-of-sample but never selected on it
		"d": {in: m(1000, 900, 25, 70), out: m(9000, 900, 10, 30)}, // screened out in-sample
	}, cand("a"), cand("b"), cand("c"), cand("d"), cand("x", "bad"))
	run := r.run(t)
	if run.Status != "done" || run.ChangeID != 1 {
		t.Fatalf("run %+v", run)
	}
	if !slices.Equal(r.ev.applied, []string{"b"}) {
		t.Fatalf("applied %v: %s %+v", r.ev.applied, run.Outcome, run.Candidates)
	}
	status := map[string]string{}
	for _, c := range run.Candidates {
		status[c.Candidate.ID] = c.Status
	}
	want := map[string]string{"a": "failed_guardrails", "b": "promoted", "c": "eligible", "d": "screened_out", "x": "rejected"}
	for k, v := range want {
		if status[k] != v {
			t.Errorf("%s: %s, want %s", k, status[k], v)
		}
	}
	if r.ev.evals["x|2026-01-02"] != 0 || r.ev.evals["c|"+run.Split.OutFrom] != 0 {
		t.Fatal("rejected candidates must not be replayed and the selection must stop at the first passing finalist")
	}
	ch, _ := r.store.Change(context.Background(), 1)
	if ch.Action != ActionPromote || ch.Status != StatusMonitoring || ch.Explanation == "" || ch.ExplanationModel != "" {
		t.Fatalf("change %+v", ch)
	}
	if ch.Evidence.ExpectedPerSession != 50 || ch.Evidence.PriorPerSession != 1000.0/30 {
		t.Fatalf("evidence %+v", ch.Evidence)
	}
	if !slices.Contains(r.audits, "promoted") || len(r.alerts) != 1 {
		t.Fatalf("audits %v alerts %v", r.audits, r.alerts)
	}
	// Walk-forward split: 30% of 100 sessions held out.
	if run.Split.InSessions != 70 || run.Split.OutSessions != 30 {
		t.Fatalf("split %+v", run.Split)
	}
}

func TestOnePromotionAtATimeAndCooldown(t *testing.T) {
	r := newRig(t, map[string]res{"b": {in: m(4000, 900, 25, 70), out: m(1500, 900, 10, 30)}}, cand("b"))
	r.run(t)
	run := r.run(t) // b's params are "live" but the fake source proposes it again
	if len(r.ev.applied) != 1 || !strings.Contains(run.Outcome, "still being monitored") {
		t.Fatalf("second cycle: %v %s", r.ev.applied, run.Outcome)
	}
	// Confirm it, then the cooldown still blocks.
	r.live.l = Live{Sessions: 5, NetPnL: 500, MaxDrawdown: 200}
	if err := r.ap.Monitor(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ch, _ := r.store.Change(context.Background(), 1); ch.Status != StatusConfirmed {
		t.Fatalf("status %s", ch.Status)
	}
	r.now = r.now.Add(24 * time.Hour)
	run = r.run(t)
	if !strings.Contains(run.Outcome, "cooldown") {
		t.Fatalf("outcome %s", run.Outcome)
	}
	r.now = r.now.Add(72 * time.Hour)
	r.run(t)
	if len(r.ev.applied) != 2 {
		t.Fatalf("after cooldown: %v", r.ev.applied)
	}
}

func TestPausedOrOffNeverApplies(t *testing.T) {
	r := newRig(t, map[string]res{"b": {in: m(4000, 900, 25, 70), out: m(1500, 900, 10, 30)}}, cand("b"))
	s := r.ap.Settings()
	s.Paused = true
	if _, err := r.ap.SetSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	run := r.run(t)
	if len(r.ev.applied) != 0 || run.Candidates[0].Status != "not_applied" || !strings.Contains(run.Outcome, "paused") {
		t.Fatalf("%v %+v", r.ev.applied, run)
	}
	s.Paused, s.Enabled = false, false
	_, _ = r.ap.SetSettings(context.Background(), s)
	r.run(t)
	if len(r.ev.applied) != 0 {
		t.Fatal("off must not apply")
	}
	if trig, _, _ := r.ap.due(context.Background(), r.now); trig != "" {
		t.Fatal("nothing is scheduled while off")
	}
}

func TestRejectionIsRecorded(t *testing.T) {
	r := newRig(t, map[string]res{"a": {in: m(5000, 900, 25, 70), out: m(1050, 900, 10, 30)}}, cand("a"))
	run := r.run(t)
	if run.ChangeID != 1 || len(r.ev.applied) != 0 {
		t.Fatalf("%+v", run)
	}
	ch, _ := r.store.Change(context.Background(), 1)
	if ch.Action != ActionReject || ch.Status != StatusRejected || !strings.Contains(ch.Explanation, "required margin") {
		t.Fatalf("%+v", ch)
	}
	if !slices.Contains(r.audits, "candidate_rejected") {
		t.Fatal("rejection must be audited")
	}
}

func TestRollbackOnDrawdownBreachAndAutoPause(t *testing.T) {
	r := newRig(t, map[string]res{
		"b": {in: m(4000, 900, 25, 70), out: m(1500, 900, 10, 30)},
	}, cand("b"))
	ctx := context.Background()
	r.run(t)
	r.live.l = Live{Sessions: 1, Trades: 2, NetPnL: -1500, MaxDrawdown: 1500} // > 1.5 × $9
	if err := r.ap.Monitor(ctx); err != nil {
		t.Fatal(err)
	}
	p, _ := r.store.Change(ctx, 1)
	rb, _ := r.store.Change(ctx, 2)
	if p.Status != StatusRolledBack || rb.Action != ActionRollback || rb.RelatedID != 1 || r.ev.live != "" || r.ev.restored != 1 {
		t.Fatalf("promotion %+v rollback %+v live %q", p, rb, r.ev.live)
	}
	if !slices.Contains(r.audits, "rolled_back") || !strings.Contains(strings.Join(rb.Reasons, ""), "drawdown breach") {
		t.Fatalf("audits %v reasons %v", r.audits, rb.Reasons)
	}
	// A second rollback within 14 days pauses the autopilot.
	r.now = r.now.Add(4 * 24 * time.Hour)
	r.live.l = Live{}
	r.run(t)
	if len(r.ev.applied) != 2 {
		t.Fatalf("applied %v", r.ev.applied)
	}
	r.live.l = Live{Sessions: 5, NetPnL: -900, MaxDrawdown: 900}
	if err := r.ap.Monitor(ctx); err != nil {
		t.Fatal(err)
	}
	if s := r.ap.Settings(); !s.Paused || !strings.Contains(s.PausedReason, "rollbacks") {
		t.Fatalf("settings %+v", s)
	}
}

func TestRevertAndSuperseded(t *testing.T) {
	r := newRig(t, map[string]res{"b": {in: m(4000, 900, 25, 70), out: m(1500, 900, 10, 30)}}, cand("b"))
	ctx := context.Background()
	r.run(t)
	rec, err := r.ap.Revert(ctx, 1, "user")
	if err != nil || rec.Action != ActionRevert || r.ev.live != "" {
		t.Fatalf("%+v %v", rec, err)
	}
	if p, _ := r.store.Change(ctx, 1); p.Status != StatusReverted {
		t.Fatalf("status %s", p.Status)
	}
	if _, err := r.ap.Revert(ctx, 1, "user"); err == nil {
		t.Fatal("double revert")
	}
	if _, err := r.ap.Revert(ctx, 99, "user"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	// Superseded: someone changed the params after the promotion.
	r.now = r.now.Add(100 * time.Hour)
	r.run(t)
	r.ev.live = "hand-edited"
	if _, err := r.ap.Revert(ctx, 3, "user"); !errors.Is(err, ErrSuperseded) {
		t.Fatalf("got %v", err)
	}
	if p, _ := r.store.Change(ctx, 3); p.Status != StatusSuperseded || r.ev.live != "hand-edited" {
		t.Fatalf("status %s live %s", p.Status, r.ev.live)
	}
}

func TestSkipsWithoutEnoughHistory(t *testing.T) {
	r := newRig(t, nil)
	r.ap.cfg.History = hist{sessions(10)}
	run := r.run(t)
	if run.Status != "skipped" || !strings.Contains(run.Outcome, "at least 20") {
		t.Fatalf("%+v", run)
	}
}

func TestSourcesDoNotSeeRetiredStrategies(t *testing.T) {
	r := newRig(t, map[string]res{})
	s := &src{name: "watch"}
	r.ap.cfg.Sources = []candidates.Source{s}
	r.run(t)
	if _, ok := s.saw.Strategies["momentum"]; ok || len(s.saw.Strategies) != 1 || s.saw.Strategies["orb"] == nil {
		t.Fatalf("sources saw %v", s.saw.Strategies)
	}
}

func TestSourceErrorsAndAIBudget(t *testing.T) {
	r := newRig(t, map[string]res{})
	aiSrc := &src{name: "tuner:ai", err: errors.New("ollama down")}
	r.ap.cfg.Sources = append(r.ap.cfg.Sources, aiSrc)
	run := r.run(t)
	if !strings.Contains(run.Sources["tuner:ai"], "ollama down") || run.Outcome != "No candidates were proposed." {
		t.Fatalf("%+v", run)
	}
	s := r.ap.Settings()
	s.UseAI = false
	_, _ = r.ap.SetSettings(context.Background(), s)
	run = r.run(t)
	if !strings.Contains(run.Sources["tuner:ai"], "off") {
		t.Fatalf("%+v", run.Sources)
	}
}

type lookSource struct {
	name string
	look func()
}

func (s lookSource) Name() string { return s.name }
func (s lookSource) Propose(context.Context, candidates.History, int) ([]candidates.Candidate, error) {
	s.look()
	return nil, nil
}

// What Running returns is the caller's: the run goes on without touching it,
// and a page can turn it into JSON meanwhile (run with -race).
func TestRunningIsACopy(t *testing.T) {
	r := newRig(t, map[string]res{"a": {in: m(5000, 900, 25, 70), out: m(3000, 900, 12, 30)}, "b": {in: m(4000, 900, 25, 70), out: m(100, 900, 12, 30)}}, cand("a"), cand("b"))
	var mid *Run
	r.ap.cfg.Sources = append(r.ap.cfg.Sources, lookSource{"tuner:look", func() { mid, _ = r.ap.Running() }})
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				run, _ := r.ap.Running()
				if _, err := json.Marshal(run); err != nil {
					t.Error(err)
				}
			}
		}
	}()
	var run Run
	for range 20 {
		run = r.run(t)
	}
	close(stop)
	<-done
	if mid == nil || len(mid.Sources) != 1 || mid.Sources["tuner:search"] == "" { // progress so far, and no more
		t.Fatalf("%+v", mid)
	}
	if len(run.Sources) != 2 || len(run.Candidates) != 2 {
		t.Fatalf("%+v", run)
	}

	// Changing a copy changes nothing else, and the JSON is the same.
	want, _ := json.Marshal(run)
	c := run.clone()
	if got, _ := json.Marshal(c); string(got) != string(want) {
		t.Fatalf("%s\n%s", got, want)
	}
	c.Sources["x"], c.Split.Symbols[0], c.Baseline.InSample.Trades = "x", "x", -1
	x := &c.Candidates[0]
	x.Status, x.Reasons, x.Candidate.Params["rsi_min"], x.Result.InSample.Trades = "x", append(x.Reasons, "x"), -1, -1
	*c.FinishedAt = time.Time{}
	if got, _ := json.Marshal(run); string(got) != string(want) {
		t.Fatalf("%s\n%s", got, want)
	}
	if e, _ := json.Marshal((&Run{Candidates: []Scored{}, Sources: map[string]string{}}).clone()); !strings.Contains(string(e), `"candidates":[],"sources":{}`) {
		t.Fatal(string(e))
	}
}

func TestBusy(t *testing.T) {
	r := newRig(t, nil)
	r.ap.runMu.Lock()
	defer r.ap.runMu.Unlock()
	if _, err := r.ap.RunCycle(context.Background(), "manual"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if _, err := r.ap.Start(context.Background(), "manual"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}

// --- schedule ---

func TestSchedule(t *testing.T) {
	r := newRig(t, nil)
	ctx := context.Background()
	et := func(y int, mo time.Month, d, h, mi int) time.Time {
		return time.Date(y, mo, d, h, mi, 0, 0, market.Exchange)
	}
	// Wednesday 2026-07-01: before close+45m nothing, after it nightly.
	if trig, _, _ := r.ap.due(ctx, et(2026, 7, 1, 16, 30)); trig != "" {
		t.Fatalf("early: %s", trig)
	}
	trig, key, val := r.ap.due(ctx, et(2026, 7, 1, 16, 50))
	if trig != "nightly" || val != "2026-07-01" {
		t.Fatalf("%s %s", trig, val)
	}
	_ = r.store.PutState(ctx, key, val)
	if trig, _, _ := r.ap.due(ctx, et(2026, 7, 1, 18, 0)); trig != "" {
		t.Fatal("nightly runs once a day")
	}
	r.now = et(2026, 7, 1, 18, 0)
	next, kind := r.ap.NextRun(ctx)
	if kind != "nightly" || !next.Equal(et(2026, 7, 2, 16, 45)) {
		t.Fatalf("next %v %s", next, kind)
	}
	// Saturday: the weekly run.
	if trig, _, val := r.ap.due(ctx, et(2026, 7, 4, 10, 5)); trig != "weekly" || val != "2026-W27" {
		t.Fatalf("weekly %s %s", trig, val)
	}
	if trig, _, _ := r.ap.due(ctx, et(2026, 7, 5, 12, 0)); trig != "" {
		t.Fatal("Sunday has nothing")
	}
}

func TestStatus(t *testing.T) {
	r := newRig(t, map[string]res{"b": {in: m(4000, 900, 25, 70), out: m(1500, 900, 10, 30)}}, cand("b"))
	r.run(t)
	st, err := r.ap.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Monitoring == nil || st.Recent == nil || st.LastRun == nil || st.Counts[ActionPromote] != 1 || len(st.NeverTuned) == 0 {
		t.Fatalf("%+v", st)
	}
}

func TestTemplateTexts(t *testing.T) {
	ch := Change{StrategyID: "momentum", Source: "tuner:search", Diff: []ParamDiff{{Key: "rsi_min", From: 50.0, To: 52.0}},
		Evidence: Evidence{Baseline: Pair{InSample: seg(2000, 1000, 20, 70), OutOfSample: seg(1000, 1000, 10, 30)},
			Candidate: Pair{InSample: seg(4000, 900, 25, 70), OutOfSample: seg(1500, 900, 10, 30)}}}
	txt := TemplateText(ch)
	for _, want := range []string{"rsi_min 50 → 52", "+$15.00", "+$10.00", "30 sessions"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q in %s", want, txt)
		}
	}
}

// Without shared data (splits) nothing is replayed and nothing changes.
func TestCycleSkippedWhenPrepareFails(t *testing.T) {
	r := newRig(t, map[string]res{"b": {in: m(4000, 900, 25, 70), out: m(1500, 900, 10, 30)}}, cand("b"))
	var from, to string
	r.ap.cfg.Prepare = func(_ context.Context, _ []string, f, to2 string) error {
		from, to = f, to2
		return errors.New("offline")
	}
	run := r.run(t)
	if run.Status != "skipped" || len(r.ev.evals) != 0 || len(r.ev.applied) != 0 || !strings.Contains(run.Outcome, "splits could not be checked (offline)") {
		t.Fatalf("%+v", run)
	}
	if days := sessions(100); from != days[0] || to != days[99] {
		t.Errorf("prepared %s..%s", from, to)
	}
	r.ap.cfg.Prepare = func(context.Context, []string, string, string) error { return nil }
	if run = r.run(t); run.Status != "done" {
		t.Fatalf("%+v", run)
	}
}

// A scheduled run that could not look up splits is due again, a few times.
func TestScheduledRunRetriesAfterPrepareFails(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, nil)
	r.ap.cfg.Prepare = func(context.Context, []string, string, string) error { return errors.New("offline") }
	last := func() string { v, _, _ := r.store.State(ctx, stateWeekly); return v }
	for i := range maxRetries {
		if err := r.ap.scheduled(ctx, "weekly", stateWeekly, "2026-W27"); err != nil || last() != "" {
			t.Fatalf("try %d: %v, marked %q", i+1, err, last())
		}
		if want := r.now.Add(retryEvery); !r.ap.notBefore.Equal(want) {
			t.Fatalf("next try %s, want %s", r.ap.notBefore, want)
		}
	}
	if err := r.ap.scheduled(ctx, "weekly", stateWeekly, "2026-W27"); err != nil || last() != "2026-W27" || !r.ap.notBefore.IsZero() {
		t.Fatalf("must give up: %v, marked %q", err, last())
	}
}
