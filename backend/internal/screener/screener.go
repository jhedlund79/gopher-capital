// Package screener picks the day's extra symbols to watch from market-wide
// lists (most active stocks and top gainers). It only reads market data; the
// picks widen the universe the strategy scans, and every trade still goes
// through the strategy rules and the risk engine.
package screener

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// Sources the screener can draw from.
const (
	SourceMostActive = "most_active"
	SourceGainers    = "gainers"
)

// AllSources lists the valid sources.
var AllSources = []string{SourceMostActive, SourceGainers}

// Config controls a run. Prices are plain dollars: they are filters, not
// accounting values.
type Config struct {
	Enabled  bool    `json:"enabled"`
	MaxPicks int     `json:"max_picks"`
	MinPrice float64 `json:"min_price"`
	MaxPrice float64 `json:"max_price"` // 0 = no maximum
	// MaxChangePct skips stocks that already moved more than this percent
	// (in either direction) since the previous close: those gaps are too
	// erratic for the strategy's stops. 0 = no limit.
	MaxChangePct float64  `json:"max_change_pct"`
	Sources      []string `json:"sources"`
	Exclude      []string `json:"exclude"`
}

// Defaults are sensible starting values.
func Defaults() Config {
	return Config{Enabled: true, MaxPicks: 10, MinPrice: 5, MaxPrice: 0, MaxChangePct: 40, Sources: slices.Clone(AllSources)}
}

// MaxPicksLimit caps how many symbols one run may add (data rate limits).
const MaxPicksLimit = 25

var tickerRE = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)

// Validate checks the configuration.
func (c Config) Validate() error {
	var errs []error
	if c.MaxPicks < 0 || c.MaxPicks > MaxPicksLimit {
		errs = append(errs, fmt.Errorf("max picks must be 0-%d", MaxPicksLimit))
	}
	if c.MinPrice < 0 || c.MaxPrice < 0 || c.MaxChangePct < 0 {
		errs = append(errs, errors.New("prices and change limit cannot be negative"))
	}
	if c.MaxPrice > 0 && c.MaxPrice < c.MinPrice {
		errs = append(errs, errors.New("max price must be above min price"))
	}
	if c.Enabled && len(c.Sources) == 0 {
		errs = append(errs, errors.New("choose at least one source"))
	}
	for _, s := range c.Sources {
		if !slices.Contains(AllSources, s) {
			errs = append(errs, fmt.Errorf("unknown source %q", s))
		}
	}
	if len(c.Exclude) > 200 {
		errs = append(errs, errors.New("at most 200 excluded symbols"))
	}
	for _, s := range c.Exclude {
		if !tickerRE.MatchString(s) {
			errs = append(errs, fmt.Errorf("%q is not a valid ticker", s))
		}
	}
	return errors.Join(errs...)
}

// Normalize upper-cases and de-duplicates the exclude list.
func (c *Config) Normalize() {
	var out []string
	for _, s := range c.Exclude {
		s = strings.ToUpper(strings.TrimSpace(s))
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	c.Exclude = out
}

// Pick is one chosen symbol.
type Pick struct {
	Symbol        string   `json:"symbol"`
	Rank          int      `json:"rank"`
	Score         float64  `json:"score"`
	Price         float64  `json:"price"`
	Volume        int64    `json:"volume,omitempty"`
	TradeCount    int64    `json:"trade_count,omitempty"`
	PercentChange *float64 `json:"percent_change,omitempty"`
	Reasons       []string `json:"reasons"`
}

// Rejection explains why a candidate was skipped.
type Rejection struct {
	Symbol string `json:"symbol"`
	Reason string `json:"reason"`
}

// Result is the outcome of one run.
type Result struct {
	Date       string      `json:"date"` // exchange date the picks are for
	Phase      string      `json:"phase"`
	RanAt      time.Time   `json:"ran_at"`
	DataAsOf   time.Time   `json:"data_as_of,omitzero"`
	Candidates int         `json:"candidates"`
	Picks      []Pick      `json:"picks"`
	Rejected   []Rejection `json:"rejected"`
	Errors     []string    `json:"errors,omitempty"`
	Config     Config      `json:"config"`
}

// Symbols returns the picked tickers in rank order.
func (r *Result) Symbols() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(r.Picks))
	for _, p := range r.Picks {
		out = append(out, p.Symbol)
	}
	return out
}

