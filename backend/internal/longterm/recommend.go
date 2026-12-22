package longterm

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// Buy recommendations (D-071) turn the ranking into "buy" or "watch" by
// asking, for every top stock, what the past-price test and the news say.
// Nothing here trades: they are for reading and for paper portfolios.

// holdDays is the holding time a recommendation is judged on: 6 months.
const holdDays = daysHalf

const (
	evidenceYears    = 5                   // look-back of an automatic test
	evidenceMaxAge   = 35 * 24 * time.Hour // then it is run again
	minStarts        = 24                  // month-ends needed to judge the ranking
	minOwnMonths     = 6                   // months in the top list needed to judge one stock
	rankingMaxAge    = 10 * 24 * time.Hour // older rankings recommend nothing
	autoRefreshAfter = 7 * 24 * time.Hour
	retestAfter      = time.Hour // wait before a failed test is tried again
	newsCut          = 0.3       // news scores beyond this count as good or bad
)

// Horizon is how past picks did over one holding time, before taxes and
// after trading costs. Every pick of every month-end counts once.
type Horizon struct {
	Days      int     `json:"days"`
	Months    int     `json:"months"`
	Starts    int     `json:"starts"` // month-ends with a full holding time after them
	Picks     int     `json:"picks"`
	Return    float64 `json:"return"`         // average pick
	Benchmark float64 `json:"benchmark"`      // same dates
	List      float64 `json:"list"`           // average stock on the whole list, same dates
	BeatBench float64 `json:"beat_benchmark"` // share of picks ahead of the benchmark
	Lost      float64 `json:"lost"`           // share of picks that lost money
	// Separate is how many holding times fit side by side: the monthly
	// starts overlap, so they are far fewer independent tries than Starts.
	Separate int `json:"separate"`
	// EdgeWithoutBest is the average lead over the list when the stock that
	// helped most (Best) is left out.
	Best            string  `json:"best,omitempty"`
	EdgeWithoutBest float64 `json:"edge_without_best"`
}

// SymbolRecord is how one stock did after each month-end it was in the top list.
type SymbolRecord struct {
	Symbol    string  `json:"symbol"`
	Months    int     `json:"months"`
	Return    float64 `json:"return"`
	Benchmark float64 `json:"benchmark"`
	Beat      int     `json:"beat"` // months after which it beat the benchmark
}

// Evidence is the pick-by-pick result of the past-price test.
type Evidence struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Years       int            `json:"years"`
	Config      Config         `json:"config"`
	Horizons    []Horizon      `json:"horizons"`
	Symbols     []SymbolRecord `json:"symbols"` // at the 6-month holding time
}

// matches reports whether the test ranked stocks the way cfg does.
func (e *Evidence) matches(cfg Config) bool {
	c := e.Config
	return slices.Equal(c.Universe, cfg.Universe) && c.Benchmark == cfg.Benchmark && c.TopN == cfg.TopN &&
		c.Weights == cfg.Weights && c.RequireUptrend == cfg.RequireUptrend && c.CostBps == cfg.CostBps
}

func (e *Evidence) horizon() *Horizon {
	for i := range e.Horizons {
		if e.Horizons[i].Days == holdDays {
			return &e.Horizons[i]
		}
	}
	return nil
}

func (e *Evidence) symbol(s string) *SymbolRecord {
	for i := range e.Symbols {
		if e.Symbols[i].Symbol == s {
			return &e.Symbols[i]
		}
	}
	return nil
}

// monthEnds are the last trading days of each month in [from, to] that have
// a year of history before them and a trading day after them.
func monthEnds(p *Panel, from, to time.Time) []int {
	var out []int
	for i := minHistory - 1; i < len(p.Dates)-1; i++ {
		d := p.Dates[i]
		if d.Before(from) || d.After(to) {
			continue
		}
		if market.ExchangeDate(p.Dates[i+1])[:7] != market.ExchangeDate(d)[:7] {
			out = append(out, i)
		}
	}
	return out
}

