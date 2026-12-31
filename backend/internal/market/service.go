package market

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
	_ "time/tzdata" // exchange time zone must be available on every platform
)

// Exchange is the exchange time zone for US equities.
var Exchange = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return loc
}()

// ExchangeDate returns t's date (YYYY-MM-DD) in exchange local time.
func ExchangeDate(t time.Time) string { return t.In(Exchange).Format(time.DateOnly) }

// Store persists market data. Implemented by internal/storage.
type Store interface {
	UpsertAsset(ctx context.Context, a Asset) error
	EnsureSymbol(ctx context.Context, symbol string) error
	SaveBars(ctx context.Context, bars []Bar, fetchedAt time.Time) error
	Bars(ctx context.Context, symbol string, tf Timeframe, feed Feed, from, to time.Time) ([]Bar, error)
	LatestBarStart(ctx context.Context, symbol string, tf Timeframe, feed Feed) (time.Time, bool, error)
	SaveQuote(ctx context.Context, q Quote, fetchedAt time.Time) error
	LatestQuote(ctx context.Context, symbol string, feed Feed) (Quote, bool, error)
	ReplaceSessions(ctx context.Context, fromDate, toDate string, sessions []Session, fetchedAt time.Time) error
	LoadCalendar(ctx context.Context, fromDate, toDate string) (*Calendar, error)
}

// ServiceConfig configures a Service.
type ServiceConfig struct {
	// Feed is the live feed used for polling, quotes and the simulation.
	Feed Feed
	// HistoryFeed is the feed used for history downloads and backtests.
	// Default: Feed. SIP history is allowed on Alpaca's free plan except for
	// the latest 15 minutes; see BackfillHistory.
	HistoryFeed Feed
	Validation  ValidationConfig
	// QuoteMaxAge marks quotes older than this as stale. Default 60s.
	QuoteMaxAge time.Duration
	Now         func() time.Time
	Logger      *slog.Logger
}

// Service syncs market data from a Provider into a Store and answers
// questions from the stored copy.
type Service struct {
	p   Provider
	s   Store
	cfg ServiceConfig

	mu          sync.RWMutex
	wholeShares map[string]bool // stocks the broker does not sell in fractions
}

