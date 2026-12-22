package daily

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// series builds daily bars from start with closes given by f; each open is
// the previous close, so an overnight decision earns the next day's move.
func series(sym string, n int, f func(k int) float64) []market.Bar {
	out := make([]market.Bar, 0, n)
	d := time.Date(2020, 1, 1, 0, 0, 0, 0, market.Exchange)
	for len(out) < n {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			k := len(out)
			c, o := f(k), f(max(k-1, 0))
			out = append(out, market.Bar{Symbol: sym, Timeframe: "1Day", Start: d, Open: o, High: max(c, o), Low: min(c, o), Close: c, Volume: 1})
		}
		d = d.AddDate(0, 0, 1)
	}
	return out
}

func grow(g float64) func(int) float64 {
	return func(k int) float64 { return 100 * math.Pow(1+g, float64(k)) }
}

func panel(t *testing.T, bars map[string][]market.Bar) *Panel {
	t.Helper()
	p, err := BuildPanel(bars)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRotationPicksStrongestAndKeepsUntilRankSix(t *testing.T) {
	bars := map[string][]market.Bar{}
	for k, s := range rotationFunds {
		bars[s] = series(s, 300, grow(0.002-0.0002*float64(k))) // SPY strongest, DBC weakest
	}
	bars["DBC"] = series("DBC", 300, grow(-0.001))
	p := panel(t, bars)
	if got := rotation(p, 299, nil); !reflect.DeepEqual(got, []string{"SPY", "QQQ", "IWM"}) {
		t.Fatalf("picks %v", got)
	}
	// EEM ranks 5th and is kept; VNQ ranks 6th and is not; DBC is below its average.
	if got := rotation(p, 299, []string{"EEM", "VNQ", "DBC"}); !reflect.DeepEqual(got, []string{"EEM", "SPY", "QQQ"}) {
		t.Fatalf("picks with holdings %v", got)
	}
}

func TestDipBuysAfterDropAndSellsAfterRebound(t *testing.T) {
	f := func(k int) float64 {
		v := grow(0.001)(min(k, 295))
		if k > 295 {
			v *= []float64{0.98, 0.96, 0.95, 1.02}[k-296]
		}
		return v
	}
	bars := map[string][]market.Bar{}
	for _, s := range dipFunds {
		bars[s] = series(s, 300, grow(0.001))
	}
	bars["QQQ"] = series("QQQ", 300, f)
	p := panel(t, bars)
	if got := dip(p, 297, nil); !reflect.DeepEqual(got, []string{"QQQ"}) {
		t.Fatalf("after the drop: %v (rsi %.1f)", got, rsi2(p.Closes["QQQ"], 297))
	}
	if got := dip(p, 298, []string{"QQQ"}); !reflect.DeepEqual(got, []string{"QQQ"}) {
		t.Fatalf("still below its 5-day average: %v", got)
	}
	if got := dip(p, 299, []string{"QQQ"}); got != nil {
		t.Fatalf("after the rebound: %v", got)
	}
}

// Changing a later price must never change an earlier result.
func TestBacktestHasNoLookAhead(t *testing.T) {
	mk := func(shock int) map[string][]market.Bar {
		bars := map[string][]market.Bar{}
		for k, s := range AllSymbols() {
			bars[s] = series(s, 900, func(i int) float64 {
				v := 100 * math.Exp(0.0004*float64(i)+0.12*math.Sin(float64(i)/(20+3*float64(k)))+0.02*math.Sin(float64(i)*1.7+float64(k)))
				if i >= shock {
					v *= 0.5
				}
				return v
			})
		}
		return bars
	}
	a, b := panel(t, mk(10_000)), panel(t, mk(800))
	for _, r := range Rules {
		x, err := replay(a, r, warmup-1, 899)
		if err != nil {
			t.Fatal(err)
		}
		y, err := replay(b, r, warmup-1, 899)
		if err != nil {
			t.Fatal(err)
		}
		n := 800 - warmup
		if !reflect.DeepEqual(x.Points[:n], y.Points[:n]) {
			t.Fatalf("%s: results before the shock differ", r.ID)
		}
		if reflect.DeepEqual(x.Points, y.Points) {
			t.Fatalf("%s: the shock had no effect; the test proves nothing", r.ID)
		}
	}
}

func TestTrendTradesAtNextOpenWithCosts(t *testing.T) {
	// Up for 400 days, then a crash through the average, then flat.
	f := func(k int) float64 {
		if k < 400 {
			return grow(0.001)(k)
		}
		return grow(0.001)(399) * 0.7
	}
	p := panel(t, map[string][]market.Bar{"SPY": series("SPY", 800, f)})
	r, _ := RuleByID("trend")
	b, err := replay(p, r, warmup-1, 799)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Trades) != 1 || b.Trades[0].Bought != p.Dates[warmup] || b.Trades[0].Sold != p.Dates[401] {
		t.Fatalf("trades %+v, want bought %s, sold %s", b.Trades, p.Dates[warmup], p.Dates[401])
	}
	// The crash happened on day 400, before the sale at the open of day 401.
	c := p.Closes["SPY"]
	want := 100_000 * 0.999 * 0.999 * c[400] / c[warmup-1]
	if got := float64(b.Cash); math.Abs(got-want) > 5 || len(b.Positions) != 0 {
		t.Fatalf("cash %v, want about %.0f", b.Cash, want)
	}
	if b.Trades[0].PnL != b.Cash-b.Capital {
		t.Fatalf("profit %v does not add up to cash %v", b.Trades[0].PnL, b.Cash)
	}
	res, err := RunBacktest(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rules) != len(Rules) || res.Rules[1].Trades != 1 || res.Rules[1].InMarket <= 0 || res.Rules[1].InMarket >= 1 {
		t.Fatalf("result %+v", res.Rules[1])
	}
	in := Intraday{From: p.Dates[300], To: p.Dates[350], Sessions: 51}
	if err := res.CompareIntraday(p, in); err != nil {
		t.Fatal(err)
	}
	// Buy at the open of the first day (the close before), pay the cost once.
	if want := 0.999*c[350]/c[299] - 1; math.Abs(*res.Intraday.Benchmark-want) > 1e-4 || math.Abs(*res.Rules[1].SameDates-want) > 1e-4 {
		t.Fatalf("same dates: SPY %v, rule %v, want %v", *res.Intraday.Benchmark, *res.Rules[1].SameDates, want)
	}
}