// Source is what the screener reads (all GET-only).
type Source interface {
	MostActives(ctx context.Context, by string, top int) ([]market.Active, time.Time, error)
	Movers(ctx context.Context, top int) (market.Movers, error)
	Asset(ctx context.Context, symbol string) (market.Asset, error)
	Bars(ctx context.Context, r market.BarsRequest) (map[string][]market.Bar, error)
}

// Screener runs screens and caches asset lookups.
type Screener struct {
	src Source

	mu     sync.Mutex
	assets map[string]cachedAsset
}

type cachedAsset struct {
	a   market.Asset
	err error
	at  time.Time
}

// New builds a screener.
func New(src Source) *Screener { return &Screener{src: src, assets: map[string]cachedAsset{}} }

// listedExchanges are the venues we accept (no OTC).
var listedExchanges = []string{"NYSE", "NASDAQ", "ARCA", "AMEX", "BATS", "NYSEARCA"}

type candidate struct {
	Pick
	activeRank, gainerRank int // 1-based, 0 = not in list
}

// Run screens the market. skip lists symbols already watched (they are not
// re-picked). The result is always returned; Errors lists partial failures.
func (s *Screener) Run(ctx context.Context, cfg Config, skip []string, phase string, now time.Time) Result {
	res := Result{Date: market.ExchangeDate(now), Phase: phase, RanAt: now.UTC(), Config: cfg, Picks: []Pick{}, Rejected: []Rejection{}}
	if cfg.MaxPicks == 0 {
		return res
	}
	cands := map[string]*candidate{}
	get := func(sym string) *candidate {
		c := cands[sym]
		if c == nil {
			c = &candidate{Pick: Pick{Symbol: sym}}
			cands[sym] = c
		}
		return c
	}
	if slices.Contains(cfg.Sources, SourceMostActive) {
		acts, asOf, err := s.src.MostActives(ctx, "volume", 50)
		if err != nil {
			res.Errors = append(res.Errors, err.Error())
		}
		res.DataAsOf = asOf
		for i, a := range acts {
			c := get(a.Symbol)
			c.activeRank, c.Volume, c.TradeCount = i+1, a.Volume, a.TradeCount
			c.Reasons = append(c.Reasons, fmt.Sprintf("#%d most active by volume (%s shares)", i+1, compact(a.Volume)))
		}
	}
	if slices.Contains(cfg.Sources, SourceGainers) {
		mv, err := s.src.Movers(ctx, 30)
		if err != nil {
			res.Errors = append(res.Errors, err.Error())
		}
		if mv.LastUpdated.After(res.DataAsOf) {
			res.DataAsOf = mv.LastUpdated
		}
		for i, m := range mv.Gainers {
			c := get(m.Symbol)
			pc := m.PercentChange
			c.gainerRank, c.Price, c.PercentChange = i+1, m.Price, &pc
			c.Reasons = append(c.Reasons, fmt.Sprintf("#%d top gainer (%+.1f%%)", i+1, m.PercentChange))
		}
	}
	res.Candidates = len(cands)
	if len(cands) == 0 {
		if len(res.Errors) == 0 {
			res.Errors = append(res.Errors, "the screener lists were empty")
		}
		return res
	}

	// Score: earlier in each list is better; appearing in both adds up.
	for _, c := range cands {
		if c.activeRank > 0 {
			c.Score += 1 - float64(c.activeRank-1)/50
		}
		if c.gainerRank > 0 {
			c.Score += 1 - float64(c.gainerRank-1)/30
		}
	}
	order := make([]*candidate, 0, len(cands))
	for _, c := range cands {
		order = append(order, c)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].Score != order[j].Score {
			return order[i].Score > order[j].Score
		}
		return order[i].Symbol < order[j].Symbol
	})

	reject := func(sym, why string) { res.Rejected = append(res.Rejected, Rejection{Symbol: sym, Reason: why}) }
	// Cheap filters first.
	var pass []*candidate
	for _, c := range order {
		switch {
		case !tickerRE.MatchString(c.Symbol):
			reject(c.Symbol, "not a common-stock ticker")
		case slices.Contains(skip, c.Symbol):
			// already on the watchlist; not an error
		case slices.Contains(cfg.Exclude, c.Symbol):
			reject(c.Symbol, "on your exclude list")
		case c.PercentChange != nil && cfg.MaxChangePct > 0 && abs(*c.PercentChange) > cfg.MaxChangePct:
			reject(c.Symbol, fmt.Sprintf("moved %+.0f%%, above the %.0f%% limit", *c.PercentChange, cfg.MaxChangePct))
		default:
			pass = append(pass, c)
		}
	}
	// Prices for candidates that the movers list did not price: the last
	// daily close.
	var unpriced []string
	for _, c := range pass {
		if c.Price == 0 {
			unpriced = append(unpriced, c.Symbol)
		}
	}
	if len(unpriced) > 0 {
		bars, err := s.src.Bars(ctx, market.BarsRequest{Symbols: unpriced, Timeframe: "1Day", Start: now.AddDate(0, 0, -7), End: now})
		if err != nil {
			res.Errors = append(res.Errors, "daily prices: "+err.Error())
		}
		for _, c := range pass {
			if b := bars[c.Symbol]; c.Price == 0 && len(b) > 0 {
				c.Price = b[len(b)-1].Close
			}
		}
	}
	for _, c := range pass {
		if len(res.Picks) >= cfg.MaxPicks {
			break
		}
		switch {
		case c.Price <= 0:
			reject(c.Symbol, "no recent price")
			continue
		case c.Price < cfg.MinPrice:
			reject(c.Symbol, fmt.Sprintf("price $%.2f is below the $%.2f minimum", c.Price, cfg.MinPrice))
			continue
		case cfg.MaxPrice > 0 && c.Price > cfg.MaxPrice:
			reject(c.Symbol, fmt.Sprintf("price $%.2f is above the $%.2f maximum", c.Price, cfg.MaxPrice))
			continue
		}
		a, err := s.asset(ctx, c.Symbol, now)
		if err != nil {
			reject(c.Symbol, "asset lookup failed: "+err.Error())
			continue
		}
		if why := unsuitable(a); why != "" {
			reject(c.Symbol, why)
			continue
		}
		c.Rank = len(res.Picks) + 1
		c.Score = float64(int(c.Score*1000)) / 1000
		res.Picks = append(res.Picks, c.Pick)
	}
	return res
}

