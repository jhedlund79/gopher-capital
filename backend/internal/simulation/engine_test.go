package simulation_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Monday 2026-12-21: 09:30-16:00 ET = 14:30-21:00 UTC.
var (
	open1  = time.Date(2026, 12, 21, 14, 30, 0, 0, time.UTC)
	close1 = time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)
)

type fakeMarket struct {
	mu     sync.Mutex
	now    time.Time
	quotes map[string]market.Quote
	bars   map[string][]market.Bar
	cal    *market.Calendar
}

func newMarket() *fakeMarket {
	var sessions []market.Session
	for d := 0; d < 45; d++ {
		day := open1.AddDate(0, 0, d)
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		sessions = append(sessions, market.Session{Date: day.Format(time.DateOnly), Open: day, Close: close1.AddDate(0, 0, d)})
	}
	return &fakeMarket{now: open1.Add(30 * time.Minute), quotes: map[string]market.Quote{}, bars: map[string][]market.Bar{},
		cal: market.NewCalendar(sessions, "2026-12-01", "2027-02-28")}
}

func (m *fakeMarket) CachedCalendar(context.Context) (*market.Calendar, error) { return m.cal, nil }
func (m *fakeMarket) Feed() market.Feed                                        { return market.Feed("iex") }
func (m *fakeMarket) Now() time.Time                                           { m.mu.Lock(); defer m.mu.Unlock(); return m.now }
func (m *fakeMarket) set(t time.Time)                                          { m.mu.Lock(); m.now = t; m.mu.Unlock() }

func (m *fakeMarket) quote(sym string, bid, ask float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quotes[sym] = market.Quote{Symbol: sym, BidPrice: bid, AskPrice: ask, Time: m.now}
}

func (m *fakeMarket) StoredQuote(_ context.Context, sym string) (market.QuoteResult, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q, ok := m.quotes[sym]
	if !ok {
		return market.QuoteResult{}, false, nil
	}
	iss := market.ValidateQuote(q, m.now, time.Minute)
	return market.QuoteResult{Quote: q, Issues: iss, Usable: len(iss) == 0}, true, nil
}

func (m *fakeMarket) StoredBars(_ context.Context, sym string, _ market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []market.Bar
	for _, b := range m.bars[sym] {
		if !b.Start.Before(from) && b.Start.Before(to) {
			out = append(out, b)
		}
	}
	return out, nil
}

type env struct {
	db *storage.DB
	m  *fakeMarket
	e  *simulation.Engine
}

func newEnv(t *testing.T, path string, mod func(*simulation.Config)) *env {
	t.Helper()
	if path == "" {
		path = filepath.Join(t.TempDir(), "sim.db")
	}
	db, err := storage.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := newMarket()
	lim := risk.DefaultLimits()
	lim.FractionalShares = false // these scenarios assume whole shares; see TestFractional* for fractions
	cfg := simulation.Config{Limits: lim, Timeframe: "5Min", StartingCapital: 100000, DurationDays: 30}
	if mod != nil {
		mod(&cfg)
	}
	e, err := simulation.NewEngine(db.Simulation(), m, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &env{db: db, m: m, e: e}
}

func signal(uid, sym string, action strategy.Action, at time.Time, stop, target float64) strategy.Signal {
	return strategy.Signal{UID: uid, Symbol: sym, Action: action, GeneratedAt: at, Stop: stop, Target: target}
}

func mustStart(t *testing.T, ev *env) {
	t.Helper()
	if _, err := ev.e.Start(context.Background(), "test"); err != nil {
		t.Fatal(err)
	}
}

func TestEntryTargetExitCycle(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", nil)
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	out := ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99.00, 103.00), true, "ok")
	if out.Status != "order_submitted" || out.Order.FilledQty != money.WholeShares(2) {
		t.Fatalf("entry: %+v", out)
	}
	// Duplicate signal must not double the position.
	if dup := ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99.00, 103.00), true, "ok"); dup.Status == "order_submitted" && dup.Order.ID != out.Order.ID {
		t.Fatalf("duplicate entry: %+v", dup)
	}

	ev.m.set(ev.m.Now().Add(5 * time.Minute))
	ev.m.quote("AAPL", 103.10, 103.12)
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := ev.e.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Valuation.Positions) != 0 || v.Account.Realized <= 0 {
		t.Fatalf("target exit did not happen: %+v %+v", v.Valuation, v.Account)
	}
	trades, _ := ev.db.Simulation().Trades(ctx, v.Account.ID, 10)
	if len(trades) != 1 || trades[0].ExitReason != "target" {
		t.Fatalf("trades %+v", trades)
	}
	if snaps, _ := ev.db.Simulation().Snapshots(ctx, v.Account.ID, time.Time{}, 10); len(snaps) == 0 {
		t.Fatal("no snapshot")
	}
}

