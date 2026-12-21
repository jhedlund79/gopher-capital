package performance

import (
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestCompute(t *testing.T) {
	trades := []broker.Trade{
		{Symbol: "AAPL", NetPnL: 300, Fees: 2, ExitReason: "target", OpenedAt: at("2026-12-01T15:00:00Z"), ClosedAt: at("2026-12-01T15:30:00Z")},
		{Symbol: "MSFT", NetPnL: -100, Fees: 2, ExitReason: "stop", OpenedAt: at("2026-12-01T16:00:00Z"), ClosedAt: at("2026-12-01T16:10:00Z")},
		{Symbol: "AAPL", NetPnL: -200, Fees: 2, ExitReason: "stop", OpenedAt: at("2026-12-02T15:00:00Z"), ClosedAt: at("2026-12-02T15:20:00Z")},
	}
	eq := []EquityPoint{
		{Time: at("2026-12-01T21:00:00Z"), Equity: 100200},
		{Time: at("2026-12-01T15:31:00Z"), Equity: 100300},
		{Time: at("2026-12-02T21:00:00Z"), Equity: 100000},
	}
	fills := []broker.Fill{{Slippage: 5}, {Slippage: 7}}
	st := Compute(Input{StartingCapital: 100000, Trades: trades, Fills: fills, Equity: eq, Now: at("2026-12-03T00:00:00Z")})

	if st.Trades != 3 || st.Wins != 1 || st.Losses != 2 {
		t.Fatalf("counts %+v", st)
	}
	if st.WinRate != 0.33 || st.ProfitFactor != 1 || st.AvgWin != 300 || st.AvgLoss != -150 || st.Expectancy != 0 {
		t.Errorf("ratios wr=%v pf=%v aw=%v al=%v ex=%v", st.WinRate, st.ProfitFactor, st.AvgWin, st.AvgLoss, st.Expectancy)
	}
	if st.PayoffRatio != 2 {
		t.Errorf("payoff %v", st.PayoffRatio)
	}
	if st.MaxDrawdown != 300 || st.CurrentDrawdown != 300 {
		t.Errorf("drawdown %v %v", st.MaxDrawdown, st.CurrentDrawdown)
	}
	if st.Slippage != 12 || st.Fees != 6 {
		t.Errorf("costs %v %v", st.Slippage, st.Fees)
	}
	if len(st.Days) != 2 {
		t.Fatalf("days %+v", st.Days)
	}
	d1, d2 := st.Days[0], st.Days[1]
	if d1.Date != "2026-12-01" || d1.StartEquity != 100000 || d1.EndEquity != 100200 || d1.PnL != 200 || d1.Trades != 2 {
		t.Errorf("day1 %+v", d1)
	}
	if d2.StartEquity != 100200 || d2.PnL != -200 || d2.Worst != -200 {
		t.Errorf("day2 %+v", d2)
	}
	if st.PositiveDays != 1 || st.NegativeDays != 1 || st.MaxLossStreak != 2 {
		t.Errorf("streaks/days %+v", st)
	}
	if st.BestTrade == nil || st.BestTrade.NetPnL != 300 || st.WorstTrade.NetPnL != -200 {
		t.Errorf("best/worst")
	}
	if st.BySymbol[0].Key != "AAPL" || st.BySymbol[0].NetPnL != 100 {
		t.Errorf("by symbol %+v", st.BySymbol)
	}
	if st.ByHour[0].Key != "10:00" || st.ByHour[0].Trades != 2 {
		t.Errorf("by hour %+v", st.ByHour)
	}
}

func TestComputeEmptyAndLiveEquity(t *testing.T) {
	st := Compute(Input{StartingCapital: 100000, Now: at("2026-12-03T15:00:00Z")})
	if st.CurrentEquity != 100000 || st.Trades != 0 || st.ProfitFactor != 0 || len(st.Days) != 0 {
		t.Errorf("empty %+v", st)
	}
	st = Compute(Input{StartingCapital: 100000, CurrentEquity: 99000, Now: at("2026-12-03T15:00:00Z")})
	if st.NetPnL != -1000 || st.Unrealized != -1000 || st.MaxDrawdown != 1000 || len(st.Days) != 1 {
		t.Errorf("live %+v", st)
	}
}
