package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/api"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/screener"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

// screenerLastKey stores the latest result in application_settings (outside
// the "settings." namespace, so it is never treated as a setting).
const screenerLastKey = "screener.last"

// Daily schedule relative to the regular-session open.
const (
	screenerPremarketLead = 10 * time.Minute // ~9:20 ET: previous day's leaders
	screenerOpenDelay     = 20 * time.Minute // ~9:50 ET: today's leaders
	screenerHistoryDays   = 35               // history fetched for new symbols
	screenerRunTimeout    = 25 * time.Second
)

type screenerState struct {
	s *screener.Screener // nil without a screener-capable provider

	mu       sync.Mutex
	last     *screener.Result
	running  bool
	universe []string // last universe pushed to the poller
}

// buildScreener sets up the screener and loads the last result. It runs
// before buildSettings so the first universe already includes today's picks.
func (a *App) buildScreener(ctx context.Context) {
	if src, ok := a.market.Provider().(screener.Source); ok {
		a.scr.s = screener.New(src)
	}
	kv, err := a.db.Insights().Settings(ctx)
	if err != nil {
		a.log.Warn("screener: load last result", "err", err)
		return
	}
	if raw, ok := kv[screenerLastKey]; ok {
		var r screener.Result
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			a.log.Warn("screener: ignoring stored result", "err", err)
			return
		}
		a.scr.last = &r
	}
}

// todayPicks returns the picks for the current exchange date.
func (a *App) todayPicks(now time.Time) []string {
	a.scr.mu.Lock()
	defer a.scr.mu.Unlock()
	if a.scr.last == nil || a.scr.last.Date != market.ExchangeDate(now) {
		return nil
	}
	return a.scr.last.Symbols()
}

// universe returns the parts of the effective symbol universe.
func (a *App) universe(ctx context.Context) api.ScreenerUniverse {
	u := api.ScreenerUniverse{Pinned: a.settings.Symbols(), Picks: []string{}, Positions: []string{}}
	if a.settings.Get().Screener.Enabled {
		if p := a.todayPicks(time.Now()); p != nil {
			u.Picks = p
		}
	}
	if a.engine != nil {
		if p := a.engine.OpenSymbols(ctx); p != nil {
			u.Positions = p
		}
	}
	u.Effective = screener.Union(u.Pinned, u.Picks, u.Positions)
	return u
}

// symbols is the universe the scanner and poller use: the watchlist, plus
// today's screener picks, plus any symbol with an open position.
func (a *App) symbols() []string { return a.universe(context.Background()).Effective }

// refreshUniverse pushes a changed universe to the poller. New symbols get
// enough history for the strategy's indicators before the next scan.
func (a *App) refreshUniverse(sync bool) {
	if a.poller == nil {
		return
	}
	cur := a.symbols()
	a.scr.mu.Lock()
	prev := a.scr.universe
	if prev == nil {
		prev = a.cfg.MarketSymbols // what the poller was built with
	}
	if slices.Equal(prev, cur) && a.scr.universe != nil {
		a.scr.mu.Unlock()
		return
	}
	a.scr.universe = cur
	a.scr.mu.Unlock()
	a.poller.SetSymbols(cur)

	var added []string
	for _, s := range cur {
		if !slices.Contains(prev, s) {
			added = append(added, s)
		}
	}
	if len(added) == 0 && !sync {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		a.backfillHistory(ctx, added)
		if sync {
			a.poller.SyncNow(ctx)
		}
	}()
}

// hasHistory reports whether bars reach back 25 days without a hole. A
// symbol that left the universe and came back has old bars and a gap.
func hasHistory(bars []market.Bar, now time.Time) bool {
	const longestClosure = 5 * 24 * time.Hour // a holiday weekend is under 4
	if len(bars) == 0 || !bars[0].Start.Before(now.AddDate(0, 0, -25)) {
		return false
	}
	for i, b := range bars {
		next := now
		if i+1 < len(bars) {
			next = bars[i+1].Start
		}
		if next.Sub(b.Start) > longestClosure {
			return false
		}
	}
	return true
}

// backfillHistory fetches ~35 days of bars for symbols that do not have
// them yet (relative volume and the trend filter need several sessions).
func (a *App) backfillHistory(ctx context.Context, symbols []string) {
	if len(symbols) == 0 || !a.market.Configured() {
		return
	}
	tf := market.Timeframe(a.cfg.MarketTimeframe)
	now := a.market.Now()
	from := now.AddDate(0, 0, -screenerHistoryDays)
	var need []string
	for _, s := range symbols {
		bars, err := a.market.StoredBars(ctx, s, tf, from, now)
		if err == nil && hasHistory(bars, now) {
			continue // already has history
		}
		need = append(need, s)
	}
	if len(need) == 0 {
		return
	}
	a.market.SyncSymbols(ctx, need)
	for _, r := range a.market.BackfillBars(ctx, need, tf, from, now) {
		if r.Error != "" {
			a.log.Warn("screener: history backfill failed", "symbol", r.Symbol, "err", r.Error)
		}
	}
	a.log.Info("screener: history backfilled", "symbols", need)
}