func TestAIVetoAndRiskEvents(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", nil)
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	out := ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), false, "AI recommends HOLD")
	if out.Status != "rejected_risk" {
		t.Fatalf("%+v", out)
	}
	evs, _ := ev.db.Simulation().RiskEvents(ctx, "", 10)
	found := false
	for _, e := range evs {
		if e.Kind == "entry_rejected" && e.SignalUID == "u1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no entry_rejected event: %+v", evs)
	}
	// No quote → rejected.
	out = ev.e.HandleSignal(ctx, signal("u2", "MSFT", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	if out.Status != "rejected_risk" {
		t.Fatalf("no-quote entry: %+v", out)
	}
}

func TestStopHitBetweenPolls(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", nil)
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	entryAt := ev.m.Now()
	ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, entryAt, 99.00, 103.00), true, "ok")
	// A bar after entry traded down to 98.50; the quote has since recovered.
	ev.m.bars["AAPL"] = []market.Bar{{Symbol: "AAPL", Timeframe: "5Min", Start: entryAt.Truncate(5 * time.Minute).Add(5 * time.Minute),
		Open: 99.9, High: 100, Low: 98.5, Close: 99.8, Volume: 100}}
	ev.m.set(entryAt.Add(11 * time.Minute))
	ev.m.quote("AAPL", 99.80, 99.82)
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ := ev.e.Status(ctx)
	trades, _ := ev.db.Simulation().Trades(ctx, v.Account.ID, 10)
	if len(trades) != 1 || trades[0].ExitReason != "stop" || trades[0].ExitPrice > 99.00 {
		t.Fatalf("stop exit: %+v", trades)
	}
}

func TestEndOfDayAndDailyLossHalt(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", func(c *simulation.Config) { c.Limits.DailyLossLimit = 150 })
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 97.00, 110.00), true, "ok")
	// Price falls $1 on 1 share... qty is 1 (risk $3.05/share); loss > $1.50.
	ev.m.set(ev.m.Now().Add(time.Minute))
	ev.m.quote("AAPL", 98.00, 98.02)
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ := ev.e.Status(ctx)
	if v.Day == nil || !v.Day.Halted || len(v.Valuation.Positions) != 0 {
		t.Fatalf("halt/flatten: day=%+v positions=%+v", v.Day, v.Valuation.Positions)
	}
	out := ev.e.HandleSignal(ctx, signal("u2", "MSFT", strategy.ActionEnterLong, ev.m.Now(), 97, 110), true, "ok")
	if out.Status != "rejected_risk" {
		t.Fatalf("entry after halt: %+v", out)
	}

	// Next day: halt clears; a position near the close is exited.
	next := open1.AddDate(0, 0, 1)
	ev.m.set(next.Add(time.Hour))
	ev.m.quote("MSFT", 99.98, 100.00)
	out = ev.e.HandleSignal(ctx, signal("u3", "MSFT", strategy.ActionEnterLong, ev.m.Now(), 97, 110), true, "ok")
	if out.Status != "order_submitted" {
		t.Fatalf("next-day entry: %+v", out)
	}
	ev.m.set(close1.AddDate(0, 0, 1).Add(-8 * time.Minute))
	ev.m.quote("MSFT", 100.10, 100.12)
	_ = ev.e.Tick(ctx)
	v, _ = ev.e.Status(ctx)
	trades, _ := ev.db.Simulation().Trades(ctx, v.Account.ID, 10)
	if len(trades) != 2 || trades[0].ExitReason != "end_of_day" || trades[1].ExitReason != "daily_loss" {
		t.Fatalf("trades %+v", trades)
	}
}

