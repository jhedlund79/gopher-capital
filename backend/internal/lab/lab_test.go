package lab_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/lab"
	"github.com/jhedlund79/gopher-capital/backend/internal/lab/labstore"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/rules"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// fakeSource: weekdays, 5-minute bars, a random walk with a high-volume
// rally late morning on alternate days.
type fakeSource struct {
	cal  *market.Calendar
	bars map[string][]market.Bar
}

func newFakeSource(days int, symbols ...string) *fakeSource {
	first := time.Date(2026, 10, 1, 13, 30, 0, 0, time.UTC) // 9:30 EDT
	var sessions []market.Session
	for d := 0; len(sessions) < days; d++ {
		day := first.AddDate(0, 0, d)
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		open := time.Date(day.Year(), day.Month(), day.Day(), 9, 30, 0, 0, market.Exchange).UTC()
		sessions = append(sessions, market.Session{Date: day.Format(time.DateOnly), Open: open, Close: open.Add(390 * time.Minute)})
	}
	src := &fakeSource{cal: market.NewCalendar(sessions, "2026-08-01", "2027-03-31"), bars: map[string][]market.Bar{}}
	for i, sym := range symbols {
		rng := rand.New(rand.NewPCG(uint64(i+1), 42))
		price := 20.0 + float64(i)*5
		for si, s := range sessions {
			for k := 0; k < 78; k++ {
				start := s.Open.Add(time.Duration(k) * 5 * time.Minute)
				drift := (rng.Float64() - 0.5) * 0.004
				vol := int64(10000 + rng.IntN(2000))
				if si%2 == 0 && k >= 12 && k < 24 {
					drift, vol = 0.004, 40000
				}
				if si%2 == 0 && k >= 30 && k < 40 {
					drift = -0.003
				}
				o, c := price, price*(1+drift)
				src.bars[sym] = append(src.bars[sym], market.Bar{Symbol: sym, Timeframe: "5Min", Start: start, Open: o,
					High: math.Max(o, c) * 1.0008, Low: math.Min(o, c) * 0.9992, Close: c, Volume: vol, TradeCount: 50,
					VWAP: (o + c) / 2, Feed: market.FeedIEX})
				price = c
			}
		}
	}
	return src
}

func (f *fakeSource) StoredCalendar(context.Context, time.Time, time.Time) (*market.Calendar, error) {
	return f.cal, nil
}
func (f *fakeSource) StoredBars(_ context.Context, sym string, _ market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	var out []market.Bar
	for _, b := range f.bars[sym] {
		if !b.Start.Before(from) && b.Start.Before(to) {
			out = append(out, b)
		}
	}
	return out, nil
}
func (f *fakeSource) Feed() market.Feed                         { return market.FeedIEX }
func (f *fakeSource) ValidationConfig() market.ValidationConfig { return market.ValidationConfig{} }
func (f *fakeSource) coverage(context.Context) ([]lab.Coverage, error) {
	var out []lab.Coverage
	for sym, bs := range f.bars {
		out = append(out, lab.Coverage{Symbol: sym, First: bs[0].Start, Last: bs[len(bs)-1].Start, Bars: len(bs)})
	}
	return out, nil
}

// fakeAI answers with scripted responses in order.
type fakeAI struct {
	mu        sync.Mutex
	responses []string
	prompts   []string
}

func (f *fakeAI) Name() string { return "fake" }
func (f *fakeAI) Models(context.Context) ([]ai.ModelInfo, error) {
	return nil, nil
}
func (f *fakeAI) Chat(_ context.Context, model string, req ai.ChatRequest) (ai.ChatResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, req.User)
	if len(req.Schema) == 0 || !json.Valid(req.Schema) {
		return ai.ChatResult{}, errors.New("no schema")
	}
	if len(f.responses) == 0 {
		return ai.ChatResult{}, errors.New("ollama unreachable")
	}
	r := f.responses[0]
	f.responses = f.responses[1:]
	return ai.ChatResult{Model: model, Content: r, Latency: time.Millisecond}, nil
}

const trendSpec = `{"version":1,"name":"Morning trend","entry":{"all":[
 {"left":{"feature":"close"},"op":">","right":{"feature":"ema","period":5}},
 {"left":{"feature":"roc_pct","period":3},"op":">","right":{"value":0.5}}]},
 "window":{"start_minute":30,"end_minute":200},"stop":{"type":"percent","value":1},"target":{"type":"percent","value":2},
 "max_hold_minutes":60}`

