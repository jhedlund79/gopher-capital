package longterm

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// Stats summarise one equity curve.
type Stats struct {
	TotalReturn float64 `json:"total_return"`
	CAGR        float64 `json:"cagr"`
	MaxDrawdown float64 `json:"max_drawdown"`
	Volatility  float64 `json:"volatility"`
	Sharpe      float64 `json:"sharpe"` // no risk-free rate subtracted
}

// CurvePoint is one day of both equity curves, starting at 10,000.
type CurvePoint struct {
	Date      string  `json:"date"`
	Strategy  float64 `json:"strategy"`
	Benchmark float64 `json:"benchmark"`
}

// Rebalance is one monthly portfolio change.
type Rebalance struct {
	SignalDate string   `json:"signal_date"`
	TradeDate  string   `json:"trade_date"`
	Picks      []string `json:"picks"`
	Turnover   float64  `json:"turnover"` // sum of |weight change|, 0..2
	// Return and BenchmarkReturn cover this holding period.
	Return          float64 `json:"return"`
	BenchmarkReturn float64 `json:"benchmark_return"`
}

// YearRow compares one calendar year.
type YearRow struct {
	Year      int     `json:"year"`
	Strategy  float64 `json:"strategy"`
	Benchmark float64 `json:"benchmark"`
}

// BacktestResult is a full run.
type BacktestResult struct {
	From         string       `json:"from"`
	To           string       `json:"to"`
	Benchmark    string       `json:"benchmark"`
	TopN         int          `json:"top_n"`
	CostBps      float64      `json:"cost_bps"`
	Strategy     Stats        `json:"strategy"`
	BenchStats   Stats        `json:"benchmark_stats"`
	PeriodsBeat  int          `json:"periods_beat"`
	Periods      int          `json:"periods"`
	AvgTurnover  float64      `json:"avg_turnover"`
	Curve        []CurvePoint `json:"curve"`
	Rebalances   []Rebalance  `json:"rebalances"`
	Years        []YearRow    `json:"years"`
	NewsIncluded bool         `json:"news_included"`
	Caveats      []string     `json:"caveats"`
}

const startEquity = 10_000

