package simulation_test

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

func risingStop(c *simulation.Config) { c.Limits.RisingStop = true }

// step moves time to the start of the next bar + 1s after a completed bar.
func (ev *env) step(t *testing.T, o, h, l, c float64) {
	t.Helper()
	start := ev.m.Now().Truncate(5 * time.Minute)
	if !ev.m.Now().Equal(start) && ev.m.Now().Sub(start) > 5*time.Second {
		start = start.Add(5 * time.Minute)
	}
	ev.m.bars["AAPL"] = append(ev.m.bars["AAPL"], market.Bar{Symbol: "AAPL", Timeframe: "5Min", Start: start, Open: o, High: h, Low: l, Close: c, Volume: 100})
	ev.m.set(start.Add(5*time.Minute + time.Second))
	ev.m.quote("AAPL", c-0.01, c+0.01)
	if err := ev.e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (ev *env) position(t *testing.T) (broker.Position, bool) {
	t.Helper()
	v, err := ev.e.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Valuation.Positions) == 0 {
		return broker.Position{}, false
	}
	return v.Valuation.Positions[0].Position, true
}

func (ev *env) lastExit(t *testing.T) broker.Trade {
	t.Helper()
	v, _ := ev.e.Status(context.Background())
	tr, err := ev.db.Simulation().Trades(context.Background(), v.Account.ID, 10)
	if err != nil || len(tr) != 1 {
		t.Fatalf("trades %+v %v", tr, err)
	}
	return tr[0]
}

func enterAAPL(t *testing.T, mod func(*simulation.Config)) *env {
	ev := newEnv(t, "", mod)
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.99, 100.00)
	out := ev.e.HandleSignal(context.Background(), signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99.00, 110.00), true, "ok")
	if out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	return ev
}

func TestRisingStopFollowsPriceUpOnly(t *testing.T) {
	ev := enterAAPL(t, risingStop)
	ev.step(t, 100, 100.9, 99.5, 100.6) // +0.6R: not yet
	if p, _ := ev.position(t); p.Stop != 9900 {
		t.Fatalf("raised too early: %s", p.Stop)
	}
	ev.step(t, 100.6, 102.2, 100.5, 102) // about +2R: one R below 102
	p, ok := ev.position(t)
	if !ok || p.Stop < 10080 || p.Stop > 10100 {
		t.Fatalf("stop %s", p.Stop)
	}
	raised := p.Stop
	// The first bar's low (99.50) is under the raised stop but came before
	// it: the position must survive that, and a small dip.
	ev.step(t, 102, 102.1, 101.3, 101.5)
	if p, ok = ev.position(t); !ok || p.Stop != raised {
		t.Fatalf("a dip above the stop must change nothing: %v %s", ok, p.Stop)
	}
	ev.step(t, 101.5, 101.6, 100.7, 101.4) // trades through it and recovers
	if _, ok = ev.position(t); ok {
		t.Fatal("raised stop did not trigger")
	}
	if tr := ev.lastExit(t); tr.ExitReason != "trailing_stop" || tr.ExitPrice > raised.Dollars() || tr.NetPnL <= 0 {
		t.Fatalf("%+v", tr)
	}
}

func TestRisingStopOffByDefault(t *testing.T) {
	ev := enterAAPL(t, nil)
	ev.step(t, 100, 104, 100, 104)
	if p, _ := ev.position(t); p.Stop != 9900 {
		t.Fatalf("stop moved while the rule is off: %s", p.Stop)
	}
}

func TestRisingStopExitsWhenPriceAlreadyFellBack(t *testing.T) {
	ev := enterAAPL(t, risingStop)
	start := ev.m.Now().Truncate(5 * time.Minute).Add(5 * time.Minute)
	// The app was away while the price ran to 103 and came back to 100.50.
	ev.m.bars["AAPL"] = []market.Bar{
		{Symbol: "AAPL", Timeframe: "5Min", Start: start, Open: 100, High: 103, Low: 100, Close: 103, Volume: 1},
		{Symbol: "AAPL", Timeframe: "5Min", Start: start.Add(5 * time.Minute), Open: 103, High: 103, Low: 100.4, Close: 100.5, Volume: 1}}
	ev.m.set(start.Add(10*time.Minute + time.Second))
	ev.m.quote("AAPL", 100.5, 100.52)
	if err := ev.e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tr := ev.lastExit(t); tr.ExitReason != "trailing_stop" || tr.ExitPrice < 100.4 {
		t.Fatalf("should sell at the market now: %+v", tr)
	}
}