func answer(specs ...string) string {
	items := make([]string, len(specs))
	for i, s := range specs {
		items[i] = `{"rationale":"Rides the late-morning rally.\u0007 ","spec":` + s + `}`
	}
	return `{"strategies":[` + strings.Join(items, ",") + `]}`
}

type env struct {
	db    *storage.DB
	mgr   *strategy.Manager
	lab   *lab.Lab
	ai    *fakeAI
	src   *fakeSource
	audit []string
}

func newEnv(t *testing.T, days int) *env {
	t.Helper()
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mgr, err := strategy.NewManager(ctx, db.Strategies())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{db: db, mgr: mgr, ai: &fakeAI{}, src: newFakeSource(days, "AAA", "BBB")}
	var mu sync.Mutex
	e.lab = lab.New(ctx, lab.Config{
		Store: labstore.New(db), Registry: mgr, Source: e.src,
		NewScratch: func(ctx context.Context) (backtest.Scratch, error) { return storage.OpenScratch(ctx) },
		BaseConfig: func() backtest.Config {
			return backtest.Config{Strategies: mgr.All(), Timeframe: "5Min", Limits: risk.DefaultLimits(), StartingCapital: 100000,
				EODExitMinutes: 10, HistorySessions: 6, FallbackSpreadBps: 20,
				Execution: sim.Config{SlippageBps: 5, SellFeeBps: 0.3, Fractional: true}}
		},
		Coverage: e.src.coverage,
		Universe: func() []string { return []string{"BBB"} },
		AI:       &lab.AISource{Provider: e.ai, Model: func() string { return "test-model" }},
		Audit: func(_ context.Context, action string, _ map[string]any) {
			mu.Lock()
			e.audit = append(e.audit, action)
			mu.Unlock()
		},
	})
	return e
}

