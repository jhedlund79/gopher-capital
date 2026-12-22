package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/screener"
	"github.com/jhedlund79/gopher-capital/backend/internal/settings"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// LoadSettings returns the dashboard's settings saved in db on top of .env.
func LoadSettings(ctx context.Context, c config.Config, db *storage.DB) (*settings.Manager, []string, error) {
	defaults := settings.Values{
		Symbols: c.MarketSymbols,
		Risk:    settings.RiskFrom(c.RiskLimits()),
		AI:      ai.Runtime{Mode: ai.Mode(c.AIMode), Model: c.OllamaModel, MinConfidence: c.AIMinConfidence},
		Alerts:  settings.Alerts{Desktop: c.AlertsDesktop, NtfyServer: c.AlertsNtfyServer, NtfyTopic: c.AlertsNtfyTopic},
	}
	defaults.Protection = settings.ProtectionFrom(risk.DefaultLimits())
	defaults.Screener = screener.Defaults()
	defaults.Screener.Enabled, defaults.Screener.MaxPicks = c.ScreenerEnabled, c.ScreenerMaxPicks
	return settings.NewManager(ctx, db.Insights(), defaults, settings.Bounds{
		MaxExposure: money.FromDollars(int64(c.SimulationStartingCapital)), MaxSymbols: 50, MaxUniverse: 60,
	})
}

// buildSettings loads the settings and applies them.
func (a *App) buildSettings(ctx context.Context) error {
	m, warnings, err := LoadSettings(ctx, a.cfg, a.db)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		a.log.Warn("settings", "warning", w)
	}
	a.settings = m
	if err := a.applySettings(settings.Values{}, m.Get()); err != nil {
		return fmt.Errorf("apply settings: %w", err)
	}
	m.OnChange(func(old, cur settings.Values) {
		if err := a.applySettings(old, cur); err != nil {
			a.log.Error("apply settings", "err", err)
		}
		a.publishSettings(old, cur)
	})
	return nil
}

// applySettings pushes values into the running components.
func (a *App) applySettings(old, cur settings.Values) error {
	var errs []error
	if a.engine != nil {
		errs = append(errs, a.applyLimits(cur.Protection.Apply(cur.Risk.Apply(a.engine.Limits())), old.Symbols == nil))
	}
	if a.analyzer != nil {
		errs = append(errs, a.analyzer.SetRuntime(cur.AI))
	}
	// Watchlist or screener changes alter the universe; at startup this
	// also replaces the .env list the poller was built with.
	a.refreshUniverse(old.Symbols != nil)
	if a.alerts != nil {
		a.alerts.Configure(cur.Alerts)
	}
	return errors.Join(errs...)
}

// risingSinceKey stores when the rising stop was last switched on or changed
// in application_settings (outside the settings manager's keys).
const risingSinceKey = "protection.rising_since"

// applyLimits gives the engine new limits, or at startup the saved ones.
func (a *App) applyLimits(l risk.Limits, startup bool) error {
	ctx := context.Background()
	if startup {
		kv, err := a.db.Insights().Settings(ctx)
		if err != nil {
			return err
		}
		var since time.Time
		if raw := kv[risingSinceKey]; raw != "" {
			if since, err = time.Parse(time.RFC3339Nano, raw); err != nil {
				a.log.Warn("settings", "key", risingSinceKey, "err", err)
			}
		}
		return a.engine.RestoreLimits(l, since)
	}
	before := a.engine.RisingSince()
	if err := a.engine.SetLimits(l); err != nil {
		return err
	}
	since := a.engine.RisingSince()
	if since.Equal(before) {
		return nil
	}
	return a.db.Insights().PutSettings(ctx, map[string]string{risingSinceKey: since.UTC().Format(time.RFC3339Nano)}, since)
}

// reportsData adapts the stores to reports.Data.
type reportsData struct {
	*storage.InsightsStore
	sim    *storage.SimStore
	strats *storage.StrategyStore
	ai     *storage.AIStore
	market *market.Service
}

func (d reportsData) AccountForSession(ctx context.Context, id string) (broker.Account, error) {
	return d.sim.AccountForSession(ctx, id)
}

// AllTrades and AllFills leave out stocks bought by hand: the reports, the
// profit check and the autopilot judge the strategy (D-072).
func (d reportsData) AllTrades(ctx context.Context, acct string) ([]broker.Trade, error) {
	ts, err := d.InsightsStore.AllTrades(ctx, acct)
	if err != nil {
		return nil, err
	}
	manual, err := d.sim.ManualOrders(ctx, acct)
	return slices.DeleteFunc(ts, func(t broker.Trade) bool { return manual[t.EntryOrderID] }), err
}
func (d reportsData) AllFills(ctx context.Context, acct string) ([]broker.Fill, error) {
	fs, err := d.sim.AllFills(ctx, acct)
	if err != nil {
		return nil, err
	}
	manual, err := d.sim.ManualOrders(ctx, acct)
	return slices.DeleteFunc(fs, func(f broker.Fill) bool { return manual[f.OrderID] }), err
}
func (d reportsData) Snapshots(ctx context.Context, acct string, since time.Time, limit int) ([]simulation.Snapshot, error) {
	return d.sim.Snapshots(ctx, acct, since, limit)
}
func (d reportsData) SignalByUID(ctx context.Context, uid string) (strategy.Signal, error) {
	return d.strats.SignalByUID(ctx, uid)
}
func (d reportsData) SignalsSince(ctx context.Context, since time.Time) ([]strategy.Signal, error) {
	return d.strats.ListSignals(ctx, "", since, 100_000)
}
func (d reportsData) AnalysisForSignal(ctx context.Context, uid string) (ai.Analysis, bool, error) {
	return d.ai.AnalysisForSignal(ctx, uid)
}
func (d reportsData) AnalysesSince(ctx context.Context, since time.Time) ([]ai.Analysis, error) {
	return d.ai.AnalysesSince(ctx, since, 100_000)
}
func (d reportsData) StoredBars(ctx context.Context, sym string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	return d.market.StoredBars(ctx, sym, tf, from, to)
}