func unsuitable(a market.Asset) string {
	switch {
	case a.Status != "" && a.Status != "active":
		return "asset is not active"
	case !a.Tradable:
		return "not tradable at Alpaca"
	case a.Class != "" && a.Class != "us_equity":
		return "not a US equity"
	case a.Exchange != "" && !slices.Contains(listedExchanges, strings.ToUpper(a.Exchange)):
		return "not on a listed exchange (" + a.Exchange + ")"
	}
	return ""
}

func (s *Screener) asset(ctx context.Context, sym string, now time.Time) (market.Asset, error) {
	s.mu.Lock()
	c, ok := s.assets[sym]
	s.mu.Unlock()
	if ok && now.Sub(c.at) < 24*time.Hour {
		return c.a, c.err
	}
	a, err := s.src.Asset(ctx, sym)
	if ctx.Err() != nil {
		return a, err // do not cache cancellations
	}
	s.mu.Lock()
	s.assets[sym] = cachedAsset{a: a, err: err, at: now}
	s.mu.Unlock()
	return a, err
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func compact(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

// Union merges symbol lists keeping first-seen order.
func Union(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		for _, s := range l {
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// Errors returned by callers that run the screener on demand.
var (
	ErrUnavailable = errors.New("the screener needs Alpaca market data (set ALPACA_API_KEY and ALPACA_SECRET_KEY in .env)")
	ErrDisabled    = errors.New("the screener is turned off in Settings")
	ErrBusy        = errors.New("the screener is already running")
)
