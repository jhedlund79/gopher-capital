package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/news"
	"github.com/jhedlund79/microtrader-ai/backend/internal/regime"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
)

// Stored override keys (application_settings). They are separate from the
// settings package sections so the market-context filters can evolve
// independently.
const (
	regimeSettingsKey = "settings.regime"
	newsSettingsKey   = "settings.news"
)

// marketContext owns the market-regime filter and the news cache.
type marketContext struct {
	a    *App
	news *news.Service

	mu        sync.Mutex
	regime    regime.Config
	cached    regime.Regime
	cachedAt  time.Time
	lastLevel regime.Level
	dailyDay  string // exchange date of the last daily-bar sync
}

func decodeStrict(raw string, v any) error {
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// buildMarketContext loads stored filter settings and wires the regime and
// news gates into the simulation engine and the AI prompt.
func (a *App) buildMarketContext(ctx context.Context) error {
	kv, err := a.db.Insights().Settings(ctx)
	if err != nil {
		return fmt.Errorf("load market-context settings: %w", err)
	}
	rc, nc := regime.DefaultConfig(), news.DefaultConfig()
	if raw, ok := kv[regimeSettingsKey]; ok {
		c := regime.DefaultConfig()
		if err := decodeStrict(raw, &c); err == nil && c.Validate() == nil {
			rc = c
		} else {
			a.log.Warn("ignored stored regime settings", "err", errors.Join(err, c.Validate()))
		}
	}
	if raw, ok := kv[newsSettingsKey]; ok {
		c := news.DefaultConfig()
		if err := decodeStrict(raw, &c); err == nil && c.Validate() == nil {
			nc = c
		} else {
			a.log.Warn("ignored stored news settings", "err", errors.Join(err, c.Validate()))
		}
	}
	var provider news.Provider
	if np, ok := a.market.News(); ok && a.cfg.AlpacaConfigured() {
		provider = np
	}
	mc := &marketContext{a: a, regime: rc,
		news: news.New(provider, a.db.News(), nc, a.market.Now, a.log.With("component", "news"))}
	a.mctx = mc
	a.engine.SetEntryFilter(mc.entryGates)
	a.analyzer.SetContext(mc.aiContext)
	return nil
}

// RegimeConfig returns the regime filter settings.
func (m *marketContext) RegimeConfig() regime.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.regime
	c.Symbols = slices.Clone(c.Symbols)
	return c
}

// NewsConfig returns the news settings.
func (m *marketContext) NewsConfig() news.Config { return m.news.Config() }

// NewsAvailable reports whether a news source is configured.
func (m *marketContext) NewsAvailable() bool { return m.news.Available() }

// UpdateConfig validates, stores and applies new settings (nil = unchanged).
func (m *marketContext) UpdateConfig(ctx context.Context, rc *regime.Config, nc *news.Config) error {
	if rc == nil && nc == nil {
		return errors.New("nothing to update")
	}
	kv := map[string]string{}
	if rc != nil {
		rc.Normalize()
		if err := rc.Validate(); err != nil {
			return err
		}
		b, _ := json.Marshal(rc)
		kv[regimeSettingsKey] = string(b)
	}
	if nc != nil {
		if err := nc.Validate(); err != nil {
			return err
		}
		b, _ := json.Marshal(nc)
		kv[newsSettingsKey] = string(b)
	}
	if err := m.a.db.Insights().PutSettings(ctx, kv, time.Now()); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	if nc != nil {
		if err := m.news.SetConfig(*nc); err != nil {
			return err
		}
	}
	if rc != nil {
		m.mu.Lock()
		m.regime, m.cachedAt = *rc, time.Time{}
		m.mu.Unlock()
		go m.syncIndexBars(context.WithoutCancel(ctx), true)
	}
	return nil
}

// Regime returns the current regime (cached for 30 seconds).
func (m *marketContext) Regime(ctx context.Context) regime.Regime {
	now := m.a.market.Now()
	m.mu.Lock()
	if !m.cachedAt.IsZero() && now.Sub(m.cachedAt) < 30*time.Second && now.After(m.cachedAt) {
		r := m.cached
		m.mu.Unlock()
		return r
	}
	c := m.regime
	m.mu.Unlock()

	var sess market.Session
	if cal, err := m.a.market.CachedCalendar(ctx); err == nil {
		sess, _ = cal.SessionAt(now)
	}
	r := regime.Evaluate(ctx, c, m.a.market, m.a.market, market.Timeframe(m.a.cfg.MarketTimeframe), sess, now)

	m.mu.Lock()
	m.cached, m.cachedAt = r, now
	changed := m.lastLevel != "" && m.lastLevel != r.Level
	prev := m.lastLevel
	m.lastLevel = r.Level
	m.mu.Unlock()
	if changed {
		m.a.log.Info("market regime changed", "from", prev, "to", r.Level, "summary", r.Summary)
		m.a.audit(ctx, "market_regime_change", map[string]any{"from": prev, "to": r.Level, "summary": r.Summary, "effect": r.Effect})
	}
	return r
}

