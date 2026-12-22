package daily

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

const backtestCapital money.Cents = 100_000 // $1,000, like the paper run

// Period is one stretch of the test, for the rule and for SPY.
type Period struct {
	Label     string  `json:"label"`
	Rule      float64 `json:"rule"`
	Benchmark float64 `json:"benchmark"`
}

// Verdicts, from the numbers alone.
const (
	VerdictBeat   = "beat"   // more than SPY overall and in both halves
	VerdictCalmer = "calmer" // less return, but more per unit of risk and a clearly smaller worst drop
	VerdictMixed  = "mixed"  // more than SPY overall, but not in both halves
	VerdictWorse  = "worse"
)

// RuleResult is one rule over the whole test.
type RuleResult struct {
	Rule
	Stats      longterm.Stats `json:"stats"`
	Final      money.Cents    `json:"final_cents"`
	Costs      money.Cents    `json:"costs_cents"`
	Trades     int            `json:"trades"` // completed round trips
	Wins       int            `json:"wins"`
	InMarket   float64        `json:"in_market"` // share of days holding anything
	Halves     []Period       `json:"halves"`
	Years      []Period       `json:"years"`
	Verdict    string         `json:"verdict"`
	VerdictMsg string         `json:"verdict_text"`
	Curve      []CurvePoint   `json:"curve"`
	// SameDates is the return over the dates of the intraday run below.
	SameDates *float64 `json:"same_dates,omitempty"`
}

// CurvePoint is a weekly point of the equity curve.
type CurvePoint struct {
	Date  string      `json:"date"`
	Value money.Cents `json:"value_cents"`
}

// Intraday is the current minute-by-minute strategy's saved backtest that
// covers the most days.
type Intraday struct {
	RunID      string      `json:"run_id"`
	StrategyID string      `json:"strategy_id"`
	From       string      `json:"from"`
	To         string      `json:"to"`
	Sessions   int         `json:"sessions"`
	Trades     int         `json:"trades"`
	Capital    money.Cents `json:"capital_cents"`
	NetPnL     money.Cents `json:"net_pnl_cents"`   // after spread, slippage and fees
	DataCost   money.Cents `json:"data_cost_cents"` // real-time data over the same dates
	// Return and ReturnAfterData are fractions of the starting capital.
	Return          float64  `json:"return"`
	ReturnAfterData float64  `json:"return_after_data"`
	Benchmark       *float64 `json:"benchmark,omitempty"` // SPY on the same dates
	Note            string   `json:"note,omitempty"`
}

// Backtest is a full comparison.
type Backtest struct {
	From        string         `json:"from"`
	To          string         `json:"to"`
	RanAt       time.Time      `json:"ran_at"`
	Feed        market.Feed    `json:"feed"`
	Note        string         `json:"note,omitempty"`
	Capital     money.Cents    `json:"capital_cents"`
	CostBps     float64        `json:"cost_bps"`
	Benchmark   string         `json:"benchmark"`
	BenchStats  longterm.Stats `json:"benchmark_stats"`
	BenchFinal  money.Cents    `json:"benchmark_final_cents"`
	BenchCurve  []CurvePoint   `json:"benchmark_curve"`
	Rules       []RuleResult   `json:"rules"`
	Intraday    *Intraday      `json:"intraday,omitempty"`
	MonthlyData money.Cents    `json:"monthly_data_cents"`
	Caveats     []string       `json:"caveats"`
}

