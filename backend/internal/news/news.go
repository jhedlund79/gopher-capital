// Package news keeps a cached, rate-limit friendly view of recent headlines
// per watched symbol (Alpaca News API, read-only), flags earnings and major
// news, and turns those flags into risk-engine gates.
//
// Alpaca offers no earnings calendar (checked 2026-12-20: its corporate
// actions API covers splits, dividends and mergers only). Earnings are
// therefore detected from headlines ("reports Q3 results", "earnings
// preview", "to report after the bell"). This is a heuristic and is
// labelled as such everywhere it is shown.
package news

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
)

// Article is one cached headline.
type Article = market.NewsArticle

// Config holds the toggle and thresholds (dashboard Settings).
type Config struct {
	Enabled bool `json:"enabled"`
	// SkipEarningsDay blocks new entries in a symbol on its earnings day.
	SkipEarningsDay bool `json:"skip_earnings_day"`
	// RefreshMinutes is the minimum gap between fetches per symbol.
	RefreshMinutes int `json:"refresh_minutes"`
	// LookbackHours is how far back headlines are fetched and shown.
	LookbackHours int `json:"lookback_hours"`
	// MajorNewsCount headlines within 24 hours flags major news.
	MajorNewsCount int `json:"major_news_count"`
	// AIHeadlines is how many recent headline titles go to the local AI
	// analyzer prompt (0 = none).
	AIHeadlines int `json:"ai_headlines"`
}

// DefaultConfig: on, skip earnings day, 15 min refresh, 72 h lookback.
func DefaultConfig() Config {
	return Config{Enabled: true, SkipEarningsDay: true, RefreshMinutes: 15, LookbackHours: 72, MajorNewsCount: 5, AIHeadlines: 5}
}

// Validate checks the thresholds.
func (c Config) Validate() error {
	var errs []error
	if c.RefreshMinutes < 5 || c.RefreshMinutes > 240 {
		errs = append(errs, errors.New("news: refresh interval must be 5-240 minutes"))
	}
	if c.LookbackHours < 12 || c.LookbackHours > 168 {
		errs = append(errs, errors.New("news: lookback must be 12-168 hours"))
	}
	if c.MajorNewsCount < 2 || c.MajorNewsCount > 50 {
		errs = append(errs, errors.New("news: major-news count must be 2-50"))
	}
	if c.AIHeadlines < 0 || c.AIHeadlines > 10 {
		errs = append(errs, errors.New("news: AI headlines must be 0-10"))
	}
	return errors.Join(errs...)
}

// Flags summarize a symbol's recent news.
type Flags struct {
	EarningsToday bool       `json:"earnings_today"`
	EarningsSoon  bool       `json:"earnings_soon"`
	MajorNews     bool       `json:"major_news"`
	Count24h      int        `json:"count_24h"`
	Reasons       []string   `json:"reasons"`
	LatestAt      *time.Time `json:"latest_at,omitempty"`
}

var (
	reEarnings = regexp.MustCompile(`\bearnings\b|\bquarterly results\b|\b(q[1-4]|first[- ]quarter|second[- ]quarter|third[- ]quarter|fourth[- ]quarter|full[- ]year|fiscal|quarterly)\b.{0,20}\b(results|earnings|eps|revenue|sales|profit)\b|\beps\b`)
	reReported = regexp.MustCompile(`\b(reports?|reported|posts?|posted|beats?|misses|missed|tops|topped|surpass(es|ed)?|tops estimates|results|eps of|earnings call|transcript|guidance|shares (rise|fall|jump|drop|slide|surge|sink))\b`)
	reUpcoming = regexp.MustCompile(`\b(preview|ahead of|to report|scheduled to|expected to report|will report|set to report|what to expect|earnings (date|today|tomorrow|this week|next week|on (monday|tuesday|wednesday|thursday|friday))|reports? (today|tomorrow))\b`)
	reToday    = regexp.MustCompile(`\b(today|tonight|this morning|after the bell|before the bell|after the close|before the open|premarket|pre-market|after-hours|after hours)\b`)
	reTomorrow = regexp.MustCompile(`\btomorrow\b`)
	reMajor    = regexp.MustCompile(`\b(fda|acquires?|acquisition|merger|to buy|buyout|takeover|bankruptcy|chapter 11|sec (probe|investigation|charges)|investigation|lawsuit|recall|halted|trading halt|guidance cut|cuts guidance|lowers guidance|raises guidance|downgraded?|upgraded?|ceo (resigns|steps down|departs|exits|to step down)|stock offering|secondary offering|layoffs|delist(ed|ing)?|short report|fraud)\b`)
)