// Study follows every past pick on its own: ranked at a month-end, bought at
// the next close, held for 1, 3, 6 and 12 months. The news is not replayed.
func Study(p *Panel, cfg Config, from, to time.Time) Evidence {
	cfg.NewsWeight, cfg.NewsVeto, cfg.Holdings = 0, false, nil
	ev := Evidence{Config: cfg, Symbols: []SymbolRecord{}}
	signals := monthEnds(p, from, to)
	picks := make([][]Candidate, len(signals))
	for k, i := range signals {
		picks[k] = Top(Rank(p, i, cfg, nil), cfg.TopN)
	}
	last := len(p.Dates) - 1
	for last > 0 && p.Dates[last].After(to) {
		last--
	}
	cost := 2 * cfg.CostBps / 10_000 // bought once, sold once
	// gain is the return from close a to close b; a stock that stopped
	// trading in between keeps its last close.
	gain := func(sym string, a, b int) (float64, bool) {
		c := p.Closes[sym]
		if c == nil || math.IsNaN(c[a]) {
			return 0, false
		}
		return lastClose(c, b, b-a+1)/c[a] - 1, true
	}
	for _, days := range []int{daysMonth, 3 * daysMonth, holdDays, daysYear} {
		h := Horizon{Days: days, Months: days / daysMonth}
		lead := map[string]float64{} // summed lead over the list, per stock
		count := map[string]int{}
		recs := map[string]*SymbolRecord{}
		for k, i := range signals {
			a, b := i+1, i+1+days
			if b > last {
				break
			}
			bench, ok := gain(cfg.Benchmark, a, b)
			if !ok {
				continue
			}
			var list float64
			n := 0
			for _, s := range cfg.Universe {
				if g, ok := gain(s, a, b); ok {
					list += g - cost
					n++
				}
			}
			if n == 0 {
				continue
			}
			list /= float64(n)
			h.Starts++
			for _, c := range picks[k] {
				g, ok := gain(c.Symbol, a, b)
				if !ok {
					continue
				}
				g -= cost
				h.Picks++
				h.Return += g
				h.Benchmark += bench
				h.List += list
				if g > bench {
					h.BeatBench++
				}
				if g < 0 {
					h.Lost++
				}
				lead[c.Symbol] += g - list
				count[c.Symbol]++
				r := recs[c.Symbol]
				if r == nil {
					r = &SymbolRecord{Symbol: c.Symbol}
					recs[c.Symbol] = r
				}
				r.Months++
				r.Return += g
				r.Benchmark += bench
				if g > bench {
					r.Beat++
				}
			}
		}
		if h.Picks > 0 {
			n := float64(h.Picks)
			h.Return, h.Benchmark, h.List, h.BeatBench, h.Lost = h.Return/n, h.Benchmark/n, h.List/n, h.BeatBench/n, h.Lost/n
			h.Separate = max(1, (last-signals[0]-1)/days)
			total := 0.0
			for s, x := range lead {
				total += x
				if h.Best == "" || x > lead[h.Best] || x == lead[h.Best] && s < h.Best {
					h.Best = s
				}
			}
			if rest := h.Picks - count[h.Best]; rest > 0 {
				h.EdgeWithoutBest = (total - lead[h.Best]) / float64(rest)
			}
		}
		ev.Horizons = append(ev.Horizons, h)
		if days == holdDays {
			for _, r := range recs {
				r.Return /= float64(r.Months)
				r.Benchmark /= float64(r.Months)
				ev.Symbols = append(ev.Symbols, *r)
			}
			slices.SortFunc(ev.Symbols, func(a, b SymbolRecord) int { return b.Months - a.Months })
		}
	}
	return ev
}

// Check states.
const (
	For     = "for"
	Neutral = "neutral"
	Against = "against"
	Unknown = "unknown"
)