func TestRestartRecoveryAndReconcile(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sim.db")
	ev := newEnv(t, path, nil)
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	ev.db.Close()

	// "Restart": a new engine on the same database resumes the session.
	ev2 := newEnv(t, path, nil)
	if err := ev2.e.Load(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := ev2.e.Status(ctx)
	if err != nil || v.Session == nil || v.Session.Status != simulation.StatusRunning || len(v.Valuation.Positions) != 1 {
		t.Fatalf("resume: %+v %v", v, err)
	}
	// The same signal after restart must not open a second position.
	ev2.m.quote("AAPL", 99.98, 100.00)
	ev2.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev2.m.Now(), 99, 103), true, "ok")
	ps, _ := ev2.e.Status(ctx)
	if ps.Valuation.Positions[0].Qty != money.WholeShares(2) {
		t.Fatalf("duplicate after restart: %+v", ps.Valuation.Positions)
	}
	if _, err := ev2.db.ExecContext(ctx, `UPDATE accounts SET cash_cents = cash_cents + 1`); err != nil {
		t.Fatal(err)
	}
	ev2.db.Close()

	ev3 := newEnv(t, path, nil)
	if err := ev3.e.Load(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ = ev3.e.Status(ctx)
	if v.Session.Status != simulation.StatusPaused {
		t.Fatalf("tampered book should pause the session, got %s", v.Session.Status)
	}
	if err := ev3.e.Resume(ctx); err == nil {
		t.Fatal("resume must refuse an unreconciled book")
	}
}