// previousCloseET is 16:00 New York time on the weekday before now's date.
func previousCloseET(now time.Time) time.Time {
	t := now.In(market.Exchange)
	d := time.Date(t.Year(), t.Month(), t.Day(), 16, 0, 0, 0, market.Exchange).AddDate(0, 0, -1)
	for d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
		d = d.AddDate(0, 0, -1)
	}
	return d
}

func quote(h string) string {
	if r := []rune(h); len(r) > 90 {
		h = string(r[:90]) + "…"
	}
	return "“" + h + "”"
}

// Detect derives flags from articles (any order) at now. Earnings detection
// is a headline heuristic: Alpaca has no earnings calendar.
func Detect(c Config, articles []Article, now time.Time) Flags {
	f := Flags{Reasons: []string{}}
	today := market.ExchangeDate(now)
	since := previousCloseET(now) // after-hours reports move the stock today
	prevDay := market.ExchangeDate(since)
	var major []string
	for _, a := range articles {
		if a.CreatedAt.After(now) {
			continue
		}
		if f.LatestAt == nil || a.CreatedAt.After(*f.LatestAt) {
			t := a.CreatedAt
			f.LatestAt = &t
		}
		h := strings.ToLower(a.Headline)
		recent := now.Sub(a.CreatedAt) <= 24*time.Hour
		if recent {
			f.Count24h++
			if reMajor.MatchString(h) {
				major = append(major, a.Headline)
			}
		}
		if !reEarnings.MatchString(h) {
			continue
		}
		day := market.ExchangeDate(a.CreatedAt)
		upcoming := reUpcoming.MatchString(h)
		switch {
		case upcoming && day == today && reToday.MatchString(h),
			upcoming && day == prevDay && reTomorrow.MatchString(h):
			if !f.EarningsToday {
				f.Reasons = append(f.Reasons, "earnings expected today: "+quote(a.Headline))
			}
			f.EarningsToday = true
		case !upcoming && reReported.MatchString(h) && !a.CreatedAt.Before(since):
			if !f.EarningsToday {
				f.Reasons = append(f.Reasons, "earnings released since the last close: "+quote(a.Headline))
			}
			f.EarningsToday = true
		case upcoming:
			if !f.EarningsSoon {
				f.Reasons = append(f.Reasons, "earnings coming up: "+quote(a.Headline))
			}
			f.EarningsSoon = true
		}
	}
	if len(major) > 0 {
		f.MajorNews = true
		f.Reasons = append(f.Reasons, "major news: "+quote(major[0]))
	}
	if c.MajorNewsCount > 0 && f.Count24h >= c.MajorNewsCount {
		f.MajorNews = true
		f.Reasons = append(f.Reasons, fmt.Sprintf("%d headlines in the last 24 hours", f.Count24h))
	}
	if f.EarningsToday {
		f.EarningsSoon = false
	}
	return f
}

// Gates turns flags into risk-engine gates. fetched is false when the
// symbol's news has not been fetched yet (shown, never blocking).
func Gates(c Config, f Flags, fetched bool) []risk.Gate {
	if !c.Enabled {
		return nil
	}
	info := func(name string, passed bool, detail string) risk.Gate {
		return risk.Gate{Check: risk.Check{Name: name, Passed: passed, Blocking: false, Detail: detail}}
	}
	if !fetched {
		return []risk.Gate{info("earnings_day", false, "news not fetched yet: earnings filter could not check this symbol (informational)")}
	}
	var out []risk.Gate
	switch {
	case f.EarningsToday && c.SkipEarningsDay:
		out = append(out, risk.Gate{Check: risk.Check{Name: "earnings_day", Passed: false, Blocking: true,
			Detail: firstReason(f, "earnings") + " (headline-based; skip earnings day is on)"}})
	case f.EarningsToday:
		out = append(out, info("earnings_day", false, firstReason(f, "earnings")+" (headline-based; skip earnings day is off)"))
	case f.EarningsSoon:
		out = append(out, info("earnings_day", true, firstReason(f, "earnings")+" (not today; informational)"))
	default:
		out = append(out, info("earnings_day", true, "no earnings headlines for today (headline-based)"))
	}
	if f.MajorNews {
		out = append(out, info("major_news", false, firstReason(f, "major")+"; "+strings.Join(otherReasons(f), "; ")))
	}
	return out
}