type clock struct {
	bars map[string][]market.Bar
	now  time.Time
	drop string // this symbol's newest bar is missing
}

func (c *clock) AdjustedDailyClosed(_ context.Context, syms []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	out := map[string][]market.Bar{}
	for _, s := range syms {
		for _, b := range c.bars[s] {
			if !b.Start.Before(from) && market.DayClosed(b, c.now) {
				out[s] = append(out[s], b)
			}
		}
		if s == c.drop {
			out[s] = out[s][:len(out[s])-1]
		}
	}
	return out, market.FeedSIP, "", nil
}

// With the app on in the evening only, the run trades like the backtest; a
// decision that came after its open is counted, never traded late.
func TestPaperDecidesInTheEvening(t *testing.T) {
	ctx := context.Background()
	d := &clock{bars: wavy()}
	evening := func(i int) time.Time { return d.bars["SPY"][i].Start.Add(17*time.Hour + 5*time.Minute) }
	d.now = evening(300)
	s := New(ctx, Options{Data: d, Store: memStore{}, Now: func() time.Time { return d.now }})
	if err := s.StartPaper(ctx, "rotation", backtestCapital, false); err != nil {
		t.Fatal(err)
	}
	for i := 300; i < 360; i++ {
		d.now = evening(i)
		tick(t, s)
	}
	r, _ := RuleByID("rotation")
	want, err := replay(panel(t, d.bars), r, 300, 359)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.View().Paper; !reflect.DeepEqual(got.Points, want.Points) || got.Missed != 0 || len(got.Points) == 0 {
		t.Fatalf("%d points, %d missed", len(got.Points), got.Missed)
	}
	late := s.View().Paper.Book.clone()
	at := d.bars["SPY"][360].Start.Add(12 * time.Hour)
	late.Pending.MadeAt = at
	if err := late.step(panel(t, d.bars), 360, r, nil); err != nil || late.Missed != 1 || late.Pending != nil {
		t.Fatalf("late decision: %+v %v", late, err)
	}
}

type memStore map[string][]byte

func (m memStore) LoadDaily(_ context.Context, k string) ([]byte, bool, error) {
	b, ok := m[k]
	return b, ok, nil
}
func (m memStore) SaveDaily(_ context.Context, k string, b []byte, _ time.Time) error {
	m[k] = b
	return nil
}

func tick(t *testing.T, s *Service) {
	t.Helper()
	s.Tick()
	for end := time.Now().Add(5 * time.Second); s.View().Status.Running; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("job did not finish")
		}
	}
}

func wavy() map[string][]market.Bar {
	bars := map[string][]market.Bar{}
	for k, s := range AllSymbols() {
		bars[s] = series(s, 420, func(i int) float64 {
			return 100 * math.Exp(0.0006*float64(i)+0.1*math.Sin(float64(i)/(9+2*float64(k)))+0.02*math.Sin(float64(i)*1.7+float64(k)))
		})
	}
	return bars
}

