package invest

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// bars makes weekday bars from 2026-01-05 on (day 0) with closes from f; NaN
// leaves the day out.
func bars(sym string, n int, f func(k int) float64) []market.Bar {
	var out []market.Bar
	d := time.Date(2026, 1, 5, 0, 0, 0, 0, market.Exchange)
	for k := 0; k < n; d = d.AddDate(0, 0, 1) {
		if wd := d.Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		if c := f(k); !math.IsNaN(c) {
			out = append(out, market.Bar{Symbol: sym, Timeframe: "1Day", Start: d, Open: c, High: c, Low: c, Close: c, Volume: 1})
		}
		k++
	}
	return out
}

func flat(px float64) func(int) float64 { return func(int) float64 { return px } }

type fake struct {
	now  time.Time
	all  map[string][]market.Bar
	docs map[int64][]byte
	// quotes are current prices; without one a stock has no quote.
	quotes map[string]float64
}

func (f *fake) Quotes(_ context.Context, symbols []string) (map[string]market.QuoteResult, error) {
	out := map[string]market.QuoteResult{}
	for _, s := range symbols {
		if px := f.quotes[s]; px > 0 {
			out[s] = market.QuoteResult{Quote: market.Quote{Symbol: s, BidPrice: px, AskPrice: px, Time: f.now}}
		}
	}
	return out, nil
}

func (f *fake) AdjustedDailyClosed(_ context.Context, symbols []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	out := map[string][]market.Bar{}
	for _, s := range symbols {
		for _, b := range f.all[s] {
			if !b.Start.Before(from) && b.Start.Before(to) && market.DayClosed(b, f.now) {
				out[s] = append(out[s], b)
			}
		}
	}
	return out, "sip", "", nil
}
func (f *fake) Portfolios(context.Context) (map[int64][]byte, error) { return f.docs, nil }
func (f *fake) SavePortfolio(_ context.Context, id int64, b []byte, _ time.Time) error {
	f.docs[id] = b
	return nil
}
func (f *fake) DeletePortfolio(_ context.Context, id int64) error { delete(f.docs, id); return nil }

func (f *fake) at(day string, hour int) {
	d, err := time.ParseInLocation(time.DateOnly, day, market.Exchange)
	if err != nil {
		panic(err)
	}
	f.now = d.Add(time.Duration(hour) * time.Hour)
}

func setup(t *testing.T, all map[string][]market.Bar) (*Service, *fake) {
	t.Helper()
	f := &fake{all: all, docs: map[int64][]byte{}}
	f.at("2026-02-02", 11)
	return open(t, f), f
}