// entryGates is the simulation engine's entry filter.
func (m *marketContext) entryGates(ctx context.Context, symbol string, now time.Time) []risk.Gate {
	var out []risk.Gate
	if g := m.Regime(ctx).Gate(); g != nil {
		out = append(out, *g)
	}
	if g := m.a.splitGate(symbol, now); g != nil {
		out = append(out, *g)
	}
	return append(out, m.news.Gates(ctx, symbol, now)...)
}

// aiContext gives the local model the regime and headline titles (never
// credentials, URLs or account data).
func (m *marketContext) aiContext(ctx context.Context, symbol string, now time.Time) ai.MarketContext {
	r := m.Regime(ctx)
	mc := ai.MarketContext{Regime: string(r.Level) + " — " + r.Summary}
	hs, flags := m.news.Headlines(ctx, symbol, now)
	mc.Headlines = hs
	if flags.EarningsToday || flags.EarningsSoon || flags.MajorNews {
		mc.NewsFlags = flags.Reasons
	}
	return mc
}

// News returns cached news for symbols.
func (m *marketContext) News(ctx context.Context, symbols []string, limit int) ([]news.SymbolNews, error) {
	return m.news.Symbols(ctx, symbols, limit)
}

// RefreshNews fetches headlines now (rate limited by the client).
func (m *marketContext) RefreshNews(ctx context.Context, symbols []string) news.RefreshReport {
	return m.news.Refresh(ctx, symbols, true)
}

// syncIndexBars keeps the regime's daily bars (once per day) and intraday
// bars (each call, when they are not already polled) up to date. Read-only
// market data calls.
func (m *marketContext) syncIndexBars(ctx context.Context, forceDaily bool) {
	if !m.a.cfg.AlpacaConfigured() {
		return
	}
	c := m.RegimeConfig()
	today := market.ExchangeDate(m.a.market.Now())
	m.mu.Lock()
	needDaily := forceDaily || m.dailyDay != today
	m.mu.Unlock()
	if needDaily {
		ok := true
		for _, r := range m.a.market.SyncBars(ctx, c.Symbols, regime.DailyTimeframe, time.Duration(c.SlowEMA*2+40)*24*time.Hour) {
			if r.Error != "" {
				ok = false
				m.a.log.Warn("regime daily bars", "symbol", r.Symbol, "err", r.Error)
			}
		}
		if ok {
			m.mu.Lock()
			m.dailyDay = today
			m.mu.Unlock()
		}
	}
	universe := m.a.symbols()
	var extra []string
	for _, s := range c.Symbols {
		if !slices.Contains(universe, s) {
			extra = append(extra, s)
		}
	}
	if len(extra) > 0 {
		m.a.market.SyncBars(ctx, extra, market.Timeframe(m.a.cfg.MarketTimeframe), 2*24*time.Hour)
	}
	m.mu.Lock()
	m.cachedAt = time.Time{}
	m.mu.Unlock()
}

// marketContextLoop refreshes index bars and headlines while market polling
// is on. News refreshes are cached per symbol (refresh interval setting).
func (a *App) marketContextLoop(ctx context.Context) {
	if a.mctx == nil || a.poller == nil {
		return
	}
	a.mctx.syncIndexBars(ctx, true)
	a.mctx.news.Refresh(ctx, a.symbols(), false)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		open := false
		if cal, err := a.market.CachedCalendar(ctx); err == nil {
			_, open = cal.SessionAt(a.market.Now())
		}
		if open {
			a.mctx.syncIndexBars(ctx, false)
		}
		a.mctx.news.Refresh(ctx, a.symbols(), false)
		a.mctx.Regime(ctx) // records regime changes
	}
}

// regimeForBacktest returns the current regime settings for backtests (nil
// when the filter is off).
func (a *App) regimeForBacktest() *regime.Config {
	if a.mctx == nil {
		return nil
	}
	c := a.mctx.RegimeConfig()
	if !c.Enabled {
		return nil
	}
	return &c
}

// prepareRegimeBacktest downloads the index bars the regime filter replays
// (read-only market data calls).
func (a *App) prepareRegimeBacktest(ctx context.Context, from, to time.Time) error {
	c := a.regimeForBacktest()
	if c == nil {
		return nil
	}
	for _, r := range a.market.BackfillBars(ctx, c.Symbols, regime.DailyTimeframe, from.AddDate(0, 0, -(c.SlowEMA*2+40)), to.AddDate(0, 0, 1)) {
		if r.Error != "" {
			return fmt.Errorf("fetch %s daily bars: %s", r.Symbol, r.Error)
		}
	}
	for _, r := range a.market.BackfillBars(ctx, c.Symbols, market.Timeframe(a.cfg.MarketTimeframe), from.AddDate(0, 0, -2), to.AddDate(0, 0, 1)) {
		if r.Error != "" {
			return fmt.Errorf("fetch %s bars: %s", r.Symbol, r.Error)
		}
	}
	return nil
}