func firstReason(f Flags, prefix string) string {
	for _, r := range f.Reasons {
		if strings.HasPrefix(r, prefix) {
			return r
		}
	}
	for _, r := range f.Reasons {
		if strings.Contains(r, prefix) {
			return r
		}
	}
	return prefix
}

func otherReasons(f Flags) []string {
	var out []string
	for _, r := range f.Reasons {
		if strings.HasSuffix(r, "in the last 24 hours") {
			out = append(out, r)
		}
	}
	if out == nil {
		out = []string{fmt.Sprintf("%d headlines in 24h", f.Count24h)}
	}
	return out
}

// Sanitize makes a headline safe to show to the local model: printable
// characters only, single spaces, at most 200 characters.
func Sanitize(h string) string {
	h = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '`' {
			return ' '
		}
		return r
	}, h)
	h = strings.Join(strings.Fields(h), " ")
	if r := []rune(h); len(r) > 200 {
		h = string(r[:200]) + "…"
	}
	return h
}

// Fetch is the last news fetch for a symbol.
type Fetch struct {
	Symbol    string    `json:"symbol"`
	FetchedAt time.Time `json:"fetched_at"`
	OK        bool      `json:"ok"`
	Error     string    `json:"error,omitempty"`
}

// Store caches articles and fetch times.
type Store interface {
	SaveNews(ctx context.Context, articles []Article, now time.Time) error
	NewsFor(ctx context.Context, symbol string, since time.Time, limit int) ([]Article, error)
	RecordNewsFetch(ctx context.Context, symbols []string, now time.Time, errMsg string) error
	NewsFetches(ctx context.Context) (map[string]Fetch, error)
}

// Provider is the read-only news source (nil when Alpaca is not configured).
type Provider interface {
	News(ctx context.Context, symbols []string, since time.Time, limit int) ([]market.NewsArticle, error)
}

// Service is the news cache and filter.
type Service struct {
	p     Provider
	store Store
	now   func() time.Time
	log   *slog.Logger

	mu  sync.RWMutex
	cfg Config

	refreshMu sync.Mutex
}

// New builds a Service. p may be nil (no news source).
func New(p Provider, store Store, cfg Config, now func() time.Time, log *slog.Logger) *Service {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{p: p, store: store, cfg: cfg, now: now, log: log}
}

// Config returns the current configuration.
func (s *Service) Config() Config { s.mu.RLock(); defer s.mu.RUnlock(); return s.cfg }

// SetConfig replaces the configuration.
func (s *Service) SetConfig(c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg = c
	s.mu.Unlock()
	return nil
}

// Available reports whether a news source is configured.
func (s *Service) Available() bool { return s.p != nil }

// RefreshReport describes one refresh.
type RefreshReport struct {
	Requested []string `json:"requested"`
	Fetched   int      `json:"fetched"`
	Errors    []string `json:"errors"`
}

// batchSize symbols share one request (Alpaca accepts a comma list).
const batchSize = 10