func open(t *testing.T, f *fake) *Service {
	t.Helper()
	cal := func(context.Context, time.Time, time.Time) (*market.Calendar, error) {
		var days []market.Session
		for _, b := range f.all[Benchmark] {
			days = append(days, market.Session{Date: market.ExchangeDate(b.Start), Open: b.Start.Add(570 * time.Minute), Close: b.Start.Add(16 * time.Hour)})
		}
		return market.NewCalendar(days, "2026-01-01", "2027-12-31"), nil
	}
	s, err := New(context.Background(), Options{Data: f, Store: f, Quotes: f.Quotes, Now: func() time.Time { return f.now }, Calendar: cal,
		Sync: func(ctx context.Context) (*market.Calendar, error) { return cal(ctx, time.Time{}, time.Time{}) }})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBuyHoldSell(t *testing.T) {
	ctx := context.Background()
	double := func(k int) float64 { // doubles on 2026-02-04 (day 22)
		if k >= 22 {
			return 100
		}
		return 50
	}
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, double), "BBB": bars("BBB", 80, flat(20))})
	if _, err := s.Create(ctx, "Mine", 1_000_000, []Target{{"aaa", 5000}}, "none", 0); err != nil {
		t.Fatal(err)
	}
	s.Tick(ctx) // 11:00: trading hours
	if p := s.View().Portfolios[0]; p.LastDate != "" || len(p.Orders) != 1 {
		t.Fatalf("updated during the day: %+v", p)
	}
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	p := s.View().Portfolios[0]
	if p.Cash != 500_000 || len(p.Positions) != 1 || p.Positions[0].Value != 499_500 || p.Stats.Value != 999_500 || p.Trades[0].Reason != "start" || p.BenchSince != "2026-02-02" {
		t.Fatalf("bought at the close: %+v", p)
	}
	// After the close: the order waits for the next day.
	if err := s.Place(ctx, p.ID, Order{Symbol: "BBB", Side: "buy", Amount: 600_000}); err == nil {
		t.Fatal("spent more than there is")
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "BBB", Side: "buy", Amount: 200_000}); err != nil {
		t.Fatal(err)
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "ZZZ", Side: "buy", Amount: 200}); err == nil || !strings.Contains(err.Error(), "ZZZ") {
		t.Fatalf("unknown ticker: %v", err)
	}
	s = open(t, f) // a restart in between
	f.at("2026-02-04", 18)
	s.Tick(ctx)
	p = s.View().Portfolios[0]
	if len(p.Positions) != 2 || p.position("BBB").Since != "2026-02-03" || p.position("AAA").Value != 999_000 || len(p.Points) != 3 {
		t.Fatalf("two days later: %+v", p)
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "AAA", Side: "sell", Amount: 1_100_000}); err == nil {
		t.Fatal("sold more than there is")
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "AAA", Side: "sell", Amount: 499_500}); err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-05", 19)
	s.Tick(ctx)
	p = s.View().Portfolios[0]
	last := p.Trades[len(p.Trades)-1]
	// Half of what was paid (500,000) leaves with half the shares.
	if last.PnL != 499_000-250_000 || p.position("AAA").Paid != 250_000 || p.Cash != 300_000+499_000 {
		t.Fatalf("partial sale: %+v cash %s", last, p.Cash)
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "AAA", Side: "sell", All: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "AAA", Side: "sell", Amount: 1000}); err == nil {
		t.Fatal("sold twice")
	}
	id := s.View().Portfolios[0].Orders[0].ID
	if err := s.Cancel(ctx, p.ID, id); err != nil || len(s.View().Portfolios[0].Orders) != 0 {
		t.Fatalf("cancel: %v", err)
	}
	if err := s.Delete(ctx, p.ID); err != nil || len(s.View().Portfolios) != 0 || len(f.docs) != 0 {
		t.Fatalf("delete: %v", err)
	}
	if err := s.Cancel(ctx, p.ID, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("gone: %v", err)
	}
}

func TestSaleMoneyBuysTheSameDay(t *testing.T) {
	ctx := context.Background()
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, flat(50)), "BBB": bars("BBB", 80, flat(20))})
	if _, err := s.Create(ctx, "Switch", 100_000, []Target{{"AAA", 10_000}}, "quarterly", 0); err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	id := s.View().Portfolios[0].ID
	if err := s.Place(ctx, id, Order{Symbol: "BBB", Side: "buy", Amount: 50_000}); err == nil {
		t.Fatal("no cash yet")
	}
	for _, o := range []Order{{Symbol: "AAA", Side: "sell", All: true}, {Symbol: "BBB", Side: "buy", Amount: 99_000}} {
		if err := s.Place(ctx, id, o); err != nil {
			t.Fatal(err)
		}
	}
	f.at("2026-02-03", 18)
	s.Tick(ctx)
	p := s.View().Portfolios[0]
	if len(p.Positions) != 1 || p.Positions[0].Symbol != "BBB" || p.Rebalance != "none" || p.Cash < 0 {
		t.Fatalf("%+v", p)
	}
}