// history fills sessions of five-minute bars before now from a return series.
func (ev *env) history(sym string, days int, ret func(i int) float64) {
	px, i := 100.0, 0
	var bars []market.Bar
	first := open1.AddDate(0, 0, -days)
	for d := 0; d < days; d++ {
		for k := 0; k < 78; k++ {
			px *= math.Exp(ret(i))
			i++
			bars = append(bars, market.Bar{Symbol: sym, Timeframe: "5Min", Start: first.AddDate(0, 0, d).Add(time.Duration(k) * 5 * time.Minute), Close: px, Volume: 1})
		}
	}
	ev.m.bars[sym] = bars
}

func TestSimilarStockLimit(t *testing.T) {
	ctx := context.Background()
	wave := func(i int) float64 { return 0.001 * math.Sin(float64(i)*0.37) }
	other := func(i int) float64 { return 0.001 * math.Cos(float64(i)*0.113) }
	enter := func(on bool, sym string) simulation.SignalOutcome {
		ev := newEnv(t, "", func(c *simulation.Config) { c.Limits.LimitSimilar = on })
		mustStart(t, ev)
		ev.history("NVDA", 9, wave)
		ev.history("AMD", 9, func(i int) float64 { return 1.4*wave(i) + 0.1*other(i) })
		ev.history("KO", 9, other)
		ev.history("INV", 9, func(i int) float64 { return -wave(i) })
		for _, s := range []string{"NVDA", "AMD", "KO", "NEW", "INV"} {
			ev.m.quote(s, 99.98, 100.00)
		}
		if out := ev.e.HandleSignal(ctx, signal("a", "NVDA", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok"); out.Status != "order_submitted" {
			t.Fatalf("first entry %+v", out)
		}
		return ev.e.HandleSignal(ctx, signal("b", sym, strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	}
	if out := enter(true, "AMD"); out.Status != "rejected_risk" || !strings.Contains(out.Reason, "similar_stock: correlation with NVDA") {
		t.Fatalf("look-alike allowed: %+v", out)
	}
	if out := enter(true, "NEW"); out.Status != "rejected_risk" || !strings.Contains(out.Reason, "too little shared price history") {
		t.Fatalf("unknown stock allowed: %+v", out)
	}
	for _, c := range []struct {
		on  bool
		sym string
	}{{true, "KO"}, {true, "INV"}, {false, "AMD"}} {
		if out := enter(c.on, c.sym); out.Status != "order_submitted" {
			t.Fatalf("%+v refused: %+v", c, out)
		}
	}
}

// tick moves to an exact time with a new bid and runs the engine.
func (ev *env) tick(t *testing.T, at time.Time, bid float64) {
	t.Helper()
	ev.m.set(at)
	ev.m.quote("AAPL", bid, bid+0.02)
	if err := ev.e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// A dip between polls, in the same bar in which the stop was raised, still
// counts when it went through the stop that bar began with.
func TestRisingStopDipInTheBarOfTheRaise(t *testing.T) {
	for _, tc := range []struct {
		name   string
		low    float64
		reason string // empty: still held
	}{
		{"through the first stop", 98.80, "stop"},
		{"only under the raised stop", 100.10, ""},
	} {
		ev := enterAAPL(t, risingStop)
		bar := ev.m.Now().Truncate(5 * time.Minute).Add(5 * time.Minute)
		ev.tick(t, bar.Add(time.Minute), 101.50) // raised in mid-bar
		ev.tick(t, bar.Add(2*time.Minute), 101.80)
		p, ok := ev.position(t)
		if !ok || p.Stop <= 10010 {
			t.Fatalf("%s: stop %v %s", tc.name, ok, p.Stop)
		}
		ev.m.bars["AAPL"] = []market.Bar{{Symbol: "AAPL", Timeframe: "5Min", Start: bar, Open: 100, High: 101.9, Low: tc.low, Close: 101.6, Volume: 1}}
		ev.tick(t, bar.Add(5*time.Minute+30*time.Second), 101.60)
		if _, ok = ev.position(t); ok != (tc.reason == "") {
			t.Fatalf("%s: still held %v", tc.name, ok)
		}
		if tc.reason != "" {
			if tr := ev.lastExit(t); tr.ExitReason != tc.reason || tr.ExitPrice > 99 {
				t.Errorf("%s: %+v", tc.name, tr)
			}
		}
	}
}

// A bar can be stored after the stop was raised again: it is still held to
// the stop in force when it began.
func TestRisingStopLateBarAfterASecondRaise(t *testing.T) {
	ev := enterAAPL(t, risingStop)
	bar := ev.m.Now().Truncate(5 * time.Minute).Add(10 * time.Minute)
	ev.tick(t, bar.Add(-time.Minute), 102) // stop about 101
	p, _ := ev.position(t)
	first := p.Stop
	ev.tick(t, bar.Add(5*time.Minute+20*time.Second), 103) // raised again before the bar arrives
	if p, _ = ev.position(t); p.Stop <= first {
		t.Fatalf("stop %s then %s", first, p.Stop)
	}
	ev.m.bars["AAPL"] = []market.Bar{{Symbol: "AAPL", Timeframe: "5Min", Start: bar, Open: 102, High: 103, Low: 100.5, Close: 103, Volume: 1}}
	ev.tick(t, bar.Add(6*time.Minute), 103)
	if tr := ev.lastExit(t); tr.ExitReason != "trailing_stop" || tr.ExitPrice > first.Dollars() || tr.ExitPrice < 100.5 {
		t.Fatalf("stop in force %s: %+v", first, tr)
	}
}

func TestSimilarStockLimitHourlyBars(t *testing.T) {
	enter := func(sym string) simulation.SignalOutcome {
		ev := newEnv(t, "", func(c *simulation.Config) { c.Limits.LimitSimilar, c.Timeframe = true, "1Hour" })
		mustStart(t, ev)
		for s, f := range map[string]float64{"NVDA": 0.37, "AMD": 0.37, "KO": 0.113} {
			ev.history(s, 12, func(i int) float64 { return 0.001 * math.Sin(float64(i)*f) })
			var hourly []market.Bar
			for i, b := range ev.m.bars[s] {
				if i%78%12 == 0 {
					hourly = append(hourly, b)
				}
			}
			ev.m.bars[s] = hourly
		}
		for _, s := range []string{"NVDA", sym} {
			ev.m.quote(s, 99.98, 100)
		}
		if out := ev.e.HandleSignal(context.Background(), signal("a", "NVDA", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok"); out.Status != "order_submitted" {
			t.Fatalf("%+v", out)
		}
		return ev.e.HandleSignal(context.Background(), signal("b", sym, strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	}
	if out := enter("AMD"); out.Status != "rejected_risk" || !strings.Contains(out.Reason, "correlation with NVDA") {
		t.Errorf("same moves: %+v", out)
	}
	if out := enter("KO"); out.Status != "order_submitted" {
		t.Errorf("different moves refused: %+v", out)
	}
}

// Stopping by hand records the result after the last exit.
func TestStopSavesTheFinalResult(t *testing.T) {
	ctx := context.Background()
	ev := enterAAPL(t, nil)
	ev.m.quote("AAPL", 102, 102.02)
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ := ev.e.Status(ctx)
	ev.m.quote("AAPL", 97, 97.02)
	if err := ev.e.EmergencyStop(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if err := ev.e.Stop(ctx, "done"); err != nil {
		t.Fatal(err)
	}
	snaps, err := ev.db.Simulation().Snapshots(ctx, v.Account.ID, time.Time{}, 100)
	acct, aerr := ev.db.Simulation().AccountForSession(ctx, v.Session.ID)
	if err != nil || aerr != nil || len(snaps) == 0 {
		t.Fatalf("%v %v %d", err, aerr, len(snaps))
	}
	last := snaps[0]
	for _, s := range snaps {
		if !s.TakenAt.Before(last.TakenAt) {
			last = s
		}
	}
	if last.Equity != acct.Cash || last.Equity >= acct.StartingCash {
		t.Errorf("last snapshot %s, cash %s", last.Equity, acct.Cash)
	}
}

// Switching the rule on does not sell a trade over a peak from before.
func TestRisingStopIgnoresPricesFromBeforeItWasSwitchedOn(t *testing.T) {
	ev := enterAAPL(t, nil)
	ev.step(t, 100, 102.1, 100, 102)
	ev.step(t, 102, 102, 100.4, 100.5)
	l := ev.e.Limits()
	l.RisingStop = true
	if err := ev.e.SetLimits(l); err != nil {
		t.Fatal(err)
	}
	ev.tick(t, ev.m.Now().Add(time.Minute), 100.5)
	if p, ok := ev.position(t); !ok || p.Stop != 9900 {
		t.Fatalf("held %v stop %s", ok, p.Stop)
	}
	ev.step(t, 100.5, 102.6, 100.5, 102.5) // from here on it follows
	if p, ok := ev.position(t); !ok || p.Stop < 10130 {
		t.Fatalf("held %v stop %s", ok, p.Stop)
	}
}

// A stale quote falls back to the last bar's close, which can be from before
// the entry: it is no peak of this trade.
func TestRisingStopIgnoresAStaleFallbackPrice(t *testing.T) {
	ev := newEnv(t, "", risingStop)
	mustStart(t, ev)
	start := ev.m.Now().Truncate(5 * time.Minute)
	ev.m.bars["AAPL"] = append(ev.m.bars["AAPL"], market.Bar{Symbol: "AAPL", Timeframe: "5Min", Start: start, Open: 102, High: 102.6, Low: 102, Close: 102.5, Volume: 100})
	ev.m.set(start.Add(6 * time.Minute))
	ev.m.quote("AAPL", 99.99, 100.00)
	if out := ev.e.HandleSignal(context.Background(), signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99.00, 110.00), true, "ok"); out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	ev.m.set(start.Add(9 * time.Minute)) // the quote is stale now
	if err := ev.e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p, ok := ev.position(t); !ok || p.Stop != 9900 {
		t.Fatalf("held %v stop %s", ok, p.Stop)
	}
}

// A restart is not switching the rule on: earlier peaks still count.
func TestRisingStopRestoredLimitsKeepEarlierPrices(t *testing.T) {
	ev := enterAAPL(t, nil)
	ev.step(t, 100, 102.6, 100, 102.5)
	ev.step(t, 102.5, 102.5, 101.9, 102)
	l := ev.e.Limits()
	l.RisingStop = true
	if err := ev.e.RestoreLimits(l, time.Time{}); err != nil {
		t.Fatal(err)
	}
	ev.tick(t, ev.m.Now().Add(time.Minute), 102)
	if p, ok := ev.position(t); !ok || p.Stop < 10130 {
		t.Fatalf("held %v stop %s", ok, p.Stop)
	}
}

// After a restart the stop raised before it is still enforced.
func TestRisingStopAfterRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "r.db")
	ev := newEnv(t, path, risingStop)
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.99, 100.00)
	ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99.00, 110.00), true, "ok")
	bar := ev.m.Now().Truncate(5 * time.Minute).Add(10 * time.Minute)
	ev.tick(t, bar.Add(-time.Minute), 102)
	p, _ := ev.position(t)
	first := p.Stop

	ev2 := newEnv(t, path, risingStop)
	if err := ev2.e.Load(ctx); err != nil {
		t.Fatal(err)
	}
	ev2.tick(t, bar.Add(3*time.Minute), 103)
	if p, _ = ev2.position(t); p.Stop <= first {
		t.Fatalf("stop %s then %s", first, p.Stop)
	}
	ev2.m.bars["AAPL"] = []market.Bar{{Symbol: "AAPL", Timeframe: "5Min", Start: bar, Open: 102, High: 103, Low: 100.5, Close: 103, Volume: 1}}
	ev2.tick(t, bar.Add(5*time.Minute+30*time.Second), 103)
	if tr := ev2.lastExit(t); tr.ExitReason != "trailing_stop" || tr.ExitPrice > first.Dollars() {
		t.Fatalf("stop in force %s: %+v", first, tr)
	}
}

// Off-hours prints do not hide that two stocks move together.
func TestSimilarStockLimitIgnoresOffHours(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", func(c *simulation.Config) { c.Limits.LimitSimilar = true })
	mustStart(t, ev)
	add := func(sym string, noise float64) {
		var bars []market.Bar
		px, i := 100.0, 0
		for d := range 9 {
			open := open1.AddDate(0, 0, d)
			if wd := open.Weekday(); wd == time.Saturday || wd == time.Sunday {
				continue
			}
			for k := range 160 {
				i++
				r := 0.001 * math.Sin(float64(i)*0.37)
				if k >= 78 {
					r = 0.01 * math.Sin(float64(i)*noise)
				}
				px *= math.Exp(r)
				bars = append(bars, market.Bar{Symbol: sym, Timeframe: "5Min", Start: open.Add(time.Duration(k) * 5 * time.Minute), Close: px, Volume: 1})
			}
		}
		ev.m.bars[sym] = bars
	}
	add("NVDA", 0.9)
	add("AMD", 0.23)
	ev.m.set(open1.AddDate(0, 0, 9).Add(time.Hour))
	for _, s := range []string{"NVDA", "AMD"} {
		ev.m.quote(s, 99.98, 100)
	}
	if out := ev.e.HandleSignal(ctx, signal("a", "NVDA", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok"); out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	if out := ev.e.HandleSignal(ctx, signal("b", "AMD", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok"); out.Status != "rejected_risk" || !strings.Contains(out.Reason, "correlation with NVDA 1.00") {
		t.Errorf("%+v", out)
	}
}

func TestRisingStopWaitsOnAFarAwayBid(t *testing.T) {
	ev := enterAAPL(t, risingStop)
	start := ev.m.Now().Truncate(5 * time.Minute).Add(5 * time.Minute)
	ev.m.bars["AAPL"] = []market.Bar{{Symbol: "AAPL", Timeframe: "5Min", Start: start, Open: 100, High: 103, Low: 100, Close: 103, Volume: 1}}
	ev.m.set(start.Add(5*time.Minute + time.Second))
	ev.m.quote("AAPL", 101.5, 103.1) // the stop belongs at about 102
	if err := ev.e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p, ok := ev.position(t); !ok || p.Stop != 9900 {
		t.Fatalf("a far-away bid must neither sell nor raise: held %v, stop %s", ok, p.Stop)
	}
	ev.m.quote("AAPL", 103.0, 103.02)
	if err := ev.e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p, ok := ev.position(t); !ok || p.Stop <= 10100 {
		t.Fatalf("a normal quote must raise the stop: held %v, stop %s", ok, p.Stop)
	}
}

func TestRisingStopDoesNotFollowAWideQuote(t *testing.T) {
	ev := enterAAPL(t, risingStop)
	ev.m.quote("AAPL", 103, 104.10) // no bar yet
	if err := ev.e.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p, ok := ev.position(t); !ok || p.Stop != 9900 {
		t.Fatalf("held %v, stop %s", ok, p.Stop)
	}
}

// modelled is a market with made-up quotes, like a backtest.
type modelled struct{ *fakeMarket }

func (modelled) HalfSpread(string, float64) float64 { return 0 }

func TestModelledWideSpreadStillUsesTheBid(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", nil)
	lim := risk.DefaultLimits()
	lim.FractionalShares = false
	e, err := simulation.NewEngine(ev.db.Simulation(), modelled{ev.m}, simulation.Config{Limits: lim, Timeframe: "5Min", StartingCapital: 100000, DurationDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	ev.e = e
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99.00, 103.00), true, "ok")
	ev.m.quote("AAPL", 98.10, 99.95)
	if v, _ := ev.e.Status(ctx); len(v.Valuation.Positions) != 1 || v.Valuation.Positions[0].Mark != 98.10 {
		t.Fatalf("%+v", v.Valuation)
	}
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if tr := ev.lastExit(t); tr.ExitReason != "stop" {
		t.Fatalf("%+v", tr)
	}
}