func TestSessionEndAndControls(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", nil)
	mustStart(t, ev)
	if _, err := ev.e.Start(ctx, "again"); err == nil {
		t.Fatal("second active session allowed")
	}
	ev.m.quote("AAPL", 99.98, 100.00)
	ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	if err := ev.e.Stop(ctx, "test"); err == nil {
		t.Fatal("stop with open positions allowed")
	}
	if err := ev.e.EmergencyStop(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	v, _ := ev.e.Status(ctx)
	if v.Session.Status != simulation.StatusPaused || len(v.Valuation.Positions) != 0 {
		t.Fatalf("emergency stop: %+v", v)
	}
	if err := ev.e.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	// Past the end date with a flat book → completed.
	ev.m.set(open1.AddDate(0, 0, 31).Add(time.Hour))
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ = ev.e.Status(ctx)
	if v.Session.Status != simulation.StatusCompleted || v.Session.EndedAt == nil {
		t.Fatalf("not completed: %+v", v.Session)
	}
	_ = money.Cents(0)
	_ = broker.Buy
}

func TestEntryFilterBlocksEntriesNotExits(t *testing.T) {
	ctx := context.Background()
	block := false
	ev := newEnv(t, "", func(c *simulation.Config) {
		c.EntryFilter = func(_ context.Context, sym string, _ time.Time) []risk.Gate {
			return []risk.Gate{{Check: risk.Check{Name: "market_regime", Passed: !block, Blocking: true, Detail: "SPY risk-off: new entries blocked"}}}
		}
	})
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	if out := ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok"); out.Status != "order_submitted" {
		t.Fatalf("entry: %+v", out)
	}
	block = true
	ev.m.quote("MSFT", 99.98, 100.00)
	out := ev.e.HandleSignal(ctx, signal("u2", "MSFT", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	if out.Status != "rejected_risk" || out.Reason != "market_regime: SPY risk-off: new entries blocked" {
		t.Fatalf("blocked entry: %+v", out)
	}
	// Exits are never filtered.
	if out := ev.e.HandleSignal(ctx, signal("u3", "AAPL", strategy.ActionExitLong, ev.m.Now(), 0, 0), true, ""); out.Status != "order_submitted" {
		t.Fatalf("exit: %+v", out)
	}
}

func TestContinuousSessionKeepsRunning(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "c.db")
	ev := newEnv(t, path, nil)
	s, err := ev.e.StartContinuous(ctx, "live-like")
	if err != nil || !s.Continuous || s.DurationDays != simulation.ContinuousDays {
		t.Fatalf("%+v %v", s, err)
	}
	ev.m.set(open1.AddDate(0, 0, 400).Add(time.Hour))
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ := ev.e.Status(ctx)
	if v.Session == nil || v.Session.Status != simulation.StatusRunning || !v.Session.Continuous {
		t.Fatalf("continuous session ended: %+v", v.Session)
	}
	// The flag survives a restart (it is derived from the stored duration).
	ev2 := newEnv(t, path, nil)
	if err := ev2.e.Load(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ = ev2.e.Status(ctx)
	if v.Session == nil || !v.Session.Continuous {
		t.Fatalf("after restart: %+v", v.Session)
	}
}

// Leaving costs out is refused on every market that is not a replay without
// costs, so no paper or live run can do it (D-079).
func TestNoCostsOnlyInAReplay(t *testing.T) {
	ev := newEnv(t, "", nil)
	cfg := simulation.Config{Limits: risk.DefaultLimits(), Timeframe: "5Min", StartingCapital: 100000, DurationDays: 30}
	cfg.Execution.NoCosts = true
	if _, err := simulation.NewEngine(ev.db.Simulation(), ev.m, cfg); err == nil {
		t.Fatal("an ordinary market was accepted without costs")
	}
	free := freeMarket{ev.m}
	if _, err := simulation.NewEngine(ev.db.Simulation(), free, cfg); err != nil {
		t.Fatal(err)
	}
	outside := cfg
	outside.NewBroker = func(sim.Store, sim.PriceSource, sim.Config) (simulation.ExecBroker, error) { return nil, nil }
	if _, err := simulation.NewEngine(ev.db.Simulation(), free, outside); err == nil {
		t.Fatal("an outside broker was accepted without costs")
	}
	cfg.Execution.NoCosts = false
	if _, err := simulation.NewEngine(ev.db.Simulation(), free, cfg); err == nil {
		t.Fatal("a market without costs was accepted for a run with costs")
	}
}

type freeMarket struct{ simulation.Market }

func (freeMarket) NoCosts() bool { return true }

// On 2026-12-23 META was sold by its stop on an IEX bid of 723.05 while
// trades went on at 729.50 and the ask was 730.15 (D-083).
func TestFarAwayBidDoesNotTriggerStop(t *testing.T) {
	for _, c := range []struct {
		name     string
		bid, ask float64
		low      float64 // of a completed bar after entry, 0 for none
		sold     bool
	}{
		{"wide quote, ask above the stop", 98.10, 99.95, 0, false},
		{"wide quote, a bar traded at the stop", 98.10, 99.95, 98.90, true},
		{"wide quote, ask fell to the stop too", 98.10, 98.95, 0, true},
		{"narrow quote around the stop", 98.95, 99.05, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			ev := newEnv(t, "", nil)
			mustStart(t, ev)
			ev.m.quote("AAPL", 99.98, 100.00)
			entryAt := ev.m.Now()
			ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, entryAt, 99.00, 103.00), true, "ok")
			if c.low > 0 {
				ev.m.bars["AAPL"] = []market.Bar{{Symbol: "AAPL", Timeframe: "5Min", Start: entryAt.Truncate(5 * time.Minute).Add(5 * time.Minute),
					Open: 99.9, High: 100, Low: c.low, Close: 99.8, Volume: 100}}
			}
			ev.m.set(entryAt.Add(11 * time.Minute))
			ev.m.quote("AAPL", c.bid, c.ask)
			if err := ev.e.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			v, _ := ev.e.Status(ctx)
			if len(v.Valuation.Positions) == 0 != c.sold {
				t.Fatalf("sold = %v, want %v", !c.sold, c.sold)
			}
			trades, _ := ev.db.Simulation().Trades(ctx, v.Account.ID, 10)
			if c.sold && (len(trades) != 1 || trades[0].ExitReason != "stop") {
				t.Fatalf("trades: %+v", trades)
			}
		})
	}
}