// Check is one reason for or against a stock.
type Check struct {
	Name   string `json:"name"` // ranking | method | record | news
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// Recommendation is one top-ranked stock with its verdict.
type Recommendation struct {
	Symbol string  `json:"symbol"`
	Rank   int     `json:"rank"`
	Close  float64 `json:"close"`
	// Action is "buy" or "watch" (ranked high, but something is missing or
	// speaks against it).
	Action string        `json:"action"`
	Checks []Check       `json:"checks"`
	Record *SymbolRecord `json:"record,omitempty"`
	News   *NewsScore    `json:"news,omitempty"`
}

// Recommendations is the list shown on the dashboard.
type Recommendations struct {
	AsOf   string           `json:"as_of"`
	Stale  bool             `json:"stale"` // the ranking is too old to recommend anything
	Method Check            `json:"method"`
	Items  []Recommendation `json:"items"`
	// Owned are top stocks left out because Jason already holds them.
	Owned    []string `json:"owned"`
	Horizon  *Horizon `json:"horizon,omitempty"`
	Track    Track    `json:"track"`
	Calls    []Call   `json:"calls"` // newest first
	NoAuto   bool     `json:"no_auto_refresh"`
	TestedAt string   `json:"tested_at,omitempty"`
}

func spct(x float64) string { return fmt.Sprintf("%+.1f%%", x*100) }

// methodCheck judges whether the ranking picked better stocks than the
// benchmark and than the list itself. Beating the list matters most: every
// stock on it is a survivor, so the list is the fair yardstick.
func methodCheck(ev *Evidence, cfg Config, now time.Time) Check {
	c := Check{Name: "method", State: Unknown}
	if ev == nil {
		c.Detail = "The ranking has not been tested on past prices yet."
		return c
	}
	if !ev.matches(cfg) {
		c.Detail = "The past-price test used other settings than this ranking."
		return c
	}
	if now.Sub(ev.GeneratedAt) > evidenceMaxAge+rankingMaxAge {
		c.Detail = "The past-price test is too old. Refresh the ranking to run it again."
		return c
	}
	h := ev.horizon()
	if h == nil || h.Starts < minStarts || h.Picks == 0 {
		c.Detail = "There is too little price history to judge the ranking."
		return c
	}
	c.Detail = fmt.Sprintf("Over %d months, past picks averaged %s. %s made %s and the average stock on the list %s.",
		h.Months, spct(h.Return), cfg.Benchmark, spct(h.Benchmark), spct(h.List))
	switch {
	case h.Return <= h.Benchmark:
		c.State = Against
		c.Detail += " That is no better than " + cfg.Benchmark + "."
	case h.Return <= h.List:
		c.State = Against
		c.Detail += " That is no better than picking from the list at random."
	case h.EdgeWithoutBest <= 0:
		c.State = Against
		c.Detail += " Without " + h.Best + " there was no lead over the list."
	default:
		c.State = For
	}
	return c
}

func recordCheck(r *SymbolRecord, benchmark string) Check {
	c := Check{Name: "record", State: Unknown}
	switch {
	case r == nil:
		c.Detail = "Never in the top list during the test, so it has no record of its own."
		return c
	case r.Months < minOwnMonths:
		c.Detail = fmt.Sprintf("In the top list only %d month(s) during the test: too few to judge.", r.Months)
		return c
	case r.Return > r.Benchmark:
		c.State = For
	default:
		c.State = Against
	}
	c.Detail = fmt.Sprintf("In the top list %d months during the test. The 6 months after averaged %s, %s made %s; it was ahead after %d of %d.",
		r.Months, spct(r.Return), benchmark, spct(r.Benchmark), r.Beat, r.Months)
	return c
}

func newsCheck(n *NewsScore, days int) Check {
	c := Check{Name: "news", State: Unknown}
	switch {
	case n == nil:
		c.Detail = "The news was not read for this stock."
	case n.Error != "":
		c.Detail = "The local AI could not read the news: " + n.Error
	case len(n.Headlines) == 0:
		c.Detail = fmt.Sprintf("No headlines in the last %d days.", days)
	case n.RedFlag || n.Score <= -newsCut:
		c.State, c.Detail = Against, n.Summary
	case n.Score >= newsCut:
		c.State, c.Detail = For, n.Summary
	default:
		c.State, c.Detail = Neutral, n.Summary
	}
	if c.Detail == "" {
		c.Detail = "The local AI gave no summary."
	}
	return c
}

// Recommend judges the top of the ranking. A stock is a "buy" only when the
// ranking passed its past-price test, the stock's own record does not speak
// against it, and its news was read and is not bad. A missing test or missing
// news means "watch", so a failed test or a silent AI never produces a buy.
// A stock with too short a record of its own can still be a buy: the test of
// the whole ranking is the evidence, one stock's record is only a warning.
func Recommend(r *Ranking, ev *Evidence, now time.Time) *Recommendations {
	if r == nil {
		return nil
	}
	out := &Recommendations{AsOf: r.AsOf, Stale: now.Sub(r.GeneratedAt) > rankingMaxAge,
		Method: methodCheck(ev, r.Config, now), Items: []Recommendation{}, Owned: []string{}, Calls: []Call{}}
	usable := ev != nil && ev.matches(r.Config)
	if usable {
		out.Horizon, out.TestedAt = ev.horizon(), ev.GeneratedAt.Format(time.RFC3339)
	}
	for _, c := range r.Top {
		if slices.Contains(r.Config.Holdings, c.Symbol) {
			out.Owned = append(out.Owned, c.Symbol)
			continue
		}
		x := Recommendation{Symbol: c.Symbol, Rank: c.Rank, Close: c.Factors.Close, Action: "watch", News: c.News}
		if usable {
			x.Record = ev.symbol(c.Symbol)
		}
		record := Check{Name: "record", State: Unknown, Detail: "Not tested on past prices yet."}
		if usable {
			record = recordCheck(x.Record, r.Config.Benchmark)
		}
		news := newsCheck(c.News, r.Config.NewsDays)
		x.Checks = []Check{
			{Name: "ranking", State: For, Detail: fmt.Sprintf("Ranks #%d of %d on price: %s over the past year, %s from its 200-day average.",
				c.Rank, r.Eligible, spct(c.Factors.Momentum), spct(c.Factors.Trend))},
			record, news,
		}
		if !out.Stale && out.Method.State == For && record.State != Against && (news.State == For || news.State == Neutral) {
			x.Action = "buy"
		}
		out.Items = append(out.Items, x)
	}
	// Buys first; the ranking order stays within each group.
	slices.SortStableFunc(out.Items, func(a, b Recommendation) int {
		if a.Action == b.Action {
			return 0
		}
		if a.Action == "buy" {
			return -1
		}
		return 1
	})
	return out
}

// Call is one buy recommendation followed forward for 6 months from the
// first close after it was made. It is the only test that includes the news.
type Call struct {
	Symbol     string    `json:"symbol"`
	Benchmark  string    `json:"benchmark"`
	SignalDate string    `json:"signal_date"`
	MadeAt     time.Time `json:"made_at"`
	TradeDate  string    `json:"trade_date,omitempty"`
	LastDate   string    `json:"last_date,omitempty"`
	Days       int       `json:"days"` // trading days followed so far
	Return     float64   `json:"return"`
	BenchRet   float64   `json:"benchmark_return"`
	Done       bool      `json:"done"`
	CostBps    float64   `json:"cost_bps"`
}

// Track sums up the calls that have at least one day behind them.
type Track struct {
	Calls     int     `json:"calls"`
	Followed  int     `json:"followed"`
	Finished  int     `json:"finished"`
	Return    float64 `json:"return"`
	Benchmark float64 `json:"benchmark"`
	Beat      int     `json:"beat"`
}

func trackOf(calls []Call) Track {
	t := Track{Calls: len(calls)}
	for _, c := range calls {
		if c.Days == 0 {
			continue
		}
		t.Followed++
		t.Return += c.Return
		t.Benchmark += c.BenchRet
		if c.Return > c.BenchRet {
			t.Beat++
		}
		if c.Done {
			t.Finished++
		}
	}
	if t.Followed > 0 {
		t.Return /= float64(t.Followed)
		t.Benchmark /= float64(t.Followed)
	}
	return t
}

// follow values the open calls on the panel. A call without prices in it
// keeps its last result.
func follow(calls []Call, p *Panel) []Call {
	out := slices.Clone(calls)
	last := len(p.Dates) - 1
	for k := range out {
		c := &out[k]
		row, bench := p.Closes[c.Symbol], p.Closes[c.Benchmark]
		if c.Done || row == nil || bench == nil {
			continue
		}
		start := -1
		for i, d := range p.Dates {
			date := market.ExchangeDate(d)
			if c.TradeDate != "" && date == c.TradeDate || c.TradeDate == "" && tradableAfter(date, c.MadeAt) && !math.IsNaN(row[i]) && !math.IsNaN(bench[i]) {
				start = i
				break
			}
		}
		if start < 0 || math.IsNaN(row[start]) || math.IsNaN(bench[start]) {
			continue
		}
		end := min(start+holdDays, last)
		now, b := lastClose(row, end, end-start+1), lastClose(bench, end, end-start+1)
		c.TradeDate, c.LastDate = market.ExchangeDate(p.Dates[start]), market.ExchangeDate(p.Dates[end])
		c.Days = end - start
		c.Return, c.BenchRet = now/row[start]-1-2*c.CostBps/10_000, b/bench[start]-1
		c.Done = c.Days >= holdDays
	}
	return out
}

// record adds a call for every buy that is not being followed already.
func record(calls []Call, rec *Recommendations, r *Ranking, now time.Time) []Call {
	if rec == nil {
		return calls
	}
	calls = slices.Clone(calls)
	for _, x := range rec.Items {
		if x.Action != "buy" || slices.ContainsFunc(calls, func(c Call) bool { return c.Symbol == x.Symbol && !c.Done }) {
			continue
		}
		calls = append(calls, Call{Symbol: x.Symbol, Benchmark: r.Config.Benchmark, SignalDate: r.AsOf, MadeAt: now.UTC(), CostBps: r.Config.CostBps})
	}
	return calls
}

func (s *Service) recommendations() *Recommendations {
	var ev *Evidence
	if s.backtest != nil {
		ev = s.backtest.Evidence
	}
	rec := Recommend(s.ranking, ev, s.now())
	if rec == nil {
		return nil
	}
	rec.NoAuto = s.cfg.NoAutoRefresh
	rec.Track = trackOf(s.calls)
	for i := len(s.calls) - 1; i >= 0; i-- {
		rec.Calls = append(rec.Calls, s.calls[i])
	}
	return rec
}

// evidenceDue reports whether the past-price test must run again for cfg.
func (s *Service) evidenceDue(cfg Config) (bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.backtest == nil || s.backtest.Evidence == nil {
		return true, evidenceYears
	}
	ev := s.backtest.Evidence
	// A shorter test run by hand is too short to judge the ranking.
	return !ev.matches(cfg) || ev.Years < evidenceYears || s.now().Sub(ev.GeneratedAt) > evidenceMaxAge, max(ev.Years, evidenceYears)
}