// replay runs one rule from its first decision at the close of day start to
// the close of day end.
func replay(p *Panel, rule Rule, start, end int) (*Book, error) {
	b := newBook(rule.ID, backtestCapital)
	for i := start; i <= end; i++ {
		open, err := openTime(p.Dates[i])
		if err != nil {
			return nil, err
		}
		at := open.Add(10 * time.Hour) // the evening after the close
		if err := b.step(p, i, rule, &at); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// RunBacktest replays every rule over the whole panel after a year of
// warm-up: decisions use closes up to one day, trades happen at the next
// day's open.
func RunBacktest(p *Panel) (Backtest, error) {
	start, end := warmup-1, len(p.Dates)-1
	if end-start < 2*days12M {
		return Backtest{}, fmt.Errorf("not enough daily history: have %d days, need %d", len(p.Dates), warmup+2*days12M)
	}
	res := Backtest{From: p.Dates[start+1], To: p.Dates[end], Capital: backtestCapital, CostBps: CostBps, Benchmark: Benchmark}
	for _, rule := range Rules {
		b, err := replay(p, rule, start, end)
		if err != nil {
			return Backtest{}, fmt.Errorf("%s: %w", rule.ID, err)
		}
		if len(b.Points) == 0 {
			return Backtest{}, errors.New("no trading days to test")
		}
		vals, bench := curves(b)
		years := yearsBetween(p.Dates[start], p.Dates[end])
		r := RuleResult{Rule: rule, Stats: longterm.CurveStats(vals, years), Costs: b.Costs, Trades: len(b.Trades),
			Final: b.Points[len(b.Points)-1].Value, Halves: halves(b), Years: byYear(b), Curve: weekly(b.Points, func(x Point) money.Cents { return x.Value })}
		for _, t := range b.Trades {
			if t.PnL > 0 {
				r.Wins++
			}
		}
		in := 0
		for _, x := range b.Points {
			if x.Invested {
				in++
			}
		}
		r.InMarket = float64(in) / float64(len(b.Points))
		if res.BenchFinal == 0 {
			res.BenchStats = longterm.CurveStats(bench, years)
			res.BenchFinal = b.Points[len(b.Points)-1].Benchmark
			res.BenchCurve = weekly(b.Points, func(x Point) money.Cents { return x.Benchmark })
		}
		r.Verdict, r.VerdictMsg = verdict(r.Stats, res.BenchStats, r.Halves)
		res.Rules = append(res.Rules, r)
	}
	res.Caveats = []string{
		"The rules and their numbers are the commonly published ones, set before the first run. They are popular because they worked in the past, so expect less from here on.",
		"Every rule tested is shown, including the losing ones. Picking the best of three after seeing the results flatters it.",
		fmt.Sprintf("Decisions use the closing price; trades fill at the next day's official open with %d basis points of cost each way. Cash earns nothing here, and taxes are left out: frequent sales are taxed as short-term gains, holding SPY is not.", CostBps),
		"Prices include dividends, for the rules and for SPY.",
		"Past results do not predict future returns. This is research, not financial advice.",
	}
	return res, nil
}

// CompareIntraday adds the current strategy's result and what each rule and
// SPY did on the same dates.
func (r *Backtest) CompareIntraday(p *Panel, in Intraday) error {
	r.Intraday = &in
	first, last := -1, -1
	for i, d := range p.Dates {
		if d >= in.From && first < 0 {
			first = i
		}
		if d <= in.To {
			last = i
		}
	}
	if first < warmup || last < first || p.Dates[len(p.Dates)-1] < in.To && last-first+1 < in.Sessions {
		r.Intraday.Note = "The daily prices do not cover these dates, so there is nothing to compare."
		return nil
	}
	for k := range r.Rules {
		b, err := replay(p, r.Rules[k].Rule, first-1, last)
		if err != nil {
			return err
		}
		end := b.Points[len(b.Points)-1]
		v := ratio(end.Value, b.Capital)
		r.Rules[k].SameDates = &v
		bench := ratio(end.Benchmark, b.Capital)
		r.Intraday.Benchmark = &bench
	}
	return nil
}

func ratio(v, base money.Cents) float64 { return float64(v)/float64(base) - 1 }

func yearsBetween(a, b string) float64 {
	x, err1 := time.Parse(time.DateOnly, a)
	y, err2 := time.Parse(time.DateOnly, b)
	if err1 != nil || err2 != nil {
		return 0
	}
	return y.Sub(x).Hours() / 24 / 365.25
}

// curves are the daily values, starting from the capital.
func curves(b *Book) (rule, bench []float64) {
	rule, bench = []float64{float64(b.Capital)}, []float64{float64(b.Capital)}
	for _, x := range b.Points {
		rule, bench = append(rule, float64(x.Value)), append(bench, float64(x.Benchmark))
	}
	return rule, bench
}

func halves(b *Book) []Period {
	mid := b.Points[(len(b.Points)-1)/2]
	end := b.Points[len(b.Points)-1]
	return []Period{
		{Label: b.Points[0].Date + " to " + mid.Date, Rule: ratio(mid.Value, b.Capital), Benchmark: ratio(mid.Benchmark, b.Capital)},
		{Label: mid.Date + " to " + end.Date, Rule: ratio(end.Value, mid.Value), Benchmark: ratio(end.Benchmark, mid.Benchmark)},
	}
}

func byYear(b *Book) []Period {
	var out []Period
	v0, b0 := b.Capital, b.Capital
	for i, x := range b.Points {
		if i+1 < len(b.Points) && b.Points[i+1].Date[:4] == x.Date[:4] {
			continue
		}
		if _, err := strconv.Atoi(x.Date[:4]); err == nil {
			out = append(out, Period{Label: x.Date[:4], Rule: ratio(x.Value, v0), Benchmark: ratio(x.Benchmark, b0)})
		}
		v0, b0 = x.Value, x.Benchmark
	}
	return out
}

func weekly(pts []Point, get func(Point) money.Cents) []CurvePoint {
	var out []CurvePoint
	for i, x := range pts {
		if i%5 == 0 || i == len(pts)-1 {
			out = append(out, CurvePoint{Date: x.Date, Value: get(x)})
		}
	}
	return out
}

func verdict(s, b longterm.Stats, hs []Period) (string, string) {
	both := true
	for _, h := range hs {
		both = both && h.Rule > h.Benchmark
	}
	pct := func(x float64) string { return fmt.Sprintf("%.1f%%", math.Abs(x)*100) }
	gap := fmt.Sprintf("%.1f%% a year against %.1f%% for %s", s.CAGR*100, b.CAGR*100, Benchmark)
	drop := fmt.Sprintf("worst drop %s against %s", pct(s.MaxDrawdown), pct(b.MaxDrawdown))
	switch {
	case s.CAGR > b.CAGR && both:
		return VerdictBeat, "Beat " + Benchmark + " overall and in both halves: " + gap + ", " + drop + "."
	case s.CAGR > b.CAGR:
		return VerdictMixed, "Ahead of " + Benchmark + " overall but not in both halves, so it may be luck: " + gap + ", " + drop + "."
	case s.Sharpe > b.Sharpe && s.MaxDrawdown < 0.75*b.MaxDrawdown:
		return VerdictCalmer, "Earned less than " + Benchmark + " with a smaller ride down: " + gap + ", " + drop + "."
	default:
		return VerdictWorse, "Did worse than holding " + Benchmark + ": " + gap + ", " + drop + "."
	}
}