func TestSeedsAreValidAndDistinct(t *testing.T) {
	specs, why := lab.SeedSpecs()
	seen := map[string]bool{}
	for i, s := range specs {
		if _, err := rules.Compile(s); err != nil || why[i] == "" || seen[s.ID()] {
			t.Fatalf("seed %d: %v", i, err)
		}
		seen[s.ID()] = true
	}
	c, err := lab.SeedSource{}.Propose(context.Background(), candidates.History{}, 2)
	if err != nil || len(c) != 2 || c[0].Kind != candidates.KindRules || c[0].Source != "lab:seed" {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestParseProposal(t *testing.T) {
	now := time.Now()
	good := answer(trendSpec, `{"version":1,"name":"x"}`, strings.Replace(trendSpec, `"version":1`, `"version":1,"exec":"os.system"`, 1))
	c, errs := lab.ParseProposal(good, "m", now, 5)
	if len(c) != 1 || len(errs) != 2 || c[0].Model != "m" || c[0].Source != "lab:ai" {
		t.Fatalf("%d valid, errors %v", len(c), errs)
	}
	if strings.ContainsRune(c[0].Rationale, '\a') || strings.HasSuffix(c[0].Rationale, " ") {
		t.Fatalf("rationale not cleaned: %q", c[0].Rationale)
	}
	if c, errs := lab.ParseProposal("not json", "m", now, 5); len(c) != 0 || len(errs) != 1 {
		t.Fatal("accepted non-JSON")
	}
	if c, errs := lab.ParseProposal(answer(trendSpec, trendSpec), "m", now, 1); len(c) != 1 || len(errs) != 1 {
		t.Fatalf("max not enforced: %d %v", len(c), errs)
	}
	if c, _ := lab.ParseProposal(`{"strategies":[]}`, "m", now, 5); len(c) != 0 {
		t.Fatal("empty answer produced candidates")
	}
}

func TestAISourceRetriesWithFeedback(t *testing.T) {
	f := &fakeAI{responses: []string{`{"strategies":[{"rationale":"r","spec":{"version":1,"name":"bad"}}]}`, answer(trendSpec)}}
	s := &lab.AISource{Provider: f, Model: func() string { return "m" }}
	c, attempts, err := s.ProposeTrace(context.Background(), candidates.History{From: "2026-10-01", To: "2026-11-30", Symbols: []string{"AAA"}}, 2)
	if err != nil || len(c) != 1 || len(attempts) != 2 {
		t.Fatalf("err %v, %d candidates, %d attempts", err, len(c), len(attempts))
	}
	if !strings.Contains(f.prompts[1], "previous answer was rejected") || !strings.Contains(f.prompts[0], "or_high") {
		t.Fatal("retry prompt lacks feedback or the guide")
	}
	f = &fakeAI{responses: []string{"{}", "{}", "{}", answer(trendSpec)}}
	s.Provider = f
	if _, attempts, err := s.ProposeTrace(context.Background(), candidates.History{}, 2); err == nil || len(attempts) != lab.MaxAttempts {
		t.Fatalf("expected failure after %d attempts, got %v / %d", lab.MaxAttempts, err, len(attempts))
	}
	if _, _, err := (&lab.AISource{Provider: f, Model: func() string { return "" }}).ProposeTrace(context.Background(), candidates.History{}, 1); err == nil {
		t.Fatal("no model accepted")
	}
}

func TestScoreGates(t *testing.T) {
	g := lab.DefaultGates()
	good := lab.Metrics{Trades: 20, Wins: 12, Losses: 8, NetPnL: 500, ReturnPct: 5, ProfitFactor: 1.5, MaxDrawdownPct: 2}
	s, ok, why := lab.Score(good, good, g)
	if !ok || len(why) != 0 || s <= 0 {
		t.Fatalf("good result failed: %v %v %v", s, ok, why)
	}
	bad := good
	bad.NetPnL, bad.ReturnPct, bad.ProfitFactor = -100, -1, 0.8
	s2, ok, why := lab.Score(good, bad, g)
	if ok || len(why) < 2 || s2 >= s {
		t.Fatalf("bad out-of-sample passed: %v %v %v", s2, ok, why)
	}
	few := good
	few.Trades = 2
	if _, ok, _ := lab.Score(good, few, g); ok {
		t.Fatal("too few trades passed")
	}
}

func TestPlanUsesFullHistory(t *testing.T) {
	e := newEnv(t, 20)
	p, err := e.lab.Plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(p.Symbols, ",") != "AAA,BBB" || p.InSessions+p.OutSessions != 20 || p.OutSessions != 6 || p.InTo >= p.OutFrom {
		t.Fatalf("plan %+v", p)
	}
	tiny := newEnv(t, 4)
	if _, err := tiny.lab.Plan(context.Background()); !errors.Is(err, lab.ErrNoHistory) {
		t.Fatalf("expected ErrNoHistory, got %v", err)
	}
}

func TestLabRunEvaluateActivateRetire(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, 24)
	e.ai.responses = []string{answer(trendSpec)}
	run, err := e.lab.RunNow(ctx, lab.RunOptions{Max: 2, Trigger: "test"})
	if err != nil {
		t.Fatalf("run: %v (%+v)", err, run)
	}
	specs, _ := lab.SeedSpecs()
	if run.Status != "done" || !run.UseAI || len(run.Candidates) != len(specs)+1 {
		t.Fatalf("run %+v", run)
	}
	for _, c := range run.Candidates {
		if c.Outcome != "evaluated" || c.Score == nil {
			t.Fatalf("candidate %+v", c)
		}
	}
	stored, err := e.lab.GetRun(ctx, run.ID)
	if err != nil || len(stored.Attempts) != 1 || stored.Attempts[0].Response == "" {
		t.Fatalf("stored run %v %+v", err, stored.Attempts)
	}
	if runs, _ := e.lab.ListRuns(ctx, 10); len(runs) != 1 || runs[0].Attempts != nil {
		t.Fatal("run list")
	}
	all, err := e.lab.List(ctx, "", 50)
	if err != nil || len(all) != len(specs)+1 {
		t.Fatalf("list %v %d", err, len(all))
	}
	var trend lab.RuleStrategy
	for _, r := range all {
		if r.Evaluation == nil || len(r.Rules) == 0 || (r.Status != lab.StatusCandidate && r.Status != lab.StatusRejected) {
			t.Fatalf("rule %s: %+v", r.ID, r)
		}
		if r.Name == "Morning trend" {
			trend = r
		}
	}
	if trend.ID == "" || trend.Source != "lab:ai" || trend.Model != "test-model" || trend.Rationale != "Rides the late-morning rally." {
		t.Fatalf("AI strategy %+v", trend)
	}
	ev := trend.Evaluation
	if ev.InSample.RunID == "" || ev.OutOfSample.From <= ev.InSample.To || ev.InSample.Metrics.Trades+ev.OutOfSample.Metrics.Trades == 0 {
		t.Fatalf("evaluation %+v", ev)
	}

	// A second run proposes the same spec: duplicate, no re-evaluation.
	e.ai.responses = []string{answer(trendSpec)}
	run2, err := e.lab.RunNow(ctx, lab.RunOptions{Max: 1})
	if err != nil || len(run2.Candidates) != 1 || run2.Candidates[0].Outcome != "duplicate" {
		t.Fatalf("second run %v %+v", err, run2.Candidates)
	}
	// AI off: seeds already stored, nothing to do.
	run3, err := e.lab.RunNow(ctx, lab.RunOptions{NoAI: true})
	if err != nil || len(run3.Candidates) != 0 || len(run3.Notes) == 0 {
		t.Fatalf("seed-only run %v %+v", err, run3)
	}

	// A strategy that failed its gates cannot be activated.
	rejected := 0
	for _, r := range all {
		if r.Status == lab.StatusRejected {
			rejected++
			if err := e.lab.Activate(ctx, r.ID, "api", ""); !errors.Is(err, lab.ErrInvalidStatus) {
				t.Fatalf("rejected %s activated: %v", r.ID, err)
			}
		}
	}
	t.Logf("%d of %d rule strategies rejected", rejected, len(all))

	// Activate: registered and enabled, usable by backtests.
	if err := e.lab.Activate(ctx, trend.ID, "api", "looks good"); err != nil {
		t.Fatal(err)
	}
	if st, ok := e.mgr.Get(trend.ID); !ok || !e.mgr.IsEnabled(trend.ID) || st.ParamsHash() != trend.SpecHash {
		t.Fatal("not registered/enabled")
	}
	got, _ := e.lab.Get(ctx, trend.ID)
	if got.Status != lab.StatusActive || !got.Enabled || got.StatusReason != "looks good" {
		t.Fatalf("after activate %+v", got)
	}
	// Re-evaluating an active strategy keeps it active.
	c := candidates.Candidate{Kind: candidates.KindRules, RuleSpec: got.Spec.JSON(), Source: "autopilot"}
	if _, err := e.lab.Evaluate(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.lab.Get(ctx, trend.ID); got.Status != lab.StatusActive {
		t.Fatalf("status changed to %s", got.Status)
	}

	// Restart: a new manager loads active rule strategies.
	mgr2, err := strategy.NewManager(ctx, e.db.Strategies())
	if err != nil {
		t.Fatal(err)
	}
	lab2 := lab.New(ctx, lab.Config{Store: labstore.New(e.db), Registry: mgr2})
	if err := lab2.LoadActive(ctx); err != nil {
		t.Fatal(err)
	}
	if !mgr2.IsEnabled(trend.ID) {
		t.Fatal("active rule strategy not loaded at startup")
	}

	if err := e.lab.Retire(ctx, trend.ID, "api", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.mgr.Get(trend.ID); ok {
		t.Fatal("still registered after retire")
	}
	if got, _ := e.lab.Get(ctx, trend.ID); got.Status != lab.StatusRetired || got.Enabled {
		t.Fatalf("after retire %+v", got)
	}
	if err := e.lab.Retire(ctx, trend.ID, "api", ""); err != nil {
		t.Fatal("retire is not idempotent")
	}
	if err := e.lab.Activate(ctx, "rules-nope-000000", "api", ""); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	for _, want := range []string{"rule_strategy_proposed", "rule_strategy_evaluated", "rule_strategy_activated", "rule_strategy_retired", "lab_run"} {
		found := false
		for _, a := range e.audit {
			found = found || a == want
		}
		if !found {
			t.Errorf("no %s audit event", want)
		}
	}
	// Candidates of the wrong kind or with bad specs fail safe.
	if _, err := e.lab.Evaluate(ctx, candidates.Candidate{Kind: candidates.KindParams}); err == nil {
		t.Fatal("params candidate accepted")
	}
	if _, err := e.lab.Evaluate(ctx, candidates.Candidate{Kind: candidates.KindRules, RuleSpec: json.RawMessage(`{"version":1}`)}); err == nil {
		t.Fatal("invalid spec accepted")
	}
}

func TestStartRunIsExclusiveAndCancellable(t *testing.T) {
	e := newEnv(t, 24)
	if _, err := e.lab.StartRun(lab.RunOptions{NoAI: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.lab.StartRun(lab.RunOptions{NoAI: true}); !errors.Is(err, lab.ErrBusy) {
		t.Fatalf("expected ErrBusy, got %v", err)
	}
	_ = e.lab.Cancel()
	e.lab.Wait()
	cur := e.lab.Current()
	if cur == nil || (cur.Status != "cancelled" && cur.Status != "done") {
		t.Fatalf("current %+v", cur)
	}
	if err := e.lab.Cancel(); !errors.Is(err, lab.ErrNotRunning) {
		t.Fatalf("expected ErrNotRunning, got %v", err)
	}
}