// RunScreener screens now (phase "manual" from the dashboard).
func (a *App) RunScreener(ctx context.Context, phase string) (*screener.Result, error) {
	if a.scr.s == nil {
		return nil, screener.ErrUnavailable
	}
	cfg := a.settings.Get().Screener
	if !cfg.Enabled {
		return nil, screener.ErrDisabled
	}
	a.scr.mu.Lock()
	if a.scr.running {
		a.scr.mu.Unlock()
		return nil, screener.ErrBusy
	}
	a.scr.running = true
	prev := a.scr.last
	a.scr.mu.Unlock()
	defer func() {
		a.scr.mu.Lock()
		a.scr.running = false
		a.scr.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, screenerRunTimeout)
	defer cancel()
	now := time.Now()
	res := a.scr.s.Run(ctx, cfg, a.settings.Symbols(), phase, now)
	// A failed refresh keeps today's earlier picks rather than dropping
	// symbols the strategy may already be tracking.
	if len(res.Picks) == 0 && len(res.Errors) > 0 && prev != nil && prev.Date == res.Date && len(prev.Picks) > 0 {
		res.Picks = prev.Picks
		res.Errors = append(res.Errors, "kept the earlier picks from "+prev.RanAt.In(market.Exchange).Format("15:04")+" ET")
	}
	b, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	if err := a.db.Insights().PutSettings(context.WithoutCancel(ctx), map[string]string{screenerLastKey: string(b)}, now); err != nil {
		return nil, fmt.Errorf("save screener result: %w", err)
	}
	a.scr.mu.Lock()
	a.scr.last = &res
	a.scr.mu.Unlock()

	details, _ := json.Marshal(map[string]any{
		"phase": phase, "date": res.Date, "picks": res.Symbols(), "candidates": res.Candidates,
		"rejected": len(res.Rejected), "errors": res.Errors,
	})
	if err := a.db.RecordAudit(context.WithoutCancel(ctx), storage.AuditEvent{Category: "screener", Action: phase, Details: string(details)}); err != nil {
		a.log.Error("audit write failed", "err", err)
	}
	a.log.Info("screener ran", "phase", phase, "picks", res.Symbols(), "candidates", res.Candidates, "errors", len(res.Errors))
	a.refreshUniverse(true)
	return &res, nil
}

// screenerView builds the GET /api/v1/screener response.
func (a *App) screenerView(ctx context.Context) api.ScreenerView {
	v := api.ScreenerView{Available: a.scr.s != nil, Config: a.settings.Get().Screener, Universe: a.universe(ctx)}
	a.scr.mu.Lock()
	v.Last, v.Running = a.scr.last, a.scr.running
	a.scr.mu.Unlock()
	if v.Available && v.Config.Enabled {
		if cal, err := a.market.CachedCalendar(ctx); err == nil {
			v.NextRun = nextScreenerRun(cal, time.Now(), v.Last)
		}
	}
	return v
}

// screenerDue returns the phase to run now, or "".
func screenerDue(cal *market.Calendar, now time.Time, last *screener.Result) string {
	sess, ok := cal.SessionOn(market.ExchangeDate(now))
	if !ok || !now.Before(sess.Close) {
		return ""
	}
	pre, open := sess.Open.Add(-screenerPremarketLead), sess.Open.Add(screenerOpenDelay)
	today := last != nil && last.Date == sess.Date
	switch {
	case !now.Before(open):
		if !today || last.RanAt.Before(open) {
			return "open"
		}
	case !now.Before(pre):
		if !today {
			return "premarket"
		}
	}
	return ""
}

// nextScreenerRun describes the next scheduled run for the dashboard.
func nextScreenerRun(cal *market.Calendar, now time.Time, last *screener.Result) string {
	for i := 0; i < 10; i++ {
		day := now.AddDate(0, 0, i)
		sess, ok := cal.SessionOn(market.ExchangeDate(day))
		if !ok {
			continue
		}
		today := last != nil && last.Date == sess.Date
		pre, open := sess.Open.Add(-screenerPremarketLead), sess.Open.Add(screenerOpenDelay)
		label := func(t time.Time) string {
			et := t.In(market.Exchange)
			if i == 0 {
				return "today " + et.Format("15:04") + " ET"
			}
			return et.Format("Mon Jan 2 15:04") + " ET"
		}
		switch {
		case now.Before(pre):
			return label(pre)
		case now.Before(open) && today:
			return label(open)
		case now.Before(open):
			return "due now"
		case now.Before(sess.Close) && (!today || last.RanAt.Before(open)):
			return "due now"
		}
	}
	return ""
}

// screenerLoop runs the scheduled screens on trading days.
func (a *App) screenerLoop(ctx context.Context) {
	if a.scr.s == nil {
		return
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		if a.settings.Get().Screener.Enabled {
			if cal, err := a.market.CachedCalendar(ctx); err == nil {
				a.scr.mu.Lock()
				last := a.scr.last
				a.scr.mu.Unlock()
				if phase := screenerDue(cal, time.Now(), last); phase != "" {
					res, err := a.RunScreener(ctx, phase)
					switch {
					case err != nil:
						a.log.Warn("screener run failed", "phase", phase, "err", err)
					case a.alerts != nil && len(res.Picks) > 0:
						a.alerts.Send(ctx, "session", "Screener picks for today",
							"Also watching "+strings.Join(res.Symbols(), ", ")+" (most active and top gainers).")
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