// Run every morning, with a restart in between, the paper run must equal the backtest.
func TestPaperMatchesBacktest(t *testing.T) {
	ctx := context.Background()
	d := &clock{bars: wavy()}
	early := func(i int) time.Time { return d.bars["SPY"][i].Start.AddDate(0, 0, 1).Add(6 * time.Hour) } // 6:00 the next morning
	for _, r := range Rules {
		d.now = early(300)
		st := memStore{}
		opts := Options{Data: d, Store: st, Now: func() time.Time { return d.now }}
		s := New(ctx, opts)
		if err := s.StartPaper(ctx, r.ID, backtestCapital, false); err != nil {
			t.Fatal(err)
		}
		for i := 300; i < 420; i++ {
			d.now = early(i)
			if i == 350 {
				s = New(ctx, opts) // restart
			}
			tick(t, s)
			tick(t, s) // a second check on the same day changes nothing
			if e := s.View().Status.LastError; e != "" {
				t.Fatal(e)
			}
		}
		want, err := replay(panel(t, d.bars), r, 300, 419)
		if err != nil {
			t.Fatal(err)
		}
		got := s.View().Paper
		if !reflect.DeepEqual(got.Points, want.Points) || !reflect.DeepEqual(got.Trades, want.Trades) || got.Cash != want.Cash {
			t.Fatalf("%s: paper and backtest differ: %v vs %v", r.ID, got.Cash, want.Cash)
		}
		if len(want.Trades) == 0 {
			t.Fatalf("%s never traded; the test proves nothing", r.ID)
		}
	}
}

func TestPaperWaitsForLateClosesAndDecidesNothingWhileOff(t *testing.T) {
	ctx := context.Background()
	d := &clock{bars: wavy()}
	early := func(i int) time.Time { return d.bars["SPY"][i].Start.AddDate(0, 0, 1).Add(6 * time.Hour) }
	d.now = early(300)
	s := New(ctx, Options{Data: d, Store: memStore{}, Now: func() time.Time { return d.now }})
	if err := s.StartPaper(ctx, "rotation", backtestCapital, false); err != nil {
		t.Fatal(err)
	}
	if err := s.StartPaper(ctx, "rotation", backtestCapital, false); err != ErrPaperExists {
		t.Fatalf("second start: %v", err)
	}
	tick(t, s)
	d.now, d.drop = early(301), "GLD"
	tick(t, s)
	if v := s.View(); v.Status.LastError == "" || v.Paper.LastDate != market.ExchangeDate(d.bars["SPY"][300].Start) {
		t.Fatalf("processed a day without GLD's close: %+v", v.Status)
	}
	d.drop = ""
	gld := d.bars["GLD"]
	delete(d.bars, "GLD")
	tick(t, s)
	if v := s.View(); v.Status.LastError == "" || v.Paper.LastDate != market.ExchangeDate(d.bars["SPY"][300].Start) {
		t.Fatalf("processed a day without any GLD prices: %+v", v.Status)
	}
	d.bars["GLD"] = gld
	tick(t, s)
	if v := s.View(); v.Status.LastError != "" || v.Paper.LastDate != market.ExchangeDate(d.bars["SPY"][301].Start) {
		t.Fatalf("did not catch up: %+v", v.Status)
	}
	held := s.View().Paper.Pending.Hold
	d.now = early(340) // off for weeks
	tick(t, s)
	p := s.View().Paper
	if p.LastDate != market.ExchangeDate(d.bars["SPY"][340].Start) || len(p.Points) != 40 {
		t.Fatalf("catch-up: last %s, %d points", p.LastDate, len(p.Points))
	}
	if p.Missed != 38 { // days 302 to 339
		t.Fatalf("%d missed decisions", p.Missed)
	}
	if got := p.held(); !reflect.DeepEqual(got, held) {
		t.Fatalf("holdings changed while off: %v, want %v", got, held)
	}
	d.now = d.bars["SPY"][341].Start.Add(12 * time.Hour) // noon on a trading day
	before := p
	tick(t, s)
	if s.View().Paper != before {
		t.Fatal("worked during trading hours")
	}
	if err := s.StopPaper(ctx); err != nil || s.View().Paper.Active {
		t.Fatalf("stop: %v", err)
	}
}

func TestHoldIsForPaperOnly(t *testing.T) {
	r, ok := RuleByID("hold")
	if !ok || len(r.decide(nil, 0, nil)) != 1 || r.decide(nil, 0, nil)[0] != Benchmark {
		t.Fatalf("hold rule %+v", r)
	}
	for _, x := range Rules {
		if x.ID == "hold" {
			t.Error("the backtest would show the benchmark twice")
		}
	}
}
