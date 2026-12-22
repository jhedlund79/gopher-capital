package reports

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

func TestHoldingsMonth(t *testing.T) {
	pts := []ValuePoint{{"2026-11-28", 110_000, 100_000}, {"2026-12-01", 104_500, 101_000}, {"2026-12-31", 121_000, 99_000}, {"2027-01-04", 1, 1}}
	m := HoldingsMonth("X", "SPY", pts, 100_000, "2026-12")
	if m == nil || m.From != "2026-12-01" || m.To != "2026-12-31" || m.Value != 121_000 || signedPct(m.Return) != "+10.0%" || signedPct(m.Benchmark) != "-1.0%" {
		t.Fatalf("december %+v", m)
	}
	if m := HoldingsMonth("X", "SPY", pts, 100_000, "2026-11"); signedPct(m.Return) != "+10.0%" {
		t.Fatalf("first month starts from the capital: %+v", m)
	}
	if HoldingsMonth("X", "SPY", pts, 100_000, "2026-10") != nil {
		t.Fatal("a month without values")
	}
}

func TestComposeFitsAnAlert(t *testing.T) {
	spy := 0.0123
	m := Monthly{Month: "2026-12", Complete: true,
		Trading:  &MonthTrading{PnL: -123_456, Return: -0.0004, Trades: 1234, Wins: 567, DataCost: 9_900, Benchmark: &spy},
		Longterm: &MonthHoldings{Name: "Long-term picks", Against: "QQQ", Return: 0.1, Benchmark: 0.05, Value: money.Cents(100_000_000)},
		Daily:    &MonthHoldings{Name: "Daily strategy (Strongest funds)", Against: "SPY", Return: 0.1, Benchmark: 0.05, Value: money.Cents(100_000_000)}}
	if !m.Compose() || m.Title != "December 2026 report" {
		t.Fatalf("%+v", m)
	}
	if len(m.Text) > 500 || !strings.Contains(m.Text, "-$1234.56 (+0.0%)") || !strings.Contains(m.Text, "After $99.00 of market data: -$1333.56") {
		t.Fatalf("%d bytes: %s", len(m.Text), m.Text)
	}
	m.RealMoney = true
	if m.Compose(); !strings.Contains(m.Text, "for the trading run this month; the rest is virtual money") || len(m.Text) > 500 {
		t.Fatalf("%d bytes: %s", len(m.Text), m.Text)
	}
	empty := Monthly{Month: "2026-12"}
	if empty.Compose() {
		t.Fatal("composed an empty report")
	}
}

// monthData serves one snapshot a day.
type monthData struct {
	profitData
	snaps map[string][]simulation.Snapshot
}

func (d monthData) Snapshots(_ context.Context, id string, _ time.Time, _ int) ([]simulation.Snapshot, error) {
	return d.snaps[id], nil
}

func TestMonthTradingCountsOnlyTheMonth(t *testing.T) {
	at := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 15, 0, 0, 0, market.Exchange) }
	bar := func(m time.Month, d int, px float64) market.Bar {
		return market.Bar{Symbol: "SPY", Start: at(m, d), Open: px, Close: px}
	}
	ended := at(3, 13)
	d := monthData{
		profitData: profitData{
			sessions: []simulation.Session{
				{ID: "old", Feed: "iex", StartedAt: at(1, 5), EndedAt: &ended, Status: simulation.StatusCompleted},
				{ID: "new", Feed: "iex", StartedAt: at(4, 1), Status: simulation.StatusRunning},
			},
			trades: map[string][]broker.Trade{"old": {
				{NetPnL: 500, OpenedAt: at(2, 27), ClosedAt: at(2, 27)}, {NetPnL: 700, OpenedAt: at(3, 3), ClosedAt: at(3, 3)}, {NetPnL: -200, OpenedAt: at(3, 12), ClosedAt: at(3, 12)},
			}},
			bars: []market.Bar{bar(2, 27, 98), bar(3, 2, 100), bar(3, 12, 102)},
		},
		snaps: map[string][]simulation.Snapshot{"old": {
			{TakenAt: at(2, 27), Equity: 100_500}, {TakenAt: at(3, 3), Equity: 101_200}, {TakenAt: at(3, 12), Equity: 101_000},
		}},
	}
	s := New(d, nil, nil, "5Min")
	s.now = func() time.Time { return at(4, 1) }
	s.dataCost = 9_900
	m, err := s.MonthTrading(context.Background(), "2026-03")
	if err != nil || m == nil {
		t.Fatal(m, err)
	}
	if m.SessionID != "old" || m.StartEquity != 100_500 || m.EndEquity != 101_000 || m.PnL != 500 || m.Trades != 2 || m.Wins != 1 {
		t.Fatalf("%+v", m)
	}
	if m.DataCost < 4_000 || m.DataCost > 4_200 { // 12.6 days, not the whole month
		t.Fatalf("data cost %s", m.DataCost)
	}
	if m.Benchmark == nil || signedPct(*m.Benchmark) != "+4.1%" {
		t.Fatalf("benchmark %v", m.Benchmark)
	}
	// A second run in the same month is added, not shown instead.
	d.sessions = append(d.sessions, simulation.Session{ID: "second", Feed: "iex", StartedAt: at(3, 16), Status: simulation.StatusRunning})
	d.trades["second"] = []broker.Trade{{NetPnL: 1000, OpenedAt: at(3, 20), ClosedAt: at(3, 20)}}
	d.snaps["second"] = []simulation.Snapshot{{TakenAt: at(3, 20), Equity: 101_000}}
	d.bars = append(d.bars, bar(3, 17, 100), bar(3, 31, 110))
	s.d = d
	two, err := s.MonthTrading(context.Background(), "2026-03")
	if err != nil || two.Runs != 2 || two.PnL != 1500 || two.Trades != 3 || two.From != "2026-03-03" || two.To != "2026-03-20" ||
		signedPct(two.Return) != "+1.5%" || two.Benchmark == nil || signedPct(*two.Benchmark) != "+14.5%" || two.DataCost <= m.DataCost {
		t.Fatalf("two runs: %+v %v", two, err)
	}
	if m, err := s.MonthTrading(context.Background(), "2025-12"); m != nil || err != nil {
		t.Fatalf("a month before any run: %+v %v", m, err)
	}
}
