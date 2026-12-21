package backtest

import (
	"context"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// fakeSource is synthetic history: weekdays, 5-minute bars, a seeded random
// walk with a strong high-volume rally late morning on alternate days.
type fakeSource struct {
	cal  *market.Calendar
	bars map[string][]market.Bar
}

func newFakeSource(symbols ...string) *fakeSource {
	first := time.Date(2026, 11, 2, 14, 30, 0, 0, time.UTC)
	var sessions []market.Session
	for d := 0; d < 50; d++ {
		day := first.AddDate(0, 0, d)
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		sessions = append(sessions, market.Session{Date: day.Format(time.DateOnly), Open: day, Close: day.Add(390 * time.Minute)})
	}
	src := &fakeSource{cal: market.NewCalendar(sessions, "2026-09-01", "2027-01-31"), bars: map[string][]market.Bar{}}
	for i, sym := range symbols {
		rng := rand.New(rand.NewPCG(uint64(i+1), 42))
		price := 20.0 + float64(i)*5
		for si, s := range sessions {
			for k := 0; k < 78; k++ {
				start := s.Open.Add(time.Duration(k) * 5 * time.Minute)
				drift := (rng.Float64() - 0.5) * 0.004
				vol := int64(10000 + rng.IntN(2000))
				if si%2 == 0 && k >= 12 && k < 24 { // rally 15:30-16:30 UTC
					drift, vol = 0.004, 40000
				}
				if si%2 == 0 && k >= 30 && k < 40 { // and a fade
					drift = -0.003
				}
				o := price
				c := price * (1 + drift)
				hi, lo := math.Max(o, c)*1.0008, math.Min(o, c)*0.9992
				src.bars[sym] = append(src.bars[sym], market.Bar{Symbol: sym, Timeframe: "5Min", Start: start,
					Open: o, High: hi, Low: lo, Close: c, Volume: vol, TradeCount: 50, VWAP: (o + c) / 2, Feed: market.FeedIEX})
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

func scratch(ctx context.Context) (Scratch, error) { return storage.OpenScratch(ctx) }

func testConfig(t *testing.T) Config {
	t.Helper()
	p := strategy.DefaultMomentumParams()
	p.RelVolLookback = 5
	st, err := strategy.NewMomentum(p)
	if err != nil {
		t.Fatal(err)
	}
	return Config{Strategy: st, Timeframe: "5Min", Limits: risk.DefaultLimits(), StartingCapital: 100000,
		EODExitMinutes: 10, HistorySessions: 6, FallbackSpreadBps: 20,
		Execution: sim.Config{SlippageBps: 5, SellFeeBps: 0.3, Fractional: true}}
}

func TestRunIsDeterministicAndTrades(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("AAA", "BBB")
	req := Request{Name: "t", Symbols: []string{"AAA", "BBB"}, From: "2026-11-16", To: "2026-12-11"}
	a, err := Run(ctx, src, scratch, testConfig(t), req)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Run(ctx, src, scratch, testConfig(t), req)
	if err != nil {
		t.Fatal(err)
	}
	if a.Metrics.Trades == 0 {
		t.Fatalf("expected trades, got none (signals %d, rejected %v)", a.Metrics.Signals, a.Metrics.RejectionReasons)
	}
	if a.Fingerprint != b.Fingerprint || !reflect.DeepEqual(a.Metrics, b.Metrics) || len(a.Trades) != len(b.Trades) {
		t.Fatalf("not deterministic:\n%+v\n%+v", a.Metrics, b.Metrics)
	}
	m := a.Metrics
	if m.Wins+m.Losses != m.Trades || m.Sessions != 20 {
		t.Fatalf("bad counts: %+v", m)
	}
	var sum int64
	for _, tr := range a.Trades {
		sum += int64(tr.NetPnL)
		if tr.OpenedAt.Before(time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)) {
			t.Fatalf("trade before range: %+v", tr)
		}
	}
	if sum != int64(m.NetPnL) {
		t.Fatalf("trade P&L %d != net %d (positions should be flat at the end)", sum, m.NetPnL)
	}
	if m.MaxDrawdown < 0 || m.FinalEquity != m.StartingCapital+m.NetPnL {
		t.Fatalf("bad equity metrics: %+v", m)
	}
	t.Logf("metrics: %+v", m)
}

func TestRunValidatesRequest(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("AAA")
	cfg := testConfig(t)
	for _, req := range []Request{
		{Symbols: []string{"AAA"}, From: "2026-12-10", To: "2026-12-01"},
		{Symbols: nil, From: "2026-12-01", To: "2026-12-10"},
		{Symbols: []string{"AAA"}, From: "2027-03-01", To: "2027-03-10"}, // not covered by the calendar
		{Symbols: []string{"AAA"}, From: "bad", To: "2026-12-10"},
	} {
		if _, err := Run(ctx, src, scratch, cfg, req); err == nil {
			t.Fatalf("expected error for %+v", req)
		}
	}
}

func TestReplayHidesIncompleteBars(t *testing.T) {
	src := newFakeSource("AAA")
	open := src.bars["AAA"][0].Start
	rp := &replay{cal: src.cal, bars: src.bars, tf: "5Min", tfDur: 5 * time.Minute, halfSpread: 0.0005}
	rp.now = open.Add(9*time.Minute + 59*time.Second) // second bar still forming
	got, _ := rp.StoredBars(context.Background(), "AAA", "5Min", open, open.Add(time.Hour))
	if len(got) != 1 {
		t.Fatalf("visible bars = %d, want 1", len(got))
	}
	q, ok, _ := rp.StoredQuote(context.Background(), "AAA")
	if !ok || !q.Usable || q.Quote.BidPrice >= q.Quote.AskPrice || math.Abs((q.Quote.BidPrice+q.Quote.AskPrice)/2-got[0].Close) > 1e-9 {
		t.Fatalf("bad quote %+v", q)
	}
	rp.now = open.Add(2 * time.Hour * 24) // far after the last visible bar of the day... still has bars; use a gap instead
	rp.bars = map[string][]market.Bar{"AAA": src.bars["AAA"][:1]}
	q, ok, _ = rp.StoredQuote(context.Background(), "AAA")
	if ok && q.Usable {
		t.Fatalf("stale quote should not be usable")
	}
}

func TestRunStartingCapital(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("AAA", "BBB")
	base := Request{Symbols: []string{"AAA", "BBB"}, From: "2026-11-16", To: "2026-12-11"}
	plain, err := Run(ctx, src, scratch, testConfig(t), base)
	if err != nil {
		t.Fatal(err)
	}
	fixed := base
	fixed.StartingCapitalCents = 1_000_000 // $10,000, same dollar limits
	a, err := Run(ctx, src, scratch, testConfig(t), fixed)
	if err != nil {
		t.Fatal(err)
	}
	if a.Metrics.StartingCapital != 1_000_000 || a.Metrics.FinalEquity != 1_000_000+a.Metrics.NetPnL {
		t.Fatalf("capital not applied: %+v", a.Metrics)
	}
	if a.Metrics.NetPnL != plain.Metrics.NetPnL {
		t.Fatalf("unscaled limits should trade the same: %d vs %d", a.Metrics.NetPnL, plain.Metrics.NetPnL)
	}
	scaled := fixed
	scaled.ScaleLimits = true
	b, err := Run(ctx, src, scratch, testConfig(t), scaled)
	if err != nil {
		t.Fatal(err)
	}
	if b.Limits.MaxExposure != 10*risk.DefaultLimits().MaxExposure || b.Limits.MaxOpenPositions != risk.DefaultLimits().MaxOpenPositions {
		t.Fatalf("limits not scaled: %+v", b.Limits)
	}
	if b.Metrics.NetPnL <= a.Metrics.NetPnL || b.Fingerprint == a.Fingerprint {
		t.Fatalf("scaled run should trade larger: %d vs %d", b.Metrics.NetPnL, a.Metrics.NetPnL)
	}
	bad := base
	bad.StartingCapitalCents = 50
	if _, err := Run(ctx, src, scratch, testConfig(t), bad); err == nil {
		t.Fatal("expected capital validation error")
	}
}

func TestRunExplainsNoTradesAndBuyHold(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("AAA")
	// Make the stock drift steadily down with flat volume: no entries.
	for i := range src.bars["AAA"] {
		b := &src.bars["AAA"][i]
		p := 50 * (1 - float64(i)*0.00005)
		b.Open, b.Close, b.High, b.Low, b.VWAP, b.Volume = p, p*0.99995, p*1.0003, p*0.9997, p, 10000
	}
	res, err := Run(ctx, src, scratch, testConfig(t), Request{Symbols: []string{"AAA", "ZZZ"}, From: "2026-11-16", To: "2026-12-11"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Metrics.Trades != 0 || res.Metrics.NetPnL != 0 {
		t.Fatalf("expected no trades: %+v", res.Metrics)
	}
	d := res.Diagnostics["AAA"]
	if d.BarsInRange == 0 || d.Scans == 0 || d.Evaluated == 0 || len(d.FailedChecks) == 0 {
		t.Fatalf("diagnostics: %+v", d)
	}
	bh := res.BuyHold["AAA"]
	if bh.ReturnPct >= 0 || res.Metrics.BuyHoldReturnPct >= 0 || len(res.Benchmark) != res.Metrics.Sessions {
		t.Fatalf("buy and hold: %+v %v", bh, res.Metrics.BuyHoldReturnPct)
	}
	joined := strings.Join(res.Warnings, "\n")
	for _, want := range []string{"No trades", "AAA: no bar met every entry rule", "ZZZ: no price bars"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warnings missing %q:\n%s", want, joined)
		}
	}
	t.Log(joined)
}

func TestRunExplainsExpensiveShares(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("AAA")
	for i := range src.bars["AAA"] { // same shape, but $300+ a share
		b := &src.bars["AAA"][i]
		b.Open, b.High, b.Low, b.Close, b.VWAP = b.Open*15, b.High*15, b.Low*15, b.Close*15, b.VWAP*15
	}
	whole := testConfig(t)
	whole.Limits.FractionalShares, whole.Execution.Fractional = false, false
	res, err := Run(ctx, src, scratch, whole, Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-12-11"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Metrics.Trades != 0 || res.Metrics.Signals == 0 || res.Metrics.RejectionReasons["position_size"] == 0 {
		t.Fatalf("expected blocked signals: %+v", res.Metrics)
	}
	joined := strings.Join(res.Warnings, "\n")
	if !strings.Contains(joined, "blocked every one") || !strings.Contains(joined, "one share costs more") || strings.Contains(joined, "found no qualifying") {
		t.Fatalf("warnings:\n%s", joined)
	}
	// Fractional shares (the default) trade it within the $250 cap.
	res, err = Run(ctx, src, scratch, testConfig(t), Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-12-11"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Metrics.Trades == 0 {
		t.Fatalf("fractional run should trade: %+v", res.Metrics)
	}
	for _, tr := range res.Trades {
		if tr.Qty%money.ShareUnit == 0 || money.ValueUp(money.Up(tr.EntryPrice), tr.Qty) > 25000+100 {
			t.Fatalf("expected a fractional position within the cap: %+v", tr)
		}
	}
	// Whole shares with $10,000 and scaled limits: the cap is $2,500, so it can trade.
	res, err = Run(ctx, src, scratch, whole, Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-12-11",
		StartingCapitalCents: 1_000_000, ScaleLimits: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Metrics.Trades == 0 {
		t.Fatalf("scaled run should trade: %+v", res.Metrics)
	}
}

// feedSource stores SIP bars for some symbols on top of the IEX fakeSource.
type feedSource struct {
	*fakeSource
	sip map[string]bool
}

func (f feedSource) StoredBarsFeed(ctx context.Context, feed market.Feed, sym string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	if feed != market.FeedSIP || !f.sip[sym] {
		return nil, nil
	}
	bars, _ := f.StoredBars(ctx, sym, tf, from, to)
	for i := range bars {
		bars[i].Feed = market.FeedSIP
	}
	return bars, nil
}

func TestRunPrefersHistoryFeedWhenStored(t *testing.T) {
	ctx := context.Background()
	req := Request{Name: "t", Symbols: []string{"AAA", "BBB"}, From: "2026-11-16", To: "2026-11-20"}
	cfg := testConfig(t)
	cfg.HistoryFeed = market.FeedSIP

	all := feedSource{newFakeSource("AAA", "BBB"), map[string]bool{"AAA": true, "BBB": true}}
	res, err := Run(ctx, all, scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Feed != market.FeedSIP {
		t.Fatalf("feed = %s, want sip (warnings %v)", res.Feed, res.Warnings)
	}

	some := feedSource{newFakeSource("AAA", "BBB"), map[string]bool{"AAA": true}}
	res2, err := Run(ctx, some, scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Feed != market.FeedIEX || !slices.ContainsFunc(res2.Warnings, func(w string) bool { return strings.Contains(w, "no SIP history is stored for BBB") }) {
		t.Fatalf("feed %s warnings %v", res2.Feed, res2.Warnings)
	}
	if res.Fingerprint == res2.Fingerprint {
		t.Fatal("fingerprint must include the feed")
	}
}