// Backtest replays the price-only ranking month by month over [from, to]:
// on each month's last trading day it ranks with data up to that close,
// then trades at the next day's close (no look-ahead), holding the top N
// equally weighted until the next rebalance. Empty slots stay in cash.
// News is not replayed (scoring years of headlines with the local AI is
// too slow), which the result says.
func Backtest(p *Panel, cfg Config, from, to time.Time) (BacktestResult, error) {
	bench := p.Closes[cfg.Benchmark]
	if bench == nil {
		return BacktestResult{}, fmt.Errorf("no benchmark %s in the data", cfg.Benchmark)
	}
	ncfg := cfg
	ncfg.NewsWeight = 0
	ncfg.NewsVeto = false

	// signal days: last trading day of each month, with a year of warm-up
	var signals []int
	for i := minHistory - 1; i < len(p.Dates)-1; i++ {
		d := p.Dates[i]
		if d.Before(from) || d.After(to) {
			continue
		}
		if market.ExchangeDate(p.Dates[i+1])[:7] != market.ExchangeDate(d)[:7] {
			signals = append(signals, i)
		}
	}
	if len(signals) < 2 {
		return BacktestResult{}, errors.New("not enough history for a backtest: need a year of warm-up plus at least two month-ends in the range")
	}
	last := len(p.Dates) - 1
	for last > 0 && p.Dates[last].After(to) {
		last--
	}
	price := func(sym string, i int) float64 {
		c := p.Closes[sym]
		for j := i; j >= 0; j-- {
			if !math.IsNaN(c[j]) {
				return c[j]
			}
		}
		return math.NaN()
	}

	res := BacktestResult{
		From: market.ExchangeDate(p.Dates[signals[0]+1]), To: market.ExchangeDate(p.Dates[last]),
		Benchmark: cfg.Benchmark, TopN: cfg.TopN, CostBps: cfg.CostBps,
	}
	start := signals[0] + 1
	units := map[string]float64{}
	cash := float64(startEquity)
	benchUnits := startEquity / bench[start]
	value := func(i int) float64 {
		v := cash
		for s, u := range units {
			v += u * price(s, i)
		}
		return v
	}
	var turnovers []float64
	next := 0
	var periodStart, benchStart float64
	for i := start; i <= last; i++ {
		if next < len(signals) && i == signals[next]+1 {
			if next > 0 {
				r := &res.Rebalances[len(res.Rebalances)-1]
				r.Return = value(i)/periodStart - 1
				r.BenchmarkReturn = bench[i]/benchStart - 1
			}
			eq := value(i)
			old := map[string]float64{}
			for s, u := range units {
				old[s] = u * price(s, i) / eq
			}
			picks := Top(Rank(p, signals[next], ncfg, nil), cfg.TopN)
			target := map[string]float64{}
			names := make([]string, 0, len(picks))
			for _, c := range picks {
				if px := price(c.Symbol, i); !math.IsNaN(px) {
					target[c.Symbol] = 1 / float64(cfg.TopN)
					names = append(names, c.Symbol)
				}
			}
			turn := 0.0
			for s, w := range target {
				turn += math.Abs(w - old[s])
			}
			for s, w := range old {
				if _, ok := target[s]; !ok {
					turn += w
				}
			}
			eq -= eq * turn * cfg.CostBps / 10_000
			units = map[string]float64{}
			cash = eq
			for s, w := range target {
				units[s] = eq * w / price(s, i)
				cash -= eq * w
			}
			turnovers = append(turnovers, turn)
			res.Rebalances = append(res.Rebalances, Rebalance{
				SignalDate: market.ExchangeDate(p.Dates[signals[next]]), TradeDate: market.ExchangeDate(p.Dates[i]),
				Picks: names, Turnover: turn,
			})
			periodStart, benchStart = value(i), bench[i]
			next++
		}
		res.Curve = append(res.Curve, CurvePoint{
			Date: market.ExchangeDate(p.Dates[i]), Strategy: value(i), Benchmark: benchUnits * price(cfg.Benchmark, i),
		})
	}
	if n := len(res.Rebalances); n > 0 {
		r := &res.Rebalances[n-1]
		r.Return = value(last)/periodStart - 1
		r.BenchmarkReturn = price(cfg.Benchmark, last)/benchStart - 1
	}
	for _, r := range res.Rebalances {
		res.Periods++
		if r.Return > r.BenchmarkReturn {
			res.PeriodsBeat++
		}
	}
	var tsum float64
	for _, t := range turnovers[1:] { // first is the initial buy
		tsum += t
	}
	if len(turnovers) > 1 {
		res.AvgTurnover = tsum / float64(len(turnovers)-1)
	}
	s, b := make([]float64, len(res.Curve)), make([]float64, len(res.Curve))
	for k, pt := range res.Curve {
		s[k], b[k] = pt.Strategy, pt.Benchmark
	}
	years := p.Dates[last].Sub(p.Dates[start]).Hours() / 24 / 365.25
	res.Strategy, res.BenchStats = stats(s, years), stats(b, years)
	res.Years = yearRows(res.Curve)
	res.Caveats = []string{
		"Survivorship bias: the list is today's large companies, so stocks that fell out of it are missing and results look better than they would have.",
		"News is not replayed: the backtest tests the price ranking only; the live list also uses the local AI's news score.",
		"Prices are split- and dividend-adjusted closes; trades fill at the close after each month-end with the set cost, no taxes.",
		"Past performance does not predict future returns. This is research, not financial advice.",
	}
	return res, nil
}

// CurveStats summarises a curve of daily values that spans years.
func CurveStats(v []float64, years float64) Stats { return stats(v, years) }

func stats(v []float64, years float64) Stats {
	if len(v) < 2 || v[0] <= 0 {
		return Stats{}
	}
	st := Stats{TotalReturn: v[len(v)-1]/v[0] - 1}
	if years > 0 {
		st.CAGR = math.Pow(v[len(v)-1]/v[0], 1/years) - 1
	}
	peak := v[0]
	rets := make([]float64, 0, len(v)-1)
	for k, x := range v {
		peak = math.Max(peak, x)
		st.MaxDrawdown = math.Max(st.MaxDrawdown, (peak-x)/peak)
		if k > 0 {
			rets = append(rets, x/v[k-1]-1)
		}
	}
	m, sd := meanStd(rets)
	st.Volatility = sd * math.Sqrt(daysYear)
	if sd > 0 {
		st.Sharpe = m / sd * math.Sqrt(daysYear)
	}
	return st
}

func yearRows(curve []CurvePoint) []YearRow {
	var out []YearRow
	var y int
	var s0, b0, s1, b1 float64
	flush := func() {
		if y != 0 {
			out = append(out, YearRow{Year: y, Strategy: s1/s0 - 1, Benchmark: b1/b0 - 1})
		}
	}
	for _, pt := range curve {
		var py int
		fmt.Sscanf(pt.Date[:4], "%d", &py)
		if py != y {
			if y != 0 {
				// the year starts from the previous year's last close
				flush()
				s0, b0 = s1, b1
			} else {
				s0, b0 = pt.Strategy, pt.Benchmark
			}
			y = py
		}
		s1, b1 = pt.Strategy, pt.Benchmark
	}
	flush()
	return out
}