// NewService builds a Service.
func NewService(p Provider, s Store, cfg ServiceConfig) *Service {
	if cfg.Feed == "" {
		cfg.Feed = FeedIEX
	}
	if cfg.HistoryFeed == "" {
		cfg.HistoryFeed = cfg.Feed
	}
	if cfg.QuoteMaxAge == 0 {
		cfg.QuoteMaxAge = time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Service{p: p, s: s, cfg: cfg}
}

// Feed returns the configured feed.
func (s *Service) Feed() Feed { return s.cfg.Feed }

// HistoryFeed returns the feed used for history downloads and backtests.
func (s *Service) HistoryFeed() Feed { return s.cfg.HistoryFeed }

// Limitations describes known data-quality limitations of the live feed, for
// the dashboard and reports.
func (s *Service) Limitations() []string { return FeedLimitations(s.cfg.Feed) }

// FeedLimitations describes the data-quality limitations of a live feed.
func FeedLimitations(f Feed) []string {
	if f == FeedIEX {
		return []string{
			"IEX feed: prices and volume come from the IEX exchange only (a small share of total US volume), not the consolidated tape.",
			"Bars are missing for intervals with no IEX trades; volume and relative-volume figures understate the whole market.",
			"Quotes are IEX top-of-book, which can be wider than the national best bid/offer.",
		}
	}
	return []string{
		"SIP feed: prices, volume and quotes come from the consolidated tape (all US exchanges). Real-time SIP needs Alpaca's paid Algo Trader Plus plan.",
	}
}

// HistoryNote describes the history feed, for the dashboard.
func (s *Service) HistoryNote() string {
	if s.cfg.HistoryFeed == FeedSIP {
		return "History downloads and backtests use the SIP feed (all US exchanges). Alpaca's free plan allows SIP history older than 15 minutes; if it refuses, downloads fall back to IEX and say so."
	}
	return "History downloads and backtests use the IEX feed (IEX exchange only). Set ALPACA_HISTORY_FEED=sip in .env for consolidated history."
}

// SyncCalendar fetches sessions for [from, to] and replaces the stored range.
func (s *Service) SyncCalendar(ctx context.Context, from, to time.Time) (int, error) {
	sessions, err := s.p.Calendar(ctx, from, to)
	if err != nil {
		return 0, fmt.Errorf("fetch calendar: %w", err)
	}
	if err := s.s.ReplaceSessions(ctx, ExchangeDate(from), ExchangeDate(to), sessions, s.cfg.Now()); err != nil {
		return 0, err
	}
	return len(sessions), nil
}

// Calendar returns the stored calendar around now, fetching it first if
// today is not covered. Window: 14 days back, 30 days forward.
func (s *Service) Calendar(ctx context.Context) (*Calendar, error) {
	now := s.cfg.Now()
	from, to := now.AddDate(0, 0, -14), now.AddDate(0, 0, 30)
	cal, err := s.s.LoadCalendar(ctx, ExchangeDate(from), ExchangeDate(to))
	if err != nil {
		return nil, err
	}
	if cal.Covers(ExchangeDate(now)) && cal.Covers(ExchangeDate(now.AddDate(0, 0, 7))) {
		return cal, nil
	}
	if _, err := s.SyncCalendar(ctx, from, to); err != nil {
		return nil, err
	}
	return s.s.LoadCalendar(ctx, ExchangeDate(from), ExchangeDate(to))
}

// CachedCalendar returns whatever calendar is stored without calling the provider.
func (s *Service) CachedCalendar(ctx context.Context) (*Calendar, error) {
	now := s.cfg.Now()
	return s.s.LoadCalendar(ctx, ExchangeDate(now.AddDate(0, 0, -14)), ExchangeDate(now.AddDate(0, 0, 30)))
}

// SymbolResult reports a per-symbol sync outcome.
type SymbolResult struct {
	Symbol  string  `json:"symbol"`
	Fetched int     `json:"fetched"`
	Stored  int     `json:"stored"`
	Skipped int     `json:"skipped_incomplete"`
	Invalid []Issue `json:"invalid,omitempty"`
	Error   string  `json:"error,omitempty"`
	// refused marks an ErrNotPermitted failure (subscription limit).
	refused bool
}

// SyncSymbols fetches asset reference data for each symbol.
func (s *Service) SyncSymbols(ctx context.Context, symbols []string) []SymbolResult {
	out := make([]SymbolResult, 0, len(symbols))
	for _, sym := range symbols {
		r := SymbolResult{Symbol: sym}
		a, err := s.p.Asset(ctx, sym)
		if err == nil {
			s.noteFractions(sym, a)
			err = s.s.UpsertAsset(ctx, a)
		}
		if err != nil {
			r.Error = err.Error()
		} else {
			r.Stored = 1
			if !a.Tradable || a.Status != "active" {
				r.Invalid = append(r.Invalid, Issue{Severity: SeverityWarning, Code: "not_tradable", Symbol: sym, Message: "asset is not active and tradable"})
			}
		}
		out = append(out, r)
	}
	return out
}

func (s *Service) noteFractions(symbol string, a Asset) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !a.NotFractionable {
		delete(s.wholeShares, symbol)
		return
	}
	if s.wholeShares == nil {
		s.wholeShares = map[string]bool{}
	}
	s.wholeShares[symbol] = true
}

// WholeSharesOnly reports whether the broker refuses fractions of symbol, as
// of the last SyncSymbols. An unknown symbol counts as fractionable.
func (s *Service) WholeSharesOnly(symbol string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.wholeShares[symbol]
}

// SyncBars fetches bars newer than what is stored (or the last lookback
// period for a new symbol) and stores only complete, valid bars. Bars still
// forming are skipped and picked up on the next sync.
func (s *Service) SyncBars(ctx context.Context, symbols []string, tf Timeframe, lookback time.Duration) []SymbolResult {
	out := make([]SymbolResult, 0, len(symbols))
	d, err := tf.Duration()
	if err != nil {
		for _, sym := range symbols {
			out = append(out, SymbolResult{Symbol: sym, Error: err.Error()})
		}
		return out
	}
	now := s.cfg.Now()
	for _, sym := range symbols {
		r := SymbolResult{Symbol: sym}
		if err := s.syncBarsFor(ctx, sym, tf, d, now, lookback, &r); err != nil {
			r.Error = err.Error()
			s.cfg.Logger.Warn("bar sync failed", "symbol", sym, "err", err)
		}
		out = append(out, r)
	}
	return out
}

func (s *Service) syncBarsFor(ctx context.Context, sym string, tf Timeframe, d time.Duration, now time.Time, lookback time.Duration, r *SymbolResult) error {
	if err := s.s.EnsureSymbol(ctx, sym); err != nil {
		return err
	}
	start := now.Add(-lookback)
	latest, ok, err := s.s.LatestBarStart(ctx, sym, tf, s.cfg.Feed)
	if err != nil {
		return err
	}
	if ok && latest.Add(d).After(start) {
		start = latest.Add(d)
	}
	if !start.Before(now) {
		return nil
	}
	got, err := s.p.Bars(ctx, BarsRequest{Symbols: []string{sym}, Timeframe: tf, Start: start, End: now, Feed: s.cfg.Feed})
	if err != nil {
		return err
	}
	bars := got[sym]
	r.Fetched = len(bars)
	keep := bars[:0]
	for _, b := range bars {
		if !IsComplete(b, now) {
			r.Skipped++
			continue
		}
		if iss := ValidateBar(b); len(iss) > 0 {
			r.Invalid = append(r.Invalid, iss...)
			continue
		}
		keep = append(keep, b)
	}
	if err := s.s.SaveBars(ctx, keep, now); err != nil {
		return err
	}
	r.Stored = len(keep)
	return nil
}