func TestRebalancesEachQuarter(t *testing.T) {
	ctx := context.Background()
	up := func(k int) float64 { return 100 * math.Pow(1.01, float64(k)) }
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, up), "BBB": bars("BBB", 80, flat(20))})
	if _, err := s.Create(ctx, "Mix", 1_000_000, []Target{{"AAA", 5000}, {"BBB", 5000}}, "quarterly", 0); err != nil {
		t.Fatal(err)
	}
	f.at("2026-04-02", 18) // all at once after weeks off
	s.Tick(ctx)
	p := s.View().Portfolios[0]
	if p.Rebalanced != "2026-04-01" {
		t.Fatalf("rebalanced %q, trades %+v", p.Rebalanced, p.Trades)
	}
	var on []string
	for _, x := range p.Trades {
		if x.Reason == "rebalance" {
			on = append(on, x.Date+x.Side+x.Symbol)
		}
	}
	if strings.Join(on, " ") != "2026-04-01sellAAA 2026-04-01buyBBB" || p.Cash < 0 || p.Cash > 1000 {
		t.Fatalf("%v cash %s", on, p.Cash)
	}
	a, b := p.position("AAA").Value, p.position("BBB").Value
	if r := float64(a) / float64(b); r < 1 || r > 1.02 { // AAA rose one more day
		t.Fatalf("not even: %s %s", a, b)
	}
}

func TestLateAndMissingPrices(t *testing.T) {
	ctx := context.Background()
	gone := func(k int) float64 {
		if k >= 22 {
			return math.NaN()
		}
		return 50
	}
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, gone)})
	if _, err := s.Create(ctx, "Gone", 100_000, []Target{{"AAA", 5000}}, "none", 0); err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-04", 18) // the first day without a price
	s.Tick(ctx)
	v := s.View()
	if p := v.Portfolios[0]; p.LastDate != "2026-02-03" || !strings.Contains(v.LastError, "AAA") {
		t.Fatalf("did not wait: %+v %q", p, v.LastError)
	}
	f.at("2026-02-13", 18)
	s.Tick(ctx)
	p := s.View().Portfolios[0]
	if !p.Positions[0].Stale || p.Stats.Value != 99_950 || s.View().LastError != "" {
		t.Fatalf("keeps its last value: %+v", p)
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "AAA", Side: "sell", All: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(ctx, p.ID, s.View().Portfolios[0].Orders[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "AAA", Side: "sell", Amount: 9_950}); err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-16", 18)
	s.Tick(ctx)
	if p = s.View().Portfolios[0]; len(p.Positions) != 1 || p.Positions[0].Value != 40_000 || p.Cash != 50_000+9_950-10 {
		t.Fatalf("part not sold: %+v", p)
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "AAA", Side: "sell", All: true}); err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-17", 18)
	s.Tick(ctx)
	if p = s.View().Portfolios[0]; len(p.Positions) != 0 || p.Cash != 50_000+9_950-10+40_000-40 {
		t.Fatalf("not sold: %+v", p)
	}
}

func TestInputs(t *testing.T) {
	ctx := context.Background()
	s, _ := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, flat(50))})
	for name, try := range map[string]func() error{
		"over 100%": func() error {
			_, err := s.Create(ctx, "x", 100_000, []Target{{"AAA", 9000}, {"SPY", 2000}}, "none", 0)
			return err
		},
		"twice": func() error {
			_, err := s.Create(ctx, "x", 100_000, []Target{{"AAA", 10}, {"aaa", 10}}, "none", 0)
			return err
		},
		"no name": func() error { _, err := s.Create(ctx, " ", 100_000, nil, "none", 0); return err },
		"capital": func() error { _, err := s.Create(ctx, "x", 1, nil, "none", 0); return err },
		"ticker":  func() error { _, err := s.Create(ctx, "x", 100_000, []Target{{"NOPE", 10_000}}, "none", 0); return err },
		"period":  func() error { _, err := s.Create(ctx, "x", 100_000, nil, "daily", 0); return err },
	} {
		var in InputError
		if err := try(); !errors.As(err, &in) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(s.View().Portfolios) != 0 {
		t.Error("something was saved")
	}
	for _, m := range Mixes {
		sum := 0
		if _, err := cleanTargets(m.Holdings); err != nil || checkRebalance(m.Rebalance) != nil {
			t.Errorf("%s: %v", m.ID, err)
		}
		for _, h := range m.Holdings {
			sum += h.WeightBps
		}
		if sum != 10_000 {
			t.Errorf("%s adds up to %d", m.ID, sum)
		}
	}
}

