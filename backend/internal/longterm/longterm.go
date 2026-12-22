// Package longterm ranks large US stocks for long-term (multi-month) buys
// and backtests the ranking against a benchmark (SPY by default).
//
// It is research only: it reads daily price history and news and never
// places, changes or cancels orders. The score comes from deterministic
// price factors; the local AI may nudge it from recent news (Jason's choice,
// D-058), and a missing or invalid AI answer simply leaves the nudge at 0.
//
// Prices here are analytic inputs (ratios and returns), not accounting
// values, so float64 is fine (see CLAUDE.md money rule, D-058).
package longterm

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// DefaultUniverse is about 110 large, liquid US stocks (roughly the S&P 100
// as of 2026). It is today's list, so backtests carry survivorship bias:
// companies that shrank or vanished are missing.
var DefaultUniverse = []string{
	"AAPL", "MSFT", "NVDA", "AMZN", "GOOGL", "META", "BRK.B", "AVGO", "TSLA", "LLY",
	"JPM", "V", "UNH", "XOM", "MA", "JNJ", "PG", "HD", "COST", "ABBV",
	"MRK", "WMT", "NFLX", "BAC", "CVX", "KO", "ADBE", "CRM", "PEP", "AMD",
	"TMO", "ORCL", "LIN", "ACN", "MCD", "CSCO", "ABT", "WFC", "DHR", "INTU",
	"TXN", "QCOM", "DIS", "PM", "VZ", "IBM", "AMGN", "CAT", "GE", "NOW",
	"ISRG", "AMAT", "CMCSA", "UNP", "NEE", "PFE", "GS", "SPGI", "RTX", "LOW",
	"HON", "BKNG", "T", "AXP", "UBER", "BLK", "ELV", "SYK", "MS", "PLD",
	"LMT", "TJX", "MDT", "DE", "C", "SCHW", "BMY", "GILD", "MDLZ", "ADP",
	"VRTX", "CB", "MMC", "CI", "SBUX", "MO", "LRCX", "REGN", "BA", "SO",
	"PANW", "ADI", "KLAC", "DUK", "MU", "ZTS", "CVS", "USB", "FDX", "NKE",
	"COP", "INTC", "MMM", "TGT", "GM", "F", "EMR", "COF", "PYPL", "ANET",
}

// Trading days per period.
const (
	daysYear   = 252
	daysMonth  = 21
	daysHalf   = 126
	smaDays    = 200
	minHistory = daysYear + 1
)

// Weights combine the factor z-scores. Positive is good for momentum and
// trend; volatility and drawdown are subtracted.
type Weights struct {
	Momentum   float64 `json:"momentum"`
	Trend      float64 `json:"trend"`
	Volatility float64 `json:"volatility"`
	Drawdown   float64 `json:"drawdown"`
}

// Config controls ranking and backtests.
type Config struct {
	Universe  []string `json:"universe"`
	Benchmark string   `json:"benchmark"`
	TopN      int      `json:"top_n"`
	Weights   Weights  `json:"weights"`
	// RequireUptrend skips stocks below their 200-day average.
	RequireUptrend bool `json:"require_uptrend"`
	// CostBps is the round-trip cost per unit of turnover in backtests
	// (spread + slippage), in basis points.
	CostBps float64 `json:"cost_bps"`
	// NewsWeight scales the AI news score (-1..1) into z-score units.
	// 0 turns news off.
	NewsWeight float64 `json:"news_weight"`
	// NewsVeto drops a stock the AI flags as a serious red flag.
	NewsVeto bool `json:"news_veto"`
	// NewsCandidates is how many top price-ranked stocks get a news check.
	NewsCandidates int `json:"news_candidates"`
	// NewsDays is how far back headlines are read.
	NewsDays int `json:"news_days"`
	// Holdings are stocks Jason already owns (AXP employee stock). They are
	// always ranked and news-checked and shown even outside the top N.
	Holdings []string `json:"holdings"`
	// NoAutoRefresh stops the weekly refresh of the ranking (D-071).
	NoAutoRefresh bool `json:"no_auto_refresh"`
}