// QuoteResult is a quote plus its validation outcome.
type QuoteResult struct {
	Quote  Quote   `json:"quote"`
	Issues []Issue `json:"issues,omitempty"`
	Usable bool    `json:"usable"`
}

// RefreshQuotes fetches and stores the latest quote for each symbol.
func (s *Service) RefreshQuotes(ctx context.Context, symbols []string) (map[string]QuoteResult, error) {
	qs, err := s.p.LatestQuotes(ctx, symbols, s.cfg.Feed)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	out := make(map[string]QuoteResult, len(qs))
	for sym, q := range qs {
		if err := s.s.EnsureSymbol(ctx, sym); err != nil {
			return nil, err
		}
		if err := s.s.SaveQuote(ctx, q, now); err != nil {
			return nil, err
		}
		iss := ValidateQuote(q, now, s.cfg.QuoteMaxAge)
		out[sym] = QuoteResult{Quote: q, Issues: iss, Usable: !hasErrors(iss)}
	}
	return out, nil
}

// ErrNoSession means there is no trading session to report on.
var ErrNoSession = errors.New("no trading session found for that date")

// SessionReport loads stored bars for one session and validates them. An
// empty date means the current session, or the most recent one if closed.
func (s *Service) SessionReport(ctx context.Context, symbol string, tf Timeframe, date string) (SeriesReport, []Bar, error) {
	cal, err := s.CachedCalendar(ctx)
	if err != nil {
		return SeriesReport{}, nil, err
	}
	now := s.cfg.Now()
	var sess Session
	var ok bool
	if date == "" {
		if sess, ok = cal.SessionAt(now); !ok {
			sess, ok = cal.Previous(now)
		}
	} else {
		sess, ok = cal.SessionOn(date)
	}
	if !ok {
		return SeriesReport{}, nil, ErrNoSession
	}
	bars, err := s.s.Bars(ctx, symbol, tf, s.cfg.Feed, sess.Open, sess.Close)
	if err != nil {
		return SeriesReport{}, nil, err
	}
	rep, err := ValidateSeries(symbol, tf, sess, bars, now, s.cfg.Validation)
	return rep, bars, err
}

// BackfillBars fetches and stores complete, valid bars from the live feed
// for [from, to) for each symbol. Existing bars are upserted.
func (s *Service) BackfillBars(ctx context.Context, symbols []string, tf Timeframe, from, to time.Time) []SymbolResult {
	return s.backfill(ctx, s.cfg.Feed, symbols, tf, from, to)
}

// SIPDelay is how recent SIP data the free Alpaca plan refuses; history
// requests on SIP end at least this long (plus a minute of margin) ago.
const SIPDelay = 15 * time.Minute

// HistoryReport is the outcome of BackfillHistory.
type HistoryReport struct {
	// Feed is the feed the bars were stored under.
	Feed Feed `json:"feed"`
	// Note explains a fallback, if any.
	Note    string         `json:"note,omitempty"`
	Results []SymbolResult `json:"results"`
}

// BackfillHistory fetches history for backtests from the history feed. SIP
// requests stop 16 minutes before now (the free plan's limit). If the
// subscription refuses SIP, it downloads IEX instead and says so in Note.
func (s *Service) BackfillHistory(ctx context.Context, symbols []string, tf Timeframe, from, to time.Time) HistoryReport {
	feed := s.cfg.HistoryFeed
	if feed == FeedSIP {
		if limit := s.cfg.Now().Add(-SIPDelay - time.Minute); to.After(limit) {
			to = limit
		}
	}
	res := s.backfill(ctx, feed, symbols, tf, from, to)
	if feed == FeedSIP && refused(res) {
		s.cfg.Logger.Warn("SIP history refused by the subscription; falling back to IEX")
		return HistoryReport{Feed: FeedIEX, Results: s.backfill(ctx, FeedIEX, symbols, tf, from, to),
			Note: "Alpaca refused SIP history for these keys, so IEX bars (IEX exchange only) were downloaded instead."}
	}
	return HistoryReport{Feed: feed, Results: res}
}

func refused(res []SymbolResult) bool {
	for _, r := range res {
		if r.refused {
			return true
		}
	}
	return false
}