func (d reportsData) StoredBarsFeed(ctx context.Context, feed market.Feed, sym string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	return d.market.StoredBarsFeed(ctx, feed, sym, tf, from, to)
}

func (a *App) buildReports() {
	data := reportsData{InsightsStore: a.db.Insights(), sim: a.db.Simulation(), strats: a.db.Strategies(), ai: a.db.AI(), market: a.market}
	a.reports = reports.New(data, a.engine, a.baseline, market.Timeframe(a.cfg.MarketTimeframe))
	a.reports.SetMonthlyDataCost(money.Nearest(a.cfg.MarketDataMonthlyCost))
}

// baseline backtests the strategy without AI over the session's dates.
func (a *App) baseline(ctx context.Context, from, to string, symbols []string) (*reports.BaselineResult, error) {
	req := backtest.Request{Name: "baseline " + from + ".." + to, Symbols: symbols, From: from, To: to}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	res, err := backtest.Run(ctx, a.market, func(ctx context.Context) (backtest.Scratch, error) { return storage.OpenScratch(ctx) },
		a.backtestConfig(), req)
	if err != nil {
		return nil, err
	}
	if err := (backtestStore{a.db.Backtests()}).SaveResult(ctx, res); err != nil {
		a.log.Warn("save baseline backtest", "err", err)
	}
	m := res.Metrics
	return &reports.BaselineResult{BacktestID: res.ID, NetPnL: m.NetPnL, ReturnPct: m.ReturnPct, Trades: m.Trades,
		WinRate: m.WinRate, ProfitFactor: m.ProfitFactor, MaxDrawdown: m.MaxDrawdown,
		Note: "Same strategy, risk limits and execution model replayed over stored bars with no AI review."}, nil
}

// finalReportJob generates and stores a session's final report once at a time.
type finalReportJob struct {
	mu      sync.Mutex
	running bool
}

// GenerateFinal starts final report generation in the background.
func (a *App) GenerateFinal(sessionID string) error {
	a.finalJob.mu.Lock()
	if a.finalJob.running {
		a.finalJob.mu.Unlock()
		return errors.New("a report is already being generated")
	}
	a.finalJob.running = true
	a.finalJob.mu.Unlock()
	go func() {
		defer func() {
			a.finalJob.mu.Lock()
			a.finalJob.running = false
			a.finalJob.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(a.btCtx, 15*time.Minute)
		defer cancel()
		f, err := a.reports.SaveFinal(ctx, sessionID, true)
		if err != nil {
			a.log.Error("final report", "err", err)
			return
		}
		a.audit(ctx, "final_report", map[string]any{"session": f.Session.ID, "complete": f.Complete, "baseline": f.Baseline != nil})
		if a.alerts != nil {
			a.alerts.Send(ctx, "session", "Final report ready",
				fmt.Sprintf("%s: %s (%+.2f%%), %d trades", f.Session.Name, f.Stats.NetPnL, f.Stats.ReturnPct, f.Stats.Trades))
		}
	}()
	return nil
}

// reportLoop stores daily summaries after each close and the final report
// when a session ends.
func (a *App) reportLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	lastDaily := ""
	seenFinal := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		sessID := a.engine.SessionID(ctx)
		if sessID == "" {
			continue
		}
		now := time.Now()
		cal, err := a.market.CachedCalendar(ctx)
		if err == nil {
			if prev, ok := cal.Previous(now); ok && now.After(prev.Close.Add(10*time.Minute)) {
				key := sessID + "|" + market.ExchangeDate(prev.Close)
				if key != lastDaily {
					if n, err := a.reports.SaveDaily(ctx, sessID); err != nil {
						a.log.Warn("daily summaries", "err", err)
					} else {
						lastDaily = key
						a.dailyAlert(ctx, sessID, market.ExchangeDate(prev.Close), n)
					}
				}
			}
		}
		st, err := a.engine.Status(ctx)
		if err != nil || st.Session == nil {
			continue
		}
		s := st.Session
		if (s.Status == simulation.StatusCompleted || s.Status == simulation.StatusAborted) && !seenFinal[s.ID] {
			seenFinal[s.ID] = true
			if _, _, ok, _ := a.db.Insights().Report(ctx, s.ID, "final", ""); !ok {
				if err := a.GenerateFinal(s.ID); err != nil {
					seenFinal[s.ID] = false
				}
			}
		}
	}
}

func (a *App) dailyAlert(ctx context.Context, sessionID, date string, _ int) {
	if a.alerts == nil {
		return
	}
	_, days, err := a.reports.DailySummaries(ctx, sessionID)
	if err != nil {
		return
	}
	for _, d := range days {
		if d.Date == date {
			a.alerts.Send(ctx, "daily_summary", "Daily summary "+date, d.Headline)
			return
		}
	}
}