// Refresh fetches headlines for symbols whose cache is older than the
// refresh interval (all of them when force is set). Errors are recorded
// per symbol and never stop trading.
func (s *Service) Refresh(ctx context.Context, symbols []string, force bool) RefreshReport {
	rep := RefreshReport{Requested: []string{}, Errors: []string{}}
	c := s.Config()
	if s.p == nil || !c.Enabled {
		return rep
	}
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	now := s.now()
	last, err := s.store.NewsFetches(ctx)
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
		return rep
	}
	var due []string
	for _, sym := range symbols {
		f, ok := last[sym]
		if force || !ok || now.Sub(f.FetchedAt) >= time.Duration(c.RefreshMinutes)*time.Minute {
			due = append(due, sym)
		}
	}
	since := now.Add(-time.Duration(c.LookbackHours) * time.Hour)
	for b := range slices.Chunk(due, batchSize) {
		rep.Requested = append(rep.Requested, b...)
		arts, err := s.p.News(ctx, b, since, 100)
		msg := ""
		if err != nil {
			msg = err.Error()
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s: %s", strings.Join(b, ","), msg))
			s.log.Warn("news fetch failed", "symbols", b, "err", err)
		} else if err := s.store.SaveNews(ctx, arts, now); err != nil {
			msg = err.Error()
			rep.Errors = append(rep.Errors, msg)
		} else {
			rep.Fetched += len(arts)
		}
		if err := s.store.RecordNewsFetch(ctx, b, now, msg); err != nil {
			rep.Errors = append(rep.Errors, err.Error())
		}
	}
	return rep
}

// SymbolNews is a symbol's cached headlines and flags.
type SymbolNews struct {
	Symbol    string     `json:"symbol"`
	Flags     Flags      `json:"flags"`
	Articles  []Article  `json:"articles"`
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// Symbol returns up to limit cached headlines and the flags for sym.
func (s *Service) Symbol(ctx context.Context, sym string, limit int) (SymbolNews, error) {
	out, err := s.Symbols(ctx, []string{sym}, limit)
	if err != nil {
		return SymbolNews{}, err
	}
	return out[0], nil
}

// Symbols returns news for each symbol (flags computed from the full
// lookback; at most limit articles listed per symbol).
func (s *Service) Symbols(ctx context.Context, symbols []string, limit int) ([]SymbolNews, error) {
	c := s.Config()
	now := s.now()
	fetches, err := s.store.NewsFetches(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SymbolNews, 0, len(symbols))
	for _, sym := range symbols {
		arts, err := s.store.NewsFor(ctx, sym, now.Add(-time.Duration(c.LookbackHours)*time.Hour), 200)
		if err != nil {
			return nil, err
		}
		sn := SymbolNews{Symbol: sym, Flags: Detect(c, arts, now)}
		if f, ok := fetches[sym]; ok {
			t := f.FetchedAt
			sn.FetchedAt, sn.Error = &t, f.Error
		}
		if len(arts) > limit {
			arts = arts[:limit]
		}
		sn.Articles = arts
		out = append(out, sn)
	}
	return out, nil
}

// Gates returns the news gates for an entry in sym at now (nil when off).
// Store errors are reported as an informational gate: news is context, and
// its outage never blocks or allows trades on its own.
func (s *Service) Gates(ctx context.Context, sym string, now time.Time) []risk.Gate {
	c := s.Config()
	if !c.Enabled {
		return nil
	}
	arts, err := s.store.NewsFor(ctx, sym, now.Add(-time.Duration(c.LookbackHours)*time.Hour), 200)
	if err != nil {
		return []risk.Gate{{Check: risk.Check{Name: "earnings_day", Detail: "news cache unavailable: " + err.Error()}}}
	}
	fetches, err := s.store.NewsFetches(ctx)
	f, fetched := fetches[sym]
	// A failed latest fetch still uses whatever was cached before it.
	fetched = err == nil && fetched && (f.OK || len(arts) > 0)
	return Gates(c, Detect(c, arts, now), fetched)
}

// Headlines returns up to n sanitized recent headline titles for the AI
// prompt (newest first). Only titles and times: no URLs, no credentials.
func (s *Service) Headlines(ctx context.Context, sym string, now time.Time) ([]string, Flags) {
	c := s.Config()
	if !c.Enabled || c.AIHeadlines == 0 {
		return nil, Flags{}
	}
	arts, err := s.store.NewsFor(ctx, sym, now.Add(-time.Duration(c.LookbackHours)*time.Hour), 200)
	if err != nil {
		return nil, Flags{}
	}
	flags := Detect(c, arts, now)
	var out []string
	for _, a := range arts {
		if len(out) == c.AIHeadlines {
			break
		}
		if a.CreatedAt.After(now) {
			continue
		}
		out = append(out, fmt.Sprintf("%s ET: %s", a.CreatedAt.In(market.Exchange).Format("Jan 2 15:04"), Sanitize(a.Headline)))
	}
	return out, flags
}
