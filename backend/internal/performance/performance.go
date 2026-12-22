// Package performance computes trading statistics from a simulated (or,
// later, paper) account's closed trades, fills and equity snapshots. It is
// pure: callers load the data, this package only does arithmetic, so the
// dashboard, the daily summaries and the 30-day report all agree.
package performance

import (
	"math"
	"sort"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// EquityPoint is one equity observation.
type EquityPoint struct {
	Time   time.Time   `json:"time"`
	Equity money.Cents `json:"equity_cents"`
}

// Input is everything the calculation needs.
type Input struct {
	StartingCapital money.Cents
	Trades          []broker.Trade
	Fills           []broker.Fill
	Equity          []EquityPoint // any order; sorted internally
	// CurrentEquity, when > 0, is the live valuation (counts for the last day
	// and the drawdown even if no snapshot has been taken yet).
	CurrentEquity money.Cents
	Now           time.Time
}

// Day is one exchange date.
type Day struct {
	Date        string      `json:"date"` // YYYY-MM-DD, New York
	StartEquity money.Cents `json:"start_equity_cents"`
	EndEquity   money.Cents `json:"end_equity_cents"`
	PnL         money.Cents `json:"pnl_cents"`
	ReturnPct   float64     `json:"return_pct"`
	Trades      int         `json:"trades"`
	Wins        int         `json:"wins"`
	Losses      int         `json:"losses"`
	Realized    money.Cents `json:"realized_pnl_cents"`
	Fees        money.Cents `json:"fees_cents"`
	Best        money.Cents `json:"best_trade_cents"`
	Worst       money.Cents `json:"worst_trade_cents"`
}

// Group is a breakdown bucket (by symbol, exit reason or hour).
type Group struct {
	Key     string      `json:"key"`
	Trades  int         `json:"trades"`
	Wins    int         `json:"wins"`
	NetPnL  money.Cents `json:"net_pnl_cents"`
	WinRate float64     `json:"win_rate"`
}

// Stats is the full set of statistics.
type Stats struct {
	StartingCapital money.Cents   `json:"starting_capital_cents"`
	CurrentEquity   money.Cents   `json:"current_equity_cents"`
	NetPnL          money.Cents   `json:"net_pnl_cents"`
	ReturnPct       float64       `json:"return_pct"`
	Realized        money.Cents   `json:"realized_pnl_cents"`
	Unrealized      money.Cents   `json:"unrealized_pnl_cents"`
	Trades          int           `json:"trades"`
	Wins            int           `json:"wins"`
	Losses          int           `json:"losses"`
	WinRate         float64       `json:"win_rate"` // 0..1
	AvgWin          money.Cents   `json:"avg_win_cents"`
	AvgLoss         money.Cents   `json:"avg_loss_cents"` // negative
	Expectancy      money.Cents   `json:"expectancy_cents"`
	ProfitFactor    float64       `json:"profit_factor"` // 0 when there are no losses
	PayoffRatio     float64       `json:"payoff_ratio"`  // avg win / |avg loss|
	BestTrade       *broker.Trade `json:"best_trade,omitempty"`
	WorstTrade      *broker.Trade `json:"worst_trade,omitempty"`
	MaxDrawdown     money.Cents   `json:"max_drawdown_cents"`
	MaxDrawdownPct  float64       `json:"max_drawdown_pct"`
	CurrentDrawdown money.Cents   `json:"current_drawdown_cents"`
	Fees            money.Cents   `json:"fees_cents"`
	Slippage        money.Cents   `json:"slippage_cents"`
	AvgHoldMinutes  float64       `json:"avg_hold_minutes"`
	MaxWinStreak    int           `json:"max_win_streak"`
	MaxLossStreak   int           `json:"max_loss_streak"`
	TradingDays     int           `json:"trading_days"`
	PositiveDays    int           `json:"positive_days"`
	NegativeDays    int           `json:"negative_days"`
	DailySharpe     float64       `json:"daily_sharpe"` // annualised, 0 with <2 days; indicative only
	Days            []Day         `json:"days"`
	BySymbol        []Group       `json:"by_symbol"`
	ByExitReason    []Group       `json:"by_exit_reason"`
	ByHour          []Group       `json:"by_entry_hour"` // New York hour the position was opened
	ByStrategy      []Group       `json:"by_strategy"`   // strategy whose signal opened the position
	Equity          []EquityPoint `json:"equity"`
	Drawdown        []EquityPoint `json:"drawdown"` // equity minus running peak (≤ 0)
	GeneratedAt     time.Time     `json:"generated_at"`
}

var newYork = func() *time.Location {
	l, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.FixedZone("ET", -5*3600)
	}
	return l
}()