func TestSimulate(t *testing.T) {
	young := func(k int) float64 {
		if k < 100 {
			return math.NaN()
		}
		return 10 * math.Pow(1.001, float64(k))
	}
	all := map[string][]market.Bar{"SPY": bars("SPY", 600, func(k int) float64 { return 100 * math.Pow(1.0005, float64(k)) }), "AAA": bars("AAA", 600, young)}
	r, err := simulate(all, []Target{{"AAA", 10_000}}, "yearly")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Note, "AAA") || r.Stats.CAGR < 0.27 || r.Stats.CAGR > 0.31 || r.BenchmarkStats.CAGR < 0.12 || r.BenchmarkStats.CAGR > 0.15 || len(r.Years) != 3 {
		t.Fatalf("%+v", r)
	}
	if r.Curve[len(r.Curve)-1].Value != r.Final || r.Final <= money.Cents(1_000_000) {
		t.Fatalf("final %s", r.Final)
	}
	if _, err := simulate(map[string][]market.Bar{"SPY": all["SPY"], "NEW": all["AAA"][480:]}, []Target{{"NEW", 10_000}}, "none"); err == nil {
		t.Error("20 days are not a look back")
	}
}

func TestPurchasePaidByASale(t *testing.T) {
	ctx := context.Background()
	halt := func(k int) float64 { // no price on 2026-02-03 and 02-04 (days 21 and 22)
		if k == 21 || k == 22 {
			return math.NaN()
		}
		return 50
	}
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, halt), "BBB": bars("BBB", 80, flat(20))})
	p, err := s.Create(ctx, "Switch", 1_000_000, []Target{{"AAA", 10_000}}, "none", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	place := func(o Order) error { return s.Place(ctx, p.ID, o) }
	for _, o := range []Order{{Symbol: "AAA", Side: "sell", Amount: 900_000}, {Symbol: "AAA", Side: "sell", All: true}} {
		if err := place(o); err != nil {
			t.Fatal(err)
		}
	}
	if err := place(Order{Symbol: "BBB", Side: "buy", Amount: 1_500_000}); err == nil {
		t.Fatal("the same shares paid twice")
	}
	if err := place(Order{Symbol: "BBB", Side: "buy", Amount: 990_000}); err != nil {
		t.Fatal(err)
	}
	orders := s.View().Portfolios[0].Orders
	if err := s.Cancel(ctx, p.ID, orders[1].ID); err == nil {
		t.Fatal("cancelled the sale that pays for a purchase")
	}
	f.at("2026-02-05", 11)
	s.Tick(ctx) // trading hours: nothing yet
	f.at("2026-02-05", 6)
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; q.LastDate != "2026-02-04" || len(q.Orders) != 3 {
		t.Fatalf("did not wait for the sale: %+v", q)
	}
	f.at("2026-02-05", 18)
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; len(q.Orders) != 0 || q.position("BBB") == nil || q.position("AAA") != nil {
		t.Fatalf("after the halt: %+v", q)
	}
}

func TestCancel(t *testing.T) {
	ctx := context.Background()
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, flat(50)), "BBB": bars("BBB", 80, flat(20))})
	p, err := s.Create(ctx, "Mix", 1_000_000, []Target{{"AAA", 5000}, {"BBB", 5000}}, "quarterly", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Cancel(ctx, p.ID, p.Orders[1].ID); err != nil {
		t.Fatal(err)
	}
	if q := s.View().Portfolios[0]; len(q.Targets) != 1 || q.Rebalance != "quarterly" {
		t.Fatalf("the next return to the mix would buy it: %+v", q.Targets)
	}
	f.at("2026-02-02", 16) // the close
	if err := s.Cancel(ctx, p.ID, p.Orders[0].ID); err == nil {
		t.Fatal("cancelled with the price known")
	}
	f.at("2026-02-03", 11)
	if err := s.Cancel(ctx, p.ID, p.Orders[0].ID); err == nil {
		t.Fatal("cancelled a day late")
	}
	if err := s.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if q, err := s.Create(ctx, "Next", 1_000_000, nil, "none", 0); err != nil || q.ID == p.ID {
		t.Fatalf("reused the ID: %v", err)
	}
}

