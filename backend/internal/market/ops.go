package market

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrNotConfigured is returned when no market-data provider is configured.
var ErrNotConfigured = errors.New("market data provider not configured (set ALPACA_API_KEY and ALPACA_SECRET_KEY)")

// ErrNotPermitted means the data subscription does not cover a request
// (for example real-time SIP on Alpaca's free plan). Providers wrap it.
var ErrNotPermitted = errors.New("data subscription does not allow this request")

// NoProvider is a Provider that always fails with ErrNotConfigured.
type NoProvider struct{}

func (NoProvider) Name() string { return "none" }
func (NoProvider) Bars(context.Context, BarsRequest) (map[string][]Bar, error) {
	return nil, ErrNotConfigured
}
func (NoProvider) LatestQuotes(context.Context, []string, Feed) (map[string]Quote, error) {
	return nil, ErrNotConfigured
}
func (NoProvider) Asset(context.Context, string) (Asset, error) { return Asset{}, ErrNotConfigured }
func (NoProvider) Calendar(context.Context, time.Time, time.Time) ([]Session, error) {
	return nil, ErrNotConfigured
}

// Configured reports whether a real provider is set.
func (s *Service) Configured() bool { _, none := s.p.(NoProvider); return !none }

// Status reports market state from the stored calendar (no provider call).
func (s *Service) Status(ctx context.Context) (Status, error) {
	cal, err := s.CachedCalendar(ctx)
	if err != nil {
		return Status{}, err
	}
	now := s.cfg.Now()
	return cal.StatusAt(now, ExchangeDate(now)), nil
}

// StoredQuote returns the newest stored quote for symbol with validation.
func (s *Service) StoredQuote(ctx context.Context, symbol string) (QuoteResult, bool, error) {
	q, ok, err := s.s.LatestQuote(ctx, symbol, s.cfg.Feed)
	if err != nil || !ok {
		return QuoteResult{}, ok, err
	}
	iss := ValidateQuote(q, s.cfg.Now(), s.cfg.QuoteMaxAge)
	return QuoteResult{Quote: q, Issues: iss, Usable: !hasErrors(iss)}, true, nil
}

// SyncRequest describes a full sync.
type SyncRequest struct {
	Symbols   []string
	Timeframe Timeframe
	Lookback  time.Duration
	// Assets also refreshes asset reference data.
	Assets bool
}

// SyncReport is the outcome of a full sync.
type SyncReport struct {
	StartedAt  time.Time              `json:"started_at"`
	FinishedAt time.Time              `json:"finished_at"`
	Calendar   string                 `json:"calendar"` // ok or error text
	Assets     []SymbolResult         `json:"assets,omitempty"`
	Bars       []SymbolResult         `json:"bars"`
	Quotes     map[string]QuoteResult `json:"quotes,omitempty"`
	QuoteError string                 `json:"quote_error,omitempty"`
	OK         bool                   `json:"ok"`
}

// Sync refreshes the calendar, optionally assets, bars and latest quotes.
func (s *Service) Sync(ctx context.Context, r SyncRequest) SyncReport {
	rep := SyncReport{StartedAt: s.cfg.Now().UTC(), Calendar: "ok", OK: true}
	if _, err := s.Calendar(ctx); err != nil {
		rep.Calendar, rep.OK = err.Error(), false
	}
	if r.Assets {
		rep.Assets = s.SyncSymbols(ctx, r.Symbols)
	}
	rep.Bars = s.SyncBars(ctx, r.Symbols, r.Timeframe, r.Lookback)
	for _, b := range rep.Bars {
		if b.Error != "" {
			rep.OK = false
		}
	}
	q, err := s.RefreshQuotes(ctx, r.Symbols)
	if err != nil {
		rep.QuoteError, rep.OK = err.Error(), false
	}
	rep.Quotes = q
	rep.FinishedAt = s.cfg.Now().UTC()
	return rep
}

// Poller syncs market data in the background while the market is open.
type Poller struct {
	svc      *Service
	req      SyncRequest
	interval time.Duration

	mu        sync.Mutex
	last      *SyncReport
	onSync    func(ctx context.Context, r SyncReport)
	assetsDue bool
}

// SetSymbols changes the polled universe. The next poll also refreshes
// asset metadata so new symbols are known before signals reference them.
func (p *Poller) SetSymbols(symbols []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.req.Symbols = append([]string(nil), symbols...)
	p.assetsDue = true
}

// request returns the current sync request.
func (p *Poller) request() SyncRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.req
	r.Symbols = append([]string(nil), p.req.Symbols...)
	if p.assetsDue {
		r.Assets, p.assetsDue = true, false
	}
	return r
}

// SyncNow runs one sync immediately (e.g. right after the universe changed),
// regardless of market hours.
func (p *Poller) SyncNow(ctx context.Context) SyncReport {
	r := p.svc.Sync(ctx, p.request())
	p.record(ctx, r)
	return r
}

// NewPoller builds a poller for the given universe.
func NewPoller(svc *Service, req SyncRequest, interval time.Duration) *Poller {
	return &Poller{svc: svc, req: req, interval: interval}
}

// Last returns the most recent sync report, if any.
func (p *Poller) Last() *SyncReport {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last
}

func (p *Poller) record(ctx context.Context, r SyncReport) {
	p.mu.Lock()
	p.last = &r
	p.mu.Unlock()
	if p.onSync != nil {
		p.onSync(ctx, r)
	}
}

// Run backfills once, then polls every interval while the session is open
// (plus one bar length after the close, to capture the final bar). It
// returns when ctx is cancelled.
func (p *Poller) Run(ctx context.Context) {
	log := p.svc.cfg.Logger
	first := p.request()
	first.Assets = true
	p.record(ctx, p.svc.Sync(ctx, first))
	log.Info("market backfill finished", "ok", p.Last().OK)

	d, _ := p.req.Timeframe.Duration()
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		cal, err := p.svc.Calendar(ctx)
		if err != nil {
			log.Warn("market poll: calendar unavailable, skipping", "err", err)
			continue
		}
		now := p.svc.cfg.Now()
		_, open := cal.SessionAt(now)
		if !open {
			if prev, ok := cal.Previous(now); !ok || now.Sub(prev.Close) > d+p.interval {
				continue
			}
		}
		r := p.svc.Sync(ctx, p.request())
		p.record(ctx, r)
		if !r.OK {
			log.Warn("market poll had errors", "calendar", r.Calendar, "quote_error", r.QuoteError)
		}
	}
}

// StoredBars returns stored bars for symbol in [from, to).
func (s *Service) StoredBars(ctx context.Context, symbol string, tf Timeframe, from, to time.Time) ([]Bar, error) {
	return s.s.Bars(ctx, symbol, tf, s.cfg.Feed, from, to)
}

// Now returns the service clock's current time.
func (s *Service) Now() time.Time { return s.cfg.Now() }

// ValidationConfig returns the series validation settings.
func (s *Service) ValidationConfig() ValidationConfig { return s.cfg.Validation }

// SetOnSync registers a callback run after every poller sync (e.g. the scanner).
func (p *Poller) SetOnSync(fn func(ctx context.Context, r SyncReport)) { p.onSync = fn }