// ExchangeDate returns the New York calendar date of t.
func ExchangeDate(t time.Time) string { return t.In(newYork).Format("2006-01-02") }

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Compute derives all statistics.
func Compute(in Input) Stats {
	st := Stats{StartingCapital: in.StartingCapital, GeneratedAt: in.Now.UTC()}
	eq := append([]EquityPoint(nil), in.Equity...)
	sort.SliceStable(eq, func(i, j int) bool { return eq[i].Time.Before(eq[j].Time) })
	if in.CurrentEquity > 0 {
		now := in.Now
		if len(eq) > 0 && now.Before(eq[len(eq)-1].Time) {
			now = eq[len(eq)-1].Time
		}
		eq = append(eq, EquityPoint{Time: now, Equity: in.CurrentEquity})
	}
	st.CurrentEquity = in.StartingCapital
	if len(eq) > 0 {
		st.CurrentEquity = eq[len(eq)-1].Equity
	}
	st.NetPnL = st.CurrentEquity - in.StartingCapital
	if in.StartingCapital > 0 {
		st.ReturnPct = round2(float64(st.NetPnL) / float64(in.StartingCapital) * 100)
	}

	trades := append([]broker.Trade(nil), in.Trades...)
	sort.SliceStable(trades, func(i, j int) bool { return trades[i].ClosedAt.Before(trades[j].ClosedAt) })
	var grossWin, grossLoss money.Cents
	var holdMin float64
	streakW, streakL := 0, 0
	bySym, byReason, byHour, byStrat := map[string]*Group{}, map[string]*Group{}, map[string]*Group{}, map[string]*Group{}
	add := func(m map[string]*Group, k string, t broker.Trade) {
		g := m[k]
		if g == nil {
			g = &Group{Key: k}
			m[k] = g
		}
		g.Trades++
		g.NetPnL += t.NetPnL
		if t.NetPnL > 0 {
			g.Wins++
		}
	}
	for i := range trades {
		t := trades[i]
		st.Trades++
		st.Realized += t.NetPnL
		st.Fees += t.Fees
		if t.NetPnL > 0 {
			st.Wins++
			grossWin += t.NetPnL
			streakW++
			streakL = 0
		} else {
			st.Losses++
			grossLoss -= t.NetPnL
			streakL++
			streakW = 0
		}
		st.MaxWinStreak = max(st.MaxWinStreak, streakW)
		st.MaxLossStreak = max(st.MaxLossStreak, streakL)
		if !t.OpenedAt.IsZero() {
			holdMin += t.ClosedAt.Sub(t.OpenedAt).Minutes()
		}
		if st.BestTrade == nil || t.NetPnL > st.BestTrade.NetPnL {
			st.BestTrade = &trades[i]
		}
		if st.WorstTrade == nil || t.NetPnL < st.WorstTrade.NetPnL {
			st.WorstTrade = &trades[i]
		}
		add(bySym, t.Symbol, t)
		add(byReason, t.ExitReason, t)
		add(byHour, t.OpenedAt.In(newYork).Format("15:00"), t)
		add(byStrat, StrategyKey(t), t)
	}
	st.Unrealized = st.NetPnL - st.Realized
	if st.Trades > 0 {
		st.WinRate = round2(float64(st.Wins) / float64(st.Trades))
		st.Expectancy = (grossWin - grossLoss) / money.Cents(st.Trades)
		st.AvgHoldMinutes = round2(holdMin / float64(st.Trades))
	}
	if st.Wins > 0 {
		st.AvgWin = grossWin / money.Cents(st.Wins)
	}
	if st.Losses > 0 {
		st.AvgLoss = -grossLoss / money.Cents(st.Losses)
	}
	if grossLoss > 0 {
		st.ProfitFactor = round2(float64(grossWin) / float64(grossLoss))
	}
	if st.AvgLoss != 0 {
		st.PayoffRatio = round2(float64(st.AvgWin) / float64(-st.AvgLoss))
	}
	for _, f := range in.Fills {
		st.Slippage += f.Slippage
	}
	st.BySymbol, st.ByExitReason, st.ByHour = groups(bySym, true), groups(byReason, true), groups(byHour, false)
	st.ByStrategy = groups(byStrat, true)

	// Equity curve, drawdown.
	peak := in.StartingCapital
	st.Equity = eq
	st.Drawdown = make([]EquityPoint, 0, len(eq))
	for _, p := range eq {
		peak = money.Max(peak, p.Equity)
		dd := peak - p.Equity
		st.Drawdown = append(st.Drawdown, EquityPoint{Time: p.Time, Equity: -dd})
		if dd > st.MaxDrawdown {
			st.MaxDrawdown = dd
			st.MaxDrawdownPct = round2(float64(dd) / float64(peak) * 100)
		}
	}
	if len(eq) > 0 {
		st.CurrentDrawdown = peak - eq[len(eq)-1].Equity
	}
	st.Days = days(in.StartingCapital, eq, trades)
	var rets []float64
	for _, d := range st.Days {
		st.TradingDays++
		switch {
		case d.PnL > 0:
			st.PositiveDays++
		case d.PnL < 0:
			st.NegativeDays++
		}
		rets = append(rets, d.ReturnPct/100)
	}
	st.DailySharpe = sharpe(rets)
	return st
}