// A far-away bid must not count as a loss while the last trades say otherwise.
func TestFarAwayBidDoesNotCountAsLoss(t *testing.T) {
	for _, c := range []struct {
		name  string
		close float64 // of the last completed bar, 0 for none
		age   time.Duration
		mark  float64
		halt  bool
	}{
		{"last trades near the ask", 99.90, 0, 99.90, false},
		{"last trades above the ask", 101, 0, 100, false},
		{"no bar: the bid counts", 0, 0, 80, true},
		{"old bar: the bid counts", 99.90, 20 * time.Minute, 80, true},
		{"the price really fell", 80.10, 0, 80.10, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			ev := newEnv(t, "", nil)
			mustStart(t, ev)
			ev.m.quote("AAPL", 99.98, 100.00)
			entryAt := ev.m.Now()
			ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, entryAt, 99.00, 103.00), true, "ok")
			start := entryAt.Truncate(5 * time.Minute).Add(5 * time.Minute)
			if c.close > 0 {
				ev.m.bars["AAPL"] = []market.Bar{{Symbol: "AAPL", Timeframe: "5Min", Start: start, Open: 100, High: 101, Low: min(c.close, 99.5), Close: c.close, Volume: 100}}
			}
			ev.m.set(start.Add(5*time.Minute + time.Second + c.age))
			ev.m.quote("AAPL", 80, 100) // 2 shares: $40 under cost, over the daily limit
			v, err := ev.e.Status(ctx)
			if err != nil || len(v.Valuation.Positions) != 1 {
				t.Fatalf("%+v %v", v.Valuation, err)
			}
			if got := v.Valuation.Positions[0].Mark; got != c.mark {
				t.Fatalf("mark %v, want %v", got, c.mark)
			}
			if err := ev.e.Tick(ctx); err != nil {
				t.Fatal(err)
			}
			if v, _ = ev.e.Status(ctx); v.Day.Halted != c.halt {
				t.Fatalf("daily loss halt = %v, want %v", v.Day.Halted, c.halt)
			}
		})
	}
}

// Alpaca refuses fractions of some stocks (KORU, 2026-12-24): those entries
// are sized in whole shares, others stay fractional.
func TestWholeSharesOnlyStock(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", func(c *simulation.Config) {
		c.Limits.FractionalShares, c.Execution.Fractional = true, true
		c.WholeSharesOnly = func(s string) bool { return s == "KORU" }
	})
	mustStart(t, ev)
	for _, sym := range []string{"KORU", "AAPL"} {
		ev.m.quote(sym, 29.98, 30.00)
		out := ev.e.HandleSignal(ctx, signal("u-"+sym, sym, strategy.ActionEnterLong, ev.m.Now(), 29.30, 32.00), true, "ok")
		if out.Status != "order_submitted" {
			t.Fatalf("%s: %+v", sym, out)
		}
		if whole := out.Order.Qty%money.ShareUnit == 0; whole != (sym == "KORU") {
			t.Errorf("%s: bought %s shares", sym, out.Order.Qty)
		}
	}
}
