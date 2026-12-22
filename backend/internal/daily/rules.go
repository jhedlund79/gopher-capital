// Package daily holds slow strategies that decide once a day from closing
// prices and trade at the next morning's open (D-067). They need only daily
// bars, which Alpaca serves free of charge once they are 15 minutes old, so
// they do not need the paid real-time feed.
//
// It is research with virtual money: it has no broker, places no orders and
// shares nothing with the trading session.
//
// Prices are adjusted daily bars used as ratios, so float64 is fine here;
// everything counted as money is integer cents (D-023).
package daily

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// Benchmark is what every rule is compared with.
const Benchmark = "SPY"

// CostBps is charged on every purchase and sale (spread and slippage).
const CostBps = 10

// Lookbacks in trading days.
const (
	days3M  = 63
	days6M  = 126
	days12M = 252
	longAvg = 200
	exitAvg = 5
	warmup  = days12M + 1
)

// Rule is one strategy. The parameters are the commonly published ones and
// were fixed before the first backtest; none was tuned on the results.
type Rule struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Symbols     []string `json:"symbols"`
	Slots       int      `json:"slots"` // equal parts the money is split into

	// decide returns what to hold from the next open on, given the closes up
	// to day i and what is held now.
	decide func(p *Panel, i int, held []string) []string
}

var (
	rotationFunds = []string{"SPY", "QQQ", "IWM", "EFA", "EEM", "VNQ", "TLT", "IEF", "GLD", "DBC"}
	dipFunds      = []string{"SPY", "QQQ", "IWM"}
)

const (
	rotationSlots = 3
	rotationKeep  = 5 // a held fund stays while it ranks this high
	dipRSI        = 10
)

// Rules are all candidates, the main one first. Funds only: a list of
// today's winning companies would flatter the backtest.
var Rules = []Rule{
	{ID: "rotation", Name: "Strongest funds", Slots: rotationSlots,
		Symbols:     rotationFunds,
		Description: "Holds the 3 strongest of 10 broad funds (stocks, bonds, property, gold, commodities) by their average 3-, 6- and 12-month return, and only while they are above their 200-day average. A fund is sold when it drops out of the top 5 or below that average.",
		decide:      rotation},
	{ID: "trend", Name: "S&P 500 with a trend filter", Slots: 1,
		Symbols:     []string{"SPY"},
		Description: "Holds SPY, the S&P 500 fund, while it closes above its 200-day average and stays in cash otherwise.",
		decide:      trend},
	{ID: "dip", Name: "Buy short dips", Slots: len(dipFunds),
		Symbols:     dipFunds,
		Description: "Buys SPY, QQQ or IWM after a sharp two-day dip (2-day RSI below 10) while above the 200-day average, and sells once it closes above its 5-day average, usually within a week.",
		decide:      dip},
}

// Hold is the plain S&P 500 investment. It can be followed as a paper run;
// the backtest already shows it as the benchmark.
var Hold = Rule{ID: "hold", Name: "Hold the S&P 500", Slots: 1,
	Symbols:     []string{Benchmark},
	Description: "Buys SPY, the fund that holds the S&P 500, and keeps it.",
	decide:      func(*Panel, int, []string) []string { return []string{Benchmark} }}

// PaperRules are the rules a paper run can follow.
func PaperRules() []Rule { return append(slices.Clone(Rules), Hold) }

