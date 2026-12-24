package reports

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

func tradesOf(n int, pnl ...money.Cents) []broker.Trade {
	out := make([]broker.Trade, n)
	for i := range out {
		out[i].NetPnL = pnl[i%len(pnl)]
	}
	return out
}

func statusOf(c ProfitCheck, id string) string {
	for _, it := range c.Items {
		if it.ID == id {
			return it.Status
		}
	}
	return ""
}

func TestEvaluateProfit(t *testing.T) {
	bench := money.Cents(2000)
	good := profitInput{days: 31, length: 31 * 24 * time.Hour, capital: 100000, net: 15000, trades: tradesOf(40, 900, -150), monthlyData: 9900, bench: &bench, variants: 1}
	if c := evaluateProfit(good); !c.Passed || c.DataCost < 9900 || c.DataCost > 10200 || c.NetAfterCosts != 15000-c.DataCost || c.BreakEvenPct != 9.9 {
		t.Fatalf("good run %+v", c)
	}
	cases := map[string]struct {
		edit func(*profitInput)
		item string
	}{
		"interim":               {func(i *profitInput) { i.interim = true }, "finished"},
		"few trades":            {func(i *profitInput) { i.trades = tradesOf(29, 900) }, "enough_trades"},
		"data fee eats profit":  {func(i *profitInput) { i.net = 9000 }, "profit"},
		"benchmark did better":  {func(i *profitInput) { b := money.Cents(9000); i.bench = &b }, "beats_benchmark"},
		"no benchmark (closed)": {func(i *profitInput) { i.bench = nil }, "beats_benchmark"},
	}
	for name, tc := range cases {
		in := good
		tc.edit(&in)
		if c := evaluateProfit(in); c.Passed || statusOf(c, tc.item) != "not_met" {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

// A $100 live run faces the same percentage as a $1,000 one, not all of the
// data cost.
func TestSmallRunCarriesItsShareOfDataCost(t *testing.T) {
	bench := money.Cents(200)
	in := profitInput{days: 31, length: 31 * 24 * time.Hour, capital: 10000, net: 1500, trades: tradesOf(40, 90, -15), monthlyData: 9900, bench: &bench, variants: 1}
	if c := evaluateProfit(in); !c.Passed || c.DataCost < 990 || c.DataCost > 1020 || c.BreakEvenPct != 9.9 {
		t.Errorf("+15%%: %+v", c)
	}
	in.net = 900
	if c := evaluateProfit(in); c.Passed {
		t.Errorf("+9%% does not cover the share: %+v", c)
	}
}

func TestLuckPct(t *testing.T) {
	if _, ok := luckPct(tradesOf(9, 1, 2)); ok {
		t.Error("too few trades accepted")
	}
	if p, ok := luckPct(tradesOf(40, 100, -100)); !ok || p < 49 || p > 51 {
		t.Errorf("zero average: %v", p)
	}
	if p, _ := luckPct(tradesOf(40, 300, -100)); p > 1 {
		t.Errorf("strong average: %v", p)
	}
}

// profitData serves only what ProfitCheck reads.
type profitData struct {
	Data
	sessions []simulation.Session
	trades   map[string][]broker.Trade
	equity   map[string]money.Cents
	bars     []market.Bar
}

func (d profitData) Sessions(context.Context) ([]simulation.Session, error) { return d.sessions, nil }
func (d profitData) Session(_ context.Context, id string) (simulation.Session, bool, error) {
	for _, s := range d.sessions {
		if s.ID == id {
			return s, true, nil
		}
	}
	return simulation.Session{}, false, nil
}
func (d profitData) AccountForSession(_ context.Context, id string) (broker.Account, error) {
	return broker.Account{ID: id, StartingCash: 100000}, nil
}
func (d profitData) AllTrades(_ context.Context, id string) ([]broker.Trade, error) {
	return d.trades[id], nil
}
func (d profitData) AllFills(context.Context, string) ([]broker.Fill, error) { return nil, nil }
func (d profitData) Snapshots(_ context.Context, id string, _ time.Time, _ int) ([]simulation.Snapshot, error) {
	return []simulation.Snapshot{{Equity: d.equity[id]}}, nil
}
func (d profitData) SignalsSince(context.Context, time.Time) ([]strategy.Signal, error) {
	return nil, nil
}
func (d profitData) StoredBarsFeed(_ context.Context, feed market.Feed, sym string, _ market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	var out []market.Bar
	for _, b := range d.bars {
		if feed == market.FeedIEX && sym == ProfitBenchmark && !b.Start.Before(from) && b.Start.Before(to) {
			out = append(out, b)
		}
	}
	return out, nil
}

func TestProfitCheckUsesLatestFinishedRun(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 15, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.AddDate(0, 0, n) }
	fin := func(id string, from, to int, st simulation.SessionStatus) simulation.Session {
		e := day(to)
		return simulation.Session{ID: id, Status: st, Feed: "iex", StartedAt: day(from), EndedAt: &e}
	}
	d := profitData{
		sessions: []simulation.Session{
			{ID: "now", Status: simulation.StatusRunning, StartedAt: day(80)},
			fin("short", 75, 80, simulation.StatusCompleted),
			fin("aborted", 72, 110, simulation.StatusAborted),
			fin("lost", 40, 71, simulation.StatusCompleted),
			fin("won", 0, 31, simulation.StatusCompleted),
		},
		trades: map[string][]broker.Trade{"won": tradesOf(40, 1000), "lost": tradesOf(40, -100)},
		equity: map[string]money.Cents{"won": 140000, "lost": 96000, "now": 100000},
		bars: []market.Bar{{Start: day(1), Open: 100, Close: 100}, {Start: day(30), Open: 102, Close: 102},
			{Start: day(41), Open: 100, Close: 100}, {Start: day(70), Open: 110, Close: 110}},
	}
	s := New(d, nil, nil, market.Timeframe("5Min"))
	s.SetMonthlyDataCost(9900)
	s.now = func() time.Time { return day(85) }
	c, err := s.ProfitCheck(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionID != "lost" || c.Passed || c.Interim || c.BenchmarkPnL == nil || *c.BenchmarkPnL != 10000 {
		t.Fatalf("an older win must not hide the latest loss: %+v", c)
	}
	// A run stopped by hand, or a continuous one still going, counts as well.
	for _, status := range []simulation.SessionStatus{simulation.StatusAborted, simulation.StatusRunning} {
		later := fin("lost", 40, 71, status)
		if status == simulation.StatusRunning {
			later.EndedAt, later.Continuous = nil, true
		}
		alt := d
		alt.sessions = []simulation.Session{d.sessions[4], later}
		s.d = alt
		if c, err = s.ProfitCheck(context.Background()); err != nil || c.Passed || c.SessionID != "lost" {
			t.Fatalf("%s: a later losing run must count: %+v %v", status, c, err)
		}
	}
	// A win by a retired strategy never counts toward real money (D-079).
	old := d
	old.sessions = d.sessions[4:]
	old.trades = map[string][]broker.Trade{"won": tradesOf(40, 1000)}
	for i := range old.trades["won"] {
		old.trades["won"][i].Strategy = strategy.MomentumID
	}
	s.d = old
	if c, err = s.ProfitCheck(context.Background()); err != nil || c.Passed || c.Interim || statusOf(c, "not_retired") != "not_met" || statusOf(c, "beats_benchmark") != "met" {
		t.Fatalf("a retired strategy passed: %+v %v", c, err)
	}
	// A later run without trades (a live dry run) says nothing either way.
	d.sessions = []simulation.Session{d.sessions[4], fin("dry", 40, 71, simulation.StatusCompleted)}
	s.d = d
	if c, err = s.ProfitCheck(context.Background()); err != nil || !c.Passed || c.SessionID != "won" || *c.BenchmarkPnL != 2000 {
		t.Fatalf("winning run: %+v %v", c, err)
	}
	d.sessions = []simulation.Session{{ID: "now", Status: simulation.StatusRunning, StartedAt: day(80)}}
	s.d = d
	if c, err = s.ProfitCheck(context.Background()); err != nil || !c.Interim || c.Passed || c.SessionID != "now" {
		t.Fatalf("interim: %+v %v", c, err)
	}
}