func TestHaltedOrderCanBeCancelled(t *testing.T) {
	ctx := context.Background()
	halt := func(k int) float64 { // no price from 2026-02-02 (day 20) on
		if k >= 20 {
			return math.NaN()
		}
		return 50
	}
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, halt)})
	p, err := s.Create(ctx, "Halted", 1_000_000, []Target{{"AAA", 5000}}, "none", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	f.at("2026-02-03", 11)
	if err := s.Cancel(ctx, p.ID, p.Orders[0].ID); err != nil {
		t.Fatal(err)
	}
}

func TestLeftOutOfADownload(t *testing.T) {
	ctx := context.Background()
	all := map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, flat(50))}
	s, f := setup(t, all)
	p, err := s.Create(ctx, "Gap", 1_000_000, []Target{{"AAA", 5000}}, "none", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	if err := s.Place(ctx, p.ID, Order{Symbol: "AAA", Side: "sell", All: true}); err != nil {
		t.Fatal(err)
	}
	delete(all, "AAA")
	f.at("2026-02-03", 18)
	s.Tick(ctx)
	if v := s.View(); v.Portfolios[0].LastDate != "2026-02-02" || !strings.Contains(v.LastError, "AAA") {
		t.Fatalf("sold without a price: %+v %q", v.Portfolios[0], v.LastError)
	}
	f.at("2026-02-09", 18) // off in between: still only a few failed downloads
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; q.LastDate != "2026-02-02" {
		t.Fatalf("gave up too early: %+v", q)
	}
	f.at("2026-02-10", 18) // five trading days after the first
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; q.LastDate != "2026-02-10" || len(q.Positions) != 0 {
		t.Fatalf("never gave up: %+v", q)
	}
}

func TestRebalanceLeavesAHaltedHolding(t *testing.T) {
	ctx := context.Background()
	halt := func(k int) float64 { // no prices from 2026-03-23 on
		if k >= 55 {
			return math.NaN()
		}
		return 50
	}
	up := func(k int) float64 { return 100 * math.Pow(1.01, float64(k)) }
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, halt), "BBB": bars("BBB", 80, up), "CCC": bars("CCC", 80, flat(20))})
	p, err := s.Create(ctx, "Halt", 1_000_000, []Target{{"AAA", 4000}, {"BBB", 3000}, {"CCC", 3000}}, "quarterly", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.at("2026-04-01", 18)
	s.Tick(ctx)
	q := s.View().Portfolios[0]
	if q.Rebalanced != "2026-04-01" || q.position("AAA") == nil || q.position("AAA").Value != 399_600 {
		t.Fatalf("halted holding: %+v", q)
	}
	if r := float64(q.position("BBB").Value) / float64(q.position("CCC").Value); r < 0.99 || r > 1.01 || q.Cash > 1000 {
		t.Fatalf("the rest is not even: %v, cash %s", r, q.Cash)
	}
	// An order that is taken back leaves the automatic return on.
	if err := s.Place(ctx, p.ID, Order{Symbol: "CCC", Side: "sell", Amount: 1000}); err != nil {
		t.Fatal(err)
	}
	orders := s.View().Portfolios[0].Orders
	if err := s.Cancel(ctx, p.ID, orders[0].ID); err != nil || s.View().Portfolios[0].Rebalance != "quarterly" {
		t.Fatalf("return to the mix lost: %v", err)
	}
}