// RuleByID finds a rule.
func RuleByID(id string) (Rule, bool) {
	for _, r := range PaperRules() {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

// AllSymbols is every fund any rule needs.
func AllSymbols() []string {
	out := []string{Benchmark}
	for _, r := range Rules {
		for _, s := range r.Symbols {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

func trend(p *Panel, i int, _ []string) []string {
	if aboveAverage(p.Closes[Benchmark], i) {
		return []string{Benchmark}
	}
	return nil
}

func rotation(p *Panel, i int, held []string) []string {
	type scored struct {
		sym   string
		score float64
	}
	var xs []scored
	for _, s := range rotationFunds {
		c := p.Closes[s]
		if !aboveAverage(c, i) {
			continue
		}
		now, a, b, d := closeAt(c, i), closeAt(c, i-days3M), closeAt(c, i-days6M), closeAt(c, i-days12M)
		score := (now/a + now/b + now/d) / 3
		if !math.IsNaN(score) {
			xs = append(xs, scored{s, score})
		}
	}
	sort.SliceStable(xs, func(a, b int) bool { return xs[a].score > xs[b].score })
	var out []string
	for k, x := range xs {
		if k < rotationKeep && slices.Contains(held, x.sym) {
			out = append(out, x.sym)
		}
	}
	for _, x := range xs {
		if len(out) >= rotationSlots {
			break
		}
		if !slices.Contains(out, x.sym) {
			out = append(out, x.sym)
		}
	}
	return out
}

func dip(p *Panel, i int, held []string) []string {
	var out []string
	for _, s := range dipFunds {
		c := p.Closes[s]
		if slices.Contains(held, s) {
			if closeAt(c, i) <= average(c, i, exitAvg) {
				out = append(out, s)
			}
		} else if aboveAverage(c, i) && rsi2(c, i) < dipRSI {
			out = append(out, s)
		}
	}
	return out
}

// Panel is adjusted daily opens and closes aligned on the benchmark's trading
// days; NaN where a fund has no bar.
type Panel struct {
	Dates  []string // exchange dates
	Opens  map[string][]float64
	Closes map[string][]float64
	index  map[string]int
}

// BuildPanel aligns bars on the benchmark's days.
func BuildPanel(bars map[string][]market.Bar) (*Panel, error) {
	p := &Panel{Opens: map[string][]float64{}, Closes: map[string][]float64{}, index: map[string]int{}}
	for _, b := range bars[Benchmark] {
		d := market.ExchangeDate(b.Start)
		if _, dup := p.index[d]; !dup {
			p.index[d] = 0
			p.Dates = append(p.Dates, d)
		}
	}
	if len(p.Dates) == 0 {
		return nil, errors.New("no daily prices for " + Benchmark)
	}
	sort.Strings(p.Dates)
	for i, d := range p.Dates {
		p.index[d] = i
	}
	for sym, list := range bars {
		o, c := make([]float64, len(p.Dates)), make([]float64, len(p.Dates))
		for i := range o {
			o[i], c[i] = math.NaN(), math.NaN()
		}
		for _, b := range list {
			if i, ok := p.index[market.ExchangeDate(b.Start)]; ok && b.Open > 0 && b.Close > 0 {
				o[i], c[i] = b.Open, b.Close
			}
		}
		p.Opens[sym], p.Closes[sym] = o, c
	}
	return p, nil
}

// truncate returns the panel without the days from n on.
func (p *Panel) truncate(n int) *Panel {
	return &Panel{Dates: p.Dates[:n], Opens: p.Opens, Closes: p.Closes, index: p.index}
}

// maxGap is how many days back a missing close is filled from.
const maxGap = 5

// closeAt is the newest close among the last few days ending at i, or NaN.
func closeAt(c []float64, i int) float64 {
	for j := min(i, len(c)-1); j >= 0 && j > i-maxGap; j-- {
		if !math.IsNaN(c[j]) {
			return c[j]
		}
	}
	return math.NaN()
}

// average is the mean of the last n closes, or NaN when more than a
// twentieth of them (at least one) is missing.
func average(c []float64, i, n int) float64 {
	if i-n+1 < 0 || i >= len(c) {
		return math.NaN()
	}
	sum, k := 0.0, 0
	for j := i - n + 1; j <= i; j++ {
		if !math.IsNaN(c[j]) {
			sum += c[j]
			k++
		}
	}
	if k == 0 || n-k > max(1, n/20) {
		return math.NaN()
	}
	return sum / float64(k)
}

func aboveAverage(c []float64, i int) bool { return closeAt(c, i) > average(c, i, longAvg) }

// rsi2 is the 2-day RSI with Wilder smoothing over the last 100 days
// (enough for the start value to stop mattering), or NaN.
func rsi2(c []float64, i int) float64 {
	const n, back = 2, 100
	if i < back {
		return math.NaN()
	}
	var up, down float64
	for j := i - back + 1; j <= i; j++ {
		ch := closeAt(c, j) - closeAt(c, j-1)
		if math.IsNaN(ch) {
			return math.NaN()
		}
		up = (up*(n-1) + math.Max(ch, 0)) / n
		down = (down*(n-1) + math.Max(-ch, 0)) / n
	}
	if up+down == 0 {
		return 50
	}
	return 100 * up / (up + down)
}

// openTime is the regular market open on an exchange date.
func openTime(date string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02 15:04", date+" 09:30", market.Exchange)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad date %q: %w", date, err)
	}
	return t, nil
}
