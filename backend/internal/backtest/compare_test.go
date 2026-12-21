package backtest

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// memStore keeps runs and comparisons in memory.
type memStore struct {
	mu   sync.Mutex
	runs []Result
	cmps map[string]Comparison
}

func (s *memStore) SaveResult(_ context.Context, r Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs = append(s.runs, r)
	return nil
}
func (s *memStore) List(context.Context, int) ([]json.RawMessage, error) { return nil, nil }
func (s *memStore) Get(context.Context, string) (json.RawMessage, error) { return nil, ErrNotFound }
func (s *memStore) SaveComparison(_ context.Context, c Comparison) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmps == nil {
		s.cmps = map[string]Comparison{}
	}
	s.cmps[c.ID] = c
	return nil
}
func (s *memStore) ListComparisons(context.Context, int) ([]json.RawMessage, error) { return nil, nil }
func (s *memStore) GetComparison(_ context.Context, id string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cmps[id]
	if !ok {
		return nil, ErrNotFound
	}
	return json.Marshal(c)
}

func waitJob(t *testing.T, m *Manager) *Job {
	t.Helper()
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		if j := m.Current(); j != nil && !j.active() {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return nil
}

func TestAIGateReplaysStoredVerdicts(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("AAA")
	req := Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-27"}
	plain, err := Run(ctx, src, scratch, testConfig(t), req)
	if err != nil {
		t.Fatal(err)
	}
	if plain.Metrics.Trades == 0 || plain.Metrics.AIGate != nil {
		t.Fatalf("baseline: %+v", plain.Metrics)
	}
	// A stored BUY for every signal changes nothing but the stats.
	allow := testConfig(t)
	allow.AIGate = func(string) (bool, string, bool) { return true, "AI BUY 0.9", true }
	a, err := Run(ctx, src, scratch, allow, req)
	if err != nil {
		t.Fatal(err)
	}
	if a.Metrics.NetPnL != plain.Metrics.NetPnL || a.Metrics.AIGate == nil || a.Metrics.AIGate.Reviewed == 0 || a.Metrics.AIGate.Vetoed != 0 {
		t.Fatalf("allow-all gate: %+v %+v", a.Metrics, a.Metrics.AIGate)
	}
	if a.Fingerprint == plain.Fingerprint || !strings.Contains(a.Assumptions["ai"].(string), "stored") {
		t.Fatal("gated run should be marked as such")
	}
	// A stored veto for every signal blocks every entry.
	veto := testConfig(t)
	veto.AIGate = func(string) (bool, string, bool) { return false, "AI recommends HOLD", true }
	v, err := Run(ctx, src, scratch, veto, req)
	if err != nil {
		t.Fatal(err)
	}
	if v.Metrics.Trades != 0 || v.Metrics.AIGate.Vetoed == 0 || v.Metrics.RejectionReasons["ai_gate"] == 0 {
		t.Fatalf("veto gate: %+v %+v", v.Metrics, v.Metrics.AIGate)
	}
	// No stored reviews: the strategy decides alone.
	none := testConfig(t)
	none.AIGate = func(string) (bool, string, bool) { return false, "", false }
	n, err := Run(ctx, src, scratch, none, req)
	if err != nil {
		t.Fatal(err)
	}
	if n.Metrics.NetPnL != plain.Metrics.NetPnL || n.Metrics.AIGate.Missing == 0 || n.Metrics.AIGate.Reviewed != 0 {
		t.Fatalf("missing reviews: %+v", n.Metrics.AIGate)
	}
}

func newTestManager(t *testing.T, st *memStore, verdicts map[string]AIVerdict) *Manager {
	t.Helper()
	return NewManager(context.Background(), ManagerConfig{
		Source: newFakeSource("AAA"), NewScratch: scratch, Store: st, Comparisons: st,
		Config: func() Config { return testConfig(t) },
		Variant: func(base Config, name string) (Config, string, error) {
			switch name {
			case "", VariantCurrent:
				return base, "Current settings", nil
			case "tight":
				base.Limits.MaxTradesPerDay = 1
				base.Limits.MaxOpenPositions = 1
				return base, "Tight", nil
			}
			return Config{}, "", errors.New("unknown profile")
		},
		StoredAI: func(context.Context, time.Time, time.Time) (map[string]AIVerdict, error) { return verdicts, nil },
	})
}

func TestCompareWalkForward(t *testing.T) {
	st := &memStore{}
	m := newTestManager(t, st, nil)
	req := CompareRequest{Request: Request{Name: "wf", Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-27"},
		Variants: []string{VariantCurrent, "tight"}, OOSPct: 40, AICompare: true}
	job, err := m.Compare(req, false)
	if err != nil {
		t.Fatal(err)
	}
	if job.Kind != "compare" || !strings.HasPrefix(job.ID, "cmp_") {
		t.Fatalf("job: %+v", job)
	}
	if _, err := m.Start(Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-20"}, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("second job should be refused: %v", err)
	}
	j := waitJob(t, m)
	if j.Status != "done" || j.StepsDone != 4 || j.StepsTotal != 4 {
		t.Fatalf("job: %+v", j)
	}
	c := st.cmps[job.ID]
	if len(st.runs) != 4 || len(c.Rows) != 2 {
		t.Fatalf("runs %d rows %d", len(st.runs), len(c.Rows))
	}
	sp := c.Split
	if sp == nil || sp.InSessions != 6 || sp.OutSessions != 4 || sp.InFrom != "2026-11-16" || sp.InTo != "2026-11-23" ||
		sp.OutFrom != "2026-11-24" || sp.OutTo != "2026-11-27" || sp.Selected == "" {
		t.Fatalf("split: %+v", sp)
	}
	for _, r := range c.Rows {
		if r.Full != nil || r.InSample == nil || r.OutOfSample == nil || r.InSample.Metrics.Sessions != 6 || r.OutOfSample.Metrics.Sessions != 4 {
			t.Fatalf("row %s: %+v", r.Variant, r)
		}
		if len(r.InSample.Equity) == 0 || len(r.InSample.Equity) > maxCurvePoints {
			t.Fatalf("equity points: %d", len(r.InSample.Equity))
		}
	}
	if c.Rows[1].Label != "Tight" || c.Rows[1].InSample.Limits.MaxTradesPerDay != 1 {
		t.Fatalf("variant not applied: %+v", c.Rows[1].InSample.Limits)
	}
	if st.runs[1].Request.Profile != "tight" || !strings.Contains(st.runs[1].Name, "Tight · in-sample") {
		t.Fatalf("sub-run: %q %q", st.runs[1].Request.Profile, st.runs[1].Name)
	}
	if c.AI == nil || c.AI.Available || !strings.Contains(c.AI.Reason, "No stored local-AI reviews") {
		t.Fatalf("AI should be unavailable: %+v", c.AI)
	}
	if s := c.Summary(); s.Best == "" || !reflect.DeepEqual(s.Variants, req.Variants) {
		t.Fatalf("summary: %+v", s)
	}
}

func TestCompareAIGate(t *testing.T) {
	st := &memStore{}
	// Find the real signal UIDs, then store a veto for every one of them.
	src := newFakeSource("AAA")
	plain, err := Run(context.Background(), src, scratch, testConfig(t), Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-20"})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Metrics.Trades == 0 {
		t.Fatal("need trades")
	}
	verdicts := map[string]AIVerdict{}
	cfg := testConfig(t)
	cfg.AIGate = func(uid string) (bool, string, bool) {
		verdicts[uid] = AIVerdict{Reason: "AI recommends HOLD"}
		return true, "", false
	}
	if _, err := Run(context.Background(), src, scratch, cfg, Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-20"}); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, st, verdicts)
	job, err := m.Compare(CompareRequest{Request: Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-20"},
		Variants: []string{VariantCurrent}, AICompare: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, m); j.Status != "done" || j.StepsTotal != 2 { // current full run is reused as "without AI"
		t.Fatalf("job: %+v", j)
	}
	ai := st.cmps[job.ID].AI
	if ai == nil || !ai.Available || ai.WithoutAI == nil || ai.WithAI == nil || ai.StoredReviews != len(verdicts) {
		t.Fatalf("ai: %+v", ai)
	}
	if ai.WithoutAI.Metrics.NetPnL != plain.Metrics.NetPnL || ai.WithAI.Metrics.Trades != 0 || ai.WithAI.Metrics.AIGate.Vetoed == 0 {
		t.Fatalf("ai results: without %+v with %+v", ai.WithoutAI.Metrics, ai.WithAI.Metrics)
	}
}

func TestCompareValidatesAndCancels(t *testing.T) {
	st := &memStore{}
	m := newTestManager(t, st, nil)
	base := Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-27"}
	for _, bad := range []CompareRequest{
		{Request: base},
		{Request: base, Variants: []string{"current", "current"}},
		{Request: base, Variants: []string{"a", "b", "c", "d", "e"}},
		{Request: base, Variants: []string{"current"}, OOSPct: 5},
		{Request: base, Variants: []string{"nope"}},
		{Request: base, Variants: []string{"current"}, Folds: 3},
		{Request: base, Variants: []string{"current"}, OOSPct: 30, Folds: 5},
	} {
		if _, err := m.Compare(bad, false); err == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}
	if _, err := m.Start(Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-20", Profile: "nope"}, false); err == nil {
		t.Fatal("unknown profile should be refused")
	}
	if err := m.Cancel(); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("cancel idle: %v", err)
	}
	// Too few sessions to split fails cleanly.
	if _, err := m.Compare(CompareRequest{Request: Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-19"},
		Variants: []string{"current"}, OOSPct: 50}, false); err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, m); j.Status != "failed" || !strings.Contains(j.Error, "too few") {
		t.Fatalf("split failure: %+v", j)
	}
	// A long comparison can be cancelled.
	if _, err := m.Compare(CompareRequest{Request: Request{Symbols: []string{"AAA"}, From: "2026-11-02", To: "2026-12-18"},
		Variants: []string{"current", "tight"}}, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := m.Cancel(); err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, m); j.Status != "cancelled" {
		t.Fatalf("cancel: %+v", j)
	}
	if len(st.cmps) != 0 {
		t.Fatal("a cancelled comparison must not be saved")
	}
}

func TestSplitDays(t *testing.T) {
	var days []string
	for i := range 40 {
		days = append(days, time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format(time.DateOnly))
	}
	for _, folds := range []int{1, 2, 3, 4} {
		got, err := splitDays(days, 30, folds)
		if err != nil || len(got) != folds {
			t.Fatalf("%d folds: %v %v", folds, got, err)
		}
		at := 0 // index of the next expected held-out day
		for i, f := range got {
			in, cut, end := slices.Index(days, f.InFrom), slices.Index(days, f.OutFrom), slices.Index(days, f.OutTo)
			if days[cut-1] != f.InTo || cut-in != f.InSessions || end-cut+1 != f.OutSessions || f.InSessions != got[0].InSessions {
				t.Errorf("%d folds, window %d: %+v", folds, i, f)
			}
			if i > 0 && cut != at {
				t.Errorf("%d folds: held-out period %d starts at %d, want %d (no gap, no overlap)", folds, i, cut, at)
			}
			at = end + 1
		}
		if at != len(days) || got[0].InFrom != days[0] {
			t.Errorf("%d folds do not cover the range: %+v", folds, got)
		}
	}
	if _, err := splitDays(days[:10], 30, 4); err == nil {
		t.Error("10 sessions cannot hold 4 periods")
	}
}

func TestCompareRollingPeriods(t *testing.T) {
	st := &memStore{}
	m := newTestManager(t, st, nil)
	job, err := m.Compare(CompareRequest{Request: Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-27"},
		Variants: []string{VariantCurrent, "tight"}, OOSPct: 40, Folds: 2}, false)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, m); j.Status != "done" || j.StepsTotal != 8 {
		t.Fatalf("job: %+v", j)
	}
	c := st.cmps[job.ID]
	if c.Split != nil || len(c.Folds) != 2 || len(c.Rows) != 2 || c.WalkForward == nil || c.Summary().Folds != 2 || c.Summary().Best == "" {
		t.Fatalf("comparison: %+v", c)
	}
	if c.Folds[0].OutTo >= c.Folds[1].OutFrom || c.Folds[1].OutTo != "2026-11-27" {
		t.Errorf("folds: %+v", c.Folds)
	}
	var followed int64
	for i, f := range c.Folds {
		for _, r := range c.Rows {
			if r.Full != nil || r.InSample != nil || r.OutOfSample != nil || r.Folds[i].InSample.From != f.InFrom || r.Folds[i].OutOfSample.To != f.OutTo {
				t.Fatalf("row %s fold %d: %+v", r.Variant, i, r)
			}
			if r.Variant == f.Selected {
				followed += int64(r.Folds[i].OutOfSample.Metrics.NetPnL)
			}
		}
	}
	if int64(c.WalkForward.NetPnL) != followed || c.WalkForward.Periods != 2 {
		t.Errorf("walk-forward %+v, want %d", c.WalkForward, followed)
	}
	for _, r := range c.Rows {
		if want := r.Folds[0].OutOfSample.Metrics.NetPnL + r.Folds[1].OutOfSample.Metrics.NetPnL; r.HeldOut.NetPnL != want {
			t.Errorf("%s held-out total %v, want %v", r.Variant, r.HeldOut.NetPnL, want)
		}
	}
	if !strings.Contains(st.runs[2].Name, "out-of-sample 1 of 2") {
		t.Errorf("run name %q", st.runs[2].Name)
	}
}

func TestSumHeldOut(t *testing.T) {
	seg := func(p money.Cents) *Segment { return &Segment{Metrics: Metrics{NetPnL: p, Trades: 2}} }
	h := sumHeldOut([]*Segment{seg(500), seg(-100), seg(-150)})
	if *h != (HeldOut{NetPnL: 250, Trades: 6, Periods: 3, Profitable: 1, WithoutBest: -250}) {
		t.Errorf("held out: %+v", h)
	}
	w := compareWarnings(Comparison{Rows: []CompareRow{{HeldOut: h}}, WalkForward: h})
	if !strings.Contains(strings.Join(w, "\n"), "Only 1 of 3 held-out periods made money") {
		t.Errorf("warnings: %v", w)
	}
}

// Data problems reach the comparison, and one lookup serves every variant.
func TestCompareReportsDataWarnings(t *testing.T) {
	st := &memStore{}
	m := newTestManager(t, st, nil)
	calls := 0
	base := m.cfg.Config
	m.cfg.Config = func() Config {
		c := base()
		c.Splits = func(context.Context, []string, string, string) ([]market.Split, error) {
			if calls++; calls > 1 {
				return nil, nil // Alpaca is back: too late for this comparison
			}
			return nil, errors.New("offline")
		}
		return c
	}
	job, err := m.Compare(CompareRequest{Request: Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-11-18"},
		Variants: []string{VariantCurrent, "tight"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, m); j.Status != "done" {
		t.Fatalf("job: %+v", j)
	}
	w := strings.Join(st.cmps[job.ID].Warnings, "\n")
	if calls != 1 || strings.Count(w, "could not be checked (offline)") != 1 {
		t.Errorf("%d lookups, warnings: %s", calls, w)
	}
}