func TestThirtyDayRun(t *testing.T) {
	ctx := context.Background()
	up := func(k int) float64 { return 100 * math.Pow(1.01, float64(k)) }
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "ARKK": bars("ARKK", 80, up)})
	p, err := s.Create(ctx, "ARKK", 100_000, []Target{{"ARKK", 10_000}}, "none", 30)
	if err != nil || p.Ends != "2026-03-04" {
		t.Fatalf("%+v %v", p, err)
	}
	f.at("2026-03-03", 18)
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; q.Finished {
		t.Fatalf("a day early: %+v", q)
	}
	f.at("2026-03-04", 17) // after the last close, before the update
	if err := s.Place(ctx, p.ID, Order{Symbol: "ARKK", Side: "sell", All: true}); err == nil {
		t.Fatal("no close is left for it")
	}
	f.at("2026-03-04", 18)
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; q.LastDate != "2026-03-04" || !q.Finished {
		t.Fatalf("last day: %+v", q)
	}
	f.at("2026-03-10", 18)
	s.Tick(ctx)
	q := s.View().Portfolios[0]
	if !q.Finished || q.LastDate != "2026-03-04" || len(q.Positions) != 1 || q.Stats.Return < 0.2 {
		t.Fatalf("after the end: %+v", q)
	}
	if err := s.Place(ctx, p.ID, Order{Symbol: "ARKK", Side: "sell", All: true}); err == nil {
		t.Fatal("traded after the end")
	}
	f.at("2026-03-11", 18)
	s.Tick(ctx)
	if v := s.View(); v.LastError != "" || v.Portfolios[0].LastDate != "2026-03-04" {
		t.Fatalf("still running: %+v", v)
	}
}

func TestOrderLeftOutOfADownload(t *testing.T) {
	ctx := context.Background()
	all := map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, flat(50)), "BBB": bars("BBB", 80, flat(20))}
	s, f := setup(t, all)
	p, err := s.Create(ctx, "Two", 1_000_000, []Target{{"AAA", 5000}, {"BBB", 5000}}, "none", 0)
	if err != nil {
		t.Fatal(err)
	}
	bbb := all["BBB"]
	delete(all, "BBB")
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; q.LastDate != "" || q.Orders[1].NoClose != "2026-02-02" {
		t.Fatalf("did not wait: %+v", q)
	}
	all["BBB"] = bbb
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; len(q.Positions) != 2 || q.position("BBB").Since != "2026-02-02" || len(q.Missing) != 0 {
		t.Fatalf("not bought at the first close: %+v", q)
	}
	// AAA goes for good; BBB is left out once on the day AAA is given up.
	delete(all, "AAA")
	f.at("2026-02-03", 18)
	s.Tick(ctx)
	if err := s.Place(ctx, p.ID, Order{Symbol: "BBB", Side: "sell", All: true}); err != nil {
		t.Fatal(err)
	}
	delete(all, "BBB")
	f.at("2026-02-10", 18)
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; q.position("BBB") == nil || q.position("BBB").Stale || q.LastDate != "2026-02-02" {
		t.Fatalf("BBB given up at once: %+v", q)
	}
	if err := s.Cancel(ctx, p.ID, s.View().Portfolios[0].Orders[0].ID); err != nil {
		t.Fatalf("no price is known: %v", err)
	}
}

func TestCalendarIsLoadedFirst(t *testing.T) {
	ctx := context.Background()
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, flat(50))})
	full, synced := s.o.Calendar, false
	s.o.Calendar = func(ctx context.Context, from, to time.Time) (*market.Calendar, error) {
		if synced {
			return full(ctx, from, to)
		}
		return market.NewCalendar(nil, "", ""), nil
	}
	s.o.Sync = func(ctx context.Context) (*market.Calendar, error) {
		synced = true
		return full(ctx, time.Time{}, time.Time{})
	}
	f.at("2026-02-02", 14)
	if _, err := s.Create(ctx, "Afternoon", 100_000, []Target{{"AAA", 10_000}}, "none", 0); err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	if q := s.View().Portfolios[0]; len(q.Positions) != 1 || q.Positions[0].Since != "2026-02-02" {
		t.Fatalf("missed the close: %+v", q)
	}
}

func TestDeleteClearsItsError(t *testing.T) {
	ctx := context.Background()
	all := map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, flat(50))}
	s, f := setup(t, all)
	p, err := s.Create(ctx, "Gap", 100_000, []Target{{"AAA", 5000}}, "none", 0)
	if err != nil {
		t.Fatal(err)
	}
	delete(all, "AAA")
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	if s.View().LastError == "" {
		t.Fatal("no error to clear")
	}
	if err := s.Delete(ctx, p.ID); err != nil || s.View().LastError != "" {
		t.Fatalf("still shows %q (%v)", s.View().LastError, err)
	}
}