func groups(m map[string]*Group, byPnL bool) []Group {
	out := make([]Group, 0, len(m))
	for _, g := range m {
		if g.Trades > 0 {
			g.WinRate = round2(float64(g.Wins) / float64(g.Trades))
		}
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if byPnL && out[i].NetPnL != out[j].NetPnL {
			return out[i].NetPnL > out[j].NetPnL
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// days builds one row per exchange date that has an equity point or a
// closed trade. A day's start equity is the previous day's end.
func days(start money.Cents, eq []EquityPoint, trades []broker.Trade) []Day {
	byDate := map[string]*Day{}
	var order []string
	get := func(date string) *Day {
		d := byDate[date]
		if d == nil {
			d = &Day{Date: date}
			byDate[date] = d
			order = append(order, date)
		}
		return d
	}
	for _, p := range eq {
		get(ExchangeDate(p.Time)).EndEquity = p.Equity // last one wins (sorted)
	}
	for _, t := range trades {
		d := get(ExchangeDate(t.ClosedAt))
		d.Trades++
		d.Realized += t.NetPnL
		d.Fees += t.Fees
		if t.NetPnL > 0 {
			d.Wins++
		} else {
			d.Losses++
		}
		if d.Trades == 1 || t.NetPnL > d.Best {
			d.Best = t.NetPnL
		}
		if d.Trades == 1 || t.NetPnL < d.Worst {
			d.Worst = t.NetPnL
		}
	}
	sort.Strings(order)
	out := make([]Day, 0, len(order))
	prev := start
	for _, date := range order {
		d := byDate[date]
		d.StartEquity = prev
		if d.EndEquity == 0 { // trades but no snapshot that day
			d.EndEquity = prev + d.Realized
		}
		d.PnL = d.EndEquity - d.StartEquity
		if d.StartEquity > 0 {
			d.ReturnPct = round2(float64(d.PnL) / float64(d.StartEquity) * 100)
		}
		prev = d.EndEquity
		out = append(out, *d)
	}
	return out
}

func sharpe(r []float64) float64 {
	if len(r) < 2 {
		return 0
	}
	var mean float64
	for _, v := range r {
		mean += v
	}
	mean /= float64(len(r))
	var ss float64
	for _, v := range r {
		ss += (v - mean) * (v - mean)
	}
	sd := math.Sqrt(ss / float64(len(r)-1))
	if sd == 0 {
		return 0
	}
	return round2(mean / sd * math.Sqrt(252))
}

// UnknownStrategy labels trades whose opening signal is not known.
const UnknownStrategy = "unattributed"

// StrategyKey is the per-strategy grouping key of a trade.
func StrategyKey(t broker.Trade) string {
	if t.Strategy == "" {
		return UnknownStrategy
	}
	return t.Strategy
}

// ByStrategy groups closed trades by the strategy that opened them, best
// net P&L first.
func ByStrategy(trades []broker.Trade) []Group {
	m := map[string]*Group{}
	for _, t := range trades {
		g := m[StrategyKey(t)]
		if g == nil {
			g = &Group{Key: StrategyKey(t)}
			m[g.Key] = g
		}
		g.Trades++
		g.NetPnL += t.NetPnL
		if t.NetPnL > 0 {
			g.Wins++
		}
	}
	return groups(m, true)
}