// Symbols returns the universe plus holdings, deduplicated.
func (c Config) Symbols() []string {
	out := slices.Clone(c.Universe)
	for _, h := range c.Holdings {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// Defaults are the starting values.
func Defaults() Config {
	return Config{
		Universe: slices.Clone(DefaultUniverse), Benchmark: "SPY", TopN: 10,
		Weights:        Weights{Momentum: 0.45, Trend: 0.20, Volatility: 0.20, Drawdown: 0.15},
		RequireUptrend: true, CostBps: 10,
		NewsWeight: 0.5, NewsVeto: true, NewsCandidates: 20, NewsDays: 30,
		Holdings: []string{"AXP"},
	}
}

var tickerRE = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)

// Validate checks the configuration.
func (c Config) Validate() error {
	var errs []error
	if len(c.Universe) < 2 || len(c.Universe) > 500 {
		errs = append(errs, errors.New("universe must have 2-500 symbols"))
	}
	for _, s := range c.Universe {
		if !tickerRE.MatchString(s) {
			errs = append(errs, fmt.Errorf("bad symbol %q", s))
		}
	}
	if len(c.Holdings) > 20 {
		errs = append(errs, errors.New("at most 20 holdings"))
	}
	for _, s := range c.Holdings {
		if !tickerRE.MatchString(s) {
			errs = append(errs, fmt.Errorf("bad holding %q", s))
		}
	}
	if !tickerRE.MatchString(c.Benchmark) {
		errs = append(errs, fmt.Errorf("bad benchmark %q", c.Benchmark))
	}
	if c.TopN < 1 || c.TopN > 50 {
		errs = append(errs, errors.New("top n must be 1-50"))
	}
	w := c.Weights
	for _, v := range []float64{w.Momentum, w.Trend, w.Volatility, w.Drawdown} {
		if v < 0 || v > 5 || math.IsNaN(v) {
			errs = append(errs, errors.New("weights must be 0-5"))
			break
		}
	}
	if c.CostBps < 0 || c.CostBps > 500 {
		errs = append(errs, errors.New("cost must be 0-500 bps"))
	}
	if c.NewsWeight < 0 || c.NewsWeight > 3 {
		errs = append(errs, errors.New("news weight must be 0-3"))
	}
	if c.NewsCandidates < 0 || c.NewsCandidates > 50 {
		errs = append(errs, errors.New("news candidates must be 0-50"))
	}
	if c.NewsDays < 1 || c.NewsDays > 90 {
		errs = append(errs, errors.New("news days must be 1-90"))
	}
	return errors.Join(errs...)
}

// Panel is aligned daily closes: one row per benchmark trading day, NaN
// where a symbol has no bar that day (not yet listed, data gap).
type Panel struct {
	Dates  []time.Time
	Closes map[string][]float64
}

// BuildPanel aligns adjusted daily bars on the benchmark's trading days.
func BuildPanel(bars map[string][]market.Bar, benchmark string) (*Panel, error) {
	bb := bars[benchmark]
	if len(bb) == 0 {
		return nil, fmt.Errorf("no daily bars for benchmark %s", benchmark)
	}
	bb = slices.Clone(bb)
	sort.Slice(bb, func(i, j int) bool { return bb[i].Start.Before(bb[j].Start) })
	p := &Panel{Closes: make(map[string][]float64, len(bars))}
	idx := make(map[string]int, len(bb))
	for _, b := range bb {
		d := market.ExchangeDate(b.Start)
		if _, dup := idx[d]; dup {
			continue
		}
		idx[d] = len(p.Dates)
		p.Dates = append(p.Dates, b.Start)
	}
	for sym, list := range bars {
		row := make([]float64, len(p.Dates))
		for i := range row {
			row[i] = math.NaN()
		}
		for _, b := range list {
			if i, ok := idx[market.ExchangeDate(b.Start)]; ok && b.Close > 0 {
				row[i] = b.Close
			}
		}
		p.Closes[sym] = row
	}
	return p, nil
}

// Factors are one stock's price measures on one day.
type Factors struct {
	Momentum   float64 `json:"momentum_12_1"` // return from 12 months ago to 1 month ago
	Return1M   float64 `json:"return_1m"`     // last month (shown, not scored: it tends to reverse)
	Trend      float64 `json:"trend"`         // close / 200-day average - 1
	Volatility float64 `json:"volatility"`    // annualised stdev of daily returns, last 6 months
	Drawdown   float64 `json:"max_drawdown"`  // worst peak-to-trough drop in the last year (positive)
	Close      float64 `json:"close"`
}

// ComputeFactors measures c at index i. ok is false without a full year of
// history (at most 5% of days missing).
func ComputeFactors(c []float64, i int) (Factors, bool) {
	if i < minHistory-1 || i >= len(c) {
		return Factors{}, false
	}
	at := func(k int) float64 {
		// nearest earlier valid close within 5 days
		for j := k; j >= 0 && j > k-5; j-- {
			if !math.IsNaN(c[j]) {
				return c[j]
			}
		}
		return math.NaN()
	}
	now, m1, m12 := c[i], at(i-daysMonth), at(i-daysYear)
	if math.IsNaN(now) || math.IsNaN(m1) || math.IsNaN(m12) {
		return Factors{}, false
	}
	missing := 0
	for j := i - daysYear; j <= i; j++ {
		if math.IsNaN(c[j]) {
			missing++
		}
	}
	if missing > daysYear/20 {
		return Factors{}, false
	}
	f := Factors{Close: now, Momentum: m1/m12 - 1, Return1M: now/m1 - 1}
	var sum float64
	n := 0
	for j := i - smaDays + 1; j <= i; j++ {
		if !math.IsNaN(c[j]) {
			sum += c[j]
			n++
		}
	}
	f.Trend = now/(sum/float64(n)) - 1
	var rets []float64
	for j := i - daysHalf + 1; j <= i; j++ {
		if !math.IsNaN(c[j]) && !math.IsNaN(c[j-1]) {
			rets = append(rets, math.Log(c[j]/c[j-1]))
		}
	}
	_, sd := meanStd(rets)
	f.Volatility = sd * math.Sqrt(daysYear)
	peak := 0.0
	for j := i - daysYear + 1; j <= i; j++ {
		if math.IsNaN(c[j]) {
			continue
		}
		peak = math.Max(peak, c[j])
		f.Drawdown = math.Max(f.Drawdown, (peak-c[j])/peak)
	}
	return f, true
}

func meanStd(xs []float64) (float64, float64) {
	if len(xs) < 2 {
		return 0, 0
	}
	var m float64
	for _, x := range xs {
		m += x
	}
	m /= float64(len(xs))
	var v float64
	for _, x := range xs {
		v += (x - m) * (x - m)
	}
	return m, math.Sqrt(v / float64(len(xs)-1))
}

// NewsScore is the local AI's read of a stock's recent headlines.
type NewsScore struct {
	Score     float64  `json:"score"` // -1 (very negative) .. 1 (very positive)
	RedFlag   bool     `json:"red_flag"`
	Summary   string   `json:"summary"`
	Headlines []string `json:"headlines"`
	Model     string   `json:"model,omitempty"`
	// Error is set when the AI could not score (the nudge is then 0).
	Error string `json:"error,omitempty"`
}

// Candidate is one ranked stock.
type Candidate struct {
	Symbol     string     `json:"symbol"`
	Rank       int        `json:"rank"` // 1-based among eligible stocks; 0 if not eligible
	Score      float64    `json:"score"`
	PriceScore float64    `json:"price_score"`
	NewsAdj    float64    `json:"news_adjustment"`
	Eligible   bool       `json:"eligible"`
	Excluded   string     `json:"excluded,omitempty"`
	Factors    Factors    `json:"factors"`
	Z          Weights    `json:"z"` // factor z-scores (volatility/drawdown: higher = riskier)
	Reasons    []string   `json:"reasons"`
	News       *NewsScore `json:"news,omitempty"`
}

// Rank scores every universe stock at index i of the panel. news may be nil.
// Returned candidates are sorted: eligible by score, then the rest.
func Rank(p *Panel, i int, cfg Config, news map[string]NewsScore) []Candidate {
	var cands []Candidate
	for _, sym := range cfg.Symbols() {
		c := Candidate{Symbol: sym, Reasons: []string{}}
		closes, ok := p.Closes[sym]
		if !ok {
			c.Excluded = "no price data"
			cands = append(cands, c)
			continue
		}
		f, ok := ComputeFactors(closes, i)
		if !ok {
			c.Excluded = "less than a year of clean price history"
			cands = append(cands, c)
			continue
		}
		c.Factors, c.Eligible = f, true
		cands = append(cands, c)
	}
	z := func(get func(Factors) float64) []float64 {
		var xs []float64
		for _, c := range cands {
			if c.Eligible {
				xs = append(xs, get(c.Factors))
			}
		}
		m, sd := meanStd(xs)
		out := make([]float64, len(cands))
		for k, c := range cands {
			if c.Eligible && sd > 0 {
				out[k] = math.Max(-3, math.Min(3, (get(c.Factors)-m)/sd))
			}
		}
		return out
	}
	zm := z(func(f Factors) float64 { return f.Momentum })
	zt := z(func(f Factors) float64 { return f.Trend })
	zv := z(func(f Factors) float64 { return f.Volatility })
	zd := z(func(f Factors) float64 { return f.Drawdown })
	w := cfg.Weights
	for k := range cands {
		c := &cands[k]
		if !c.Eligible {
			continue
		}
		c.Z = Weights{Momentum: zm[k], Trend: zt[k], Volatility: zv[k], Drawdown: zd[k]}
		c.PriceScore = w.Momentum*zm[k] + w.Trend*zt[k] - w.Volatility*zv[k] - w.Drawdown*zd[k]
		c.Score = c.PriceScore
		if cfg.RequireUptrend && c.Factors.Trend < 0 {
			c.Eligible = false
			c.Excluded = "below its 200-day average"
		}
		if ns, ok := news[c.Symbol]; ok {
			n := ns
			c.News = &n
			if ns.Error == "" {
				c.NewsAdj = cfg.NewsWeight * math.Max(-1, math.Min(1, ns.Score))
				c.Score += c.NewsAdj
				if cfg.NewsVeto && ns.RedFlag && c.Eligible {
					c.Eligible = false
					c.Excluded = "local AI flagged serious negative news"
				}
			}
		}
		c.Reasons = reasons(*c)
	}
	sort.SliceStable(cands, func(a, b int) bool {
		if cands[a].Eligible != cands[b].Eligible {
			return cands[a].Eligible
		}
		if cands[a].Score != cands[b].Score {
			return cands[a].Score > cands[b].Score
		}
		return cands[a].Symbol < cands[b].Symbol
	})
	r := 0
	for k := range cands {
		if cands[k].Eligible {
			r++
			cands[k].Rank = r
		}
	}
	return cands
}

func pct(x float64) string { return fmt.Sprintf("%.0f%%", math.Abs(x)*100) }

func reasons(c Candidate) []string {
	f := c.Factors
	var out []string
	dir := "Up"
	if f.Momentum < 0 {
		dir = "Down"
	}
	out = append(out, fmt.Sprintf("%s %s over the past year (not counting the last month)", dir, pct(f.Momentum)))
	if f.Trend >= 0 {
		out = append(out, fmt.Sprintf("%s above its 200-day average", pct(f.Trend)))
	} else {
		out = append(out, fmt.Sprintf("%s below its 200-day average", pct(f.Trend)))
	}
	calm := "calmer than most of the list"
	if c.Z.Volatility > 0.5 {
		calm = "swings more than most of the list"
	} else if c.Z.Volatility > -0.5 {
		calm = "about average swings for the list"
	}
	out = append(out, fmt.Sprintf("Volatility %s a year, %s", pct(f.Volatility), calm))
	out = append(out, fmt.Sprintf("Worst drop in the past year: %s", pct(f.Drawdown)))
	if c.News != nil {
		switch {
		case c.News.Error != "":
			out = append(out, "News not scored: "+c.News.Error)
		case c.News.Summary != "":
			out = append(out, "News: "+strings.TrimSpace(c.News.Summary))
		}
	}
	return out
}

// Top returns the first n eligible candidates.
func Top(cands []Candidate, n int) []Candidate {
	var out []Candidate
	for _, c := range cands {
		if c.Eligible && len(out) < n {
			out = append(out, c)
		}
	}
	return out
}