func (s *Service) backfill(ctx context.Context, feed Feed, symbols []string, tf Timeframe, from, to time.Time) []SymbolResult {
	now := s.cfg.Now()
	if to.After(now) {
		to = now
	}
	out := make([]SymbolResult, 0, len(symbols))
	for _, sym := range symbols {
		r := SymbolResult{Symbol: sym}
		err := func() error {
			if err := s.s.EnsureSymbol(ctx, sym); err != nil {
				return err
			}
			got, err := s.p.Bars(ctx, BarsRequest{Symbols: []string{sym}, Timeframe: tf, Start: from, End: to, Feed: feed})
			if err != nil {
				return err
			}
			bars := got[sym]
			r.Fetched = len(bars)
			keep := bars[:0]
			for _, b := range bars {
				if !IsComplete(b, now) {
					r.Skipped++
					continue
				}
				if iss := ValidateBar(b); len(iss) > 0 {
					r.Invalid = append(r.Invalid, iss...)
					continue
				}
				keep = append(keep, b)
			}
			r.Stored = len(keep)
			return s.s.SaveBars(ctx, keep, now)
		}()
		if err != nil {
			r.Error = err.Error()
			r.refused = errors.Is(err, ErrNotPermitted)
		}
		out = append(out, r)
	}
	return out
}

// StoredBarsFeed returns stored bars for one feed (backtests read the
// history feed this way).
func (s *Service) StoredBarsFeed(ctx context.Context, feed Feed, symbol string, tf Timeframe, from, to time.Time) ([]Bar, error) {
	return s.s.Bars(ctx, symbol, tf, feed, from, to)
}

// StoredCalendar loads the stored calendar for [from, to] without calling
// the provider.
func (s *Service) StoredCalendar(ctx context.Context, from, to time.Time) (*Calendar, error) {
	return s.s.LoadCalendar(ctx, ExchangeDate(from), ExchangeDate(to))
}

// AdjustedDaily downloads split- and dividend-adjusted daily bars for
// long-term research. They are returned, never stored: the bars table holds
// raw prices for the simulation. Uses the history feed (SIP ends 16 minutes
// before now) and falls back to IEX if SIP is refused. Only complete bars
// are returned.
func (s *Service) AdjustedDaily(ctx context.Context, symbols []string, from, to time.Time) (map[string][]Bar, Feed, string, error) {
	return s.daily(ctx, symbols, from, to, "all", IsComplete)
}

// RawDaily is AdjustedDaily with the prices as they were traded.
func (s *Service) RawDaily(ctx context.Context, symbols []string, from, to time.Time) (map[string][]Bar, Feed, string, error) {
	return s.daily(ctx, symbols, from, to, "raw", IsComplete)
}

// AdjustedDailyClosed is AdjustedDaily with today's bar included from the
// evening on (DayClosed) instead of after midnight.
func (s *Service) AdjustedDailyClosed(ctx context.Context, symbols []string, from, to time.Time) (map[string][]Bar, Feed, string, error) {
	return s.daily(ctx, symbols, from, to, "all", DayClosed)
}

func (s *Service) daily(ctx context.Context, symbols []string, from, to time.Time, adjustment string, final func(Bar, time.Time) bool) (map[string][]Bar, Feed, string, error) {
	now := s.cfg.Now()
	if to.After(now) {
		to = now
	}
	fetch := func(feed Feed) (map[string][]Bar, error) {
		end := to
		if feed == FeedSIP {
			if limit := now.Add(-SIPDelay - time.Minute); end.After(limit) {
				end = limit
			}
		}
		out := make(map[string][]Bar, len(symbols))
		for i := 0; i < len(symbols); i += 50 {
			batch := symbols[i:min(i+50, len(symbols))]
			got, err := s.p.Bars(ctx, BarsRequest{Symbols: batch, Timeframe: "1Day", Start: from, End: end, Feed: feed, Adjustment: adjustment})
			if err != nil {
				return nil, err
			}
			for sym, bars := range got {
				for _, b := range bars {
					if final(b, now) && len(ValidateBar(b)) == 0 {
						out[sym] = append(out[sym], b)
					}
				}
			}
		}
		return out, nil
	}
	feed := s.cfg.HistoryFeed
	out, err := fetch(feed)
	if err != nil && feed == FeedSIP && errors.Is(err, ErrNotPermitted) {
		out, err = fetch(FeedIEX)
		if err == nil {
			return out, FeedIEX, "Alpaca refused SIP history for these keys, so IEX daily bars were used instead.", nil
		}
	}
	if err != nil {
		return nil, feed, "", fmt.Errorf("daily bars: %w", err)
	}
	return out, feed, "", nil
}
