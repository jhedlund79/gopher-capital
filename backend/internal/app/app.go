// Package app wires configuration, logging, storage and the HTTP server.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/alerts"
	"github.com/jhedlund79/gopher-capital/backend/internal/api"
	"github.com/jhedlund79/gopher-capital/backend/internal/autoinvest"
	"github.com/jhedlund79/gopher-capital/backend/internal/autopilot"
	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
	"github.com/jhedlund79/gopher-capital/backend/internal/events"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/lab"
	"github.com/jhedlund79/gopher-capital/backend/internal/live"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/market/alpaca"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
	"github.com/jhedlund79/gopher-capital/backend/internal/rsu"
	"github.com/jhedlund79/gopher-capital/backend/internal/safeguards"
	"github.com/jhedlund79/gopher-capital/backend/internal/scanner"
	"github.com/jhedlund79/gopher-capital/backend/internal/screener"
	"github.com/jhedlund79/gopher-capital/backend/internal/settings"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Version is set at build time with -ldflags "-X .../app.Version=...".
var Version = "dev"

// App is the running application.
type App struct {
	cfg    config.Config
	log    *slog.Logger
	db     *storage.DB
	server *http.Server
	market *market.Service
	// historyRefused holds the note from the last history download when the
	// subscription refused the history feed (string; "" = not refused).
	historyRefused atomic.Value
	strats         *strategy.Manager
	analyzer       *ai.Analyzer
	scanner        *scanner.Scanner
	poller         *market.Poller // nil unless MARKET_SYNC_ENABLED and Alpaca keys are set
	engine         *simulation.Engine

	backtests *backtest.Manager
	btCtx     context.Context
	btCancel  context.CancelFunc

	settings *settings.Manager
	reports  *reports.Service
	alerts   *alerts.Notifier
	finalJob finalReportJob
	scr      screenerState
	mctx     *marketContext // market regime + news filters (regime.go)

	bus      *events.Bus   // live dashboard events (live.go)
	liveKick chan struct{} // wakes livePump
	shadow   *shadowRunner // shadow model reviews for the AI leaderboard (shadow.go)

	paper      *alpacapaper.Client  // nil unless the Alpaca paper or live broker is active (safeguards.go, realmoney.go)
	live       *live.Manager        // real-money arming lock, inactive unless TRADING_MODE=live (realmoney.go)
	guards     *safeguards.Manager  // kill switch, reconciliation, pre-trade checks (safeguards.go)
	autopilot  *autopilot.Autopilot // automatic strategy tuning with guardrails (autopilot.go)
	aiProvider ai.Provider          // local Ollama runtime (nil if unavailable)
	longterm   *longterm.Service    // long-term picks (research only, D-058)
	// monthlyRetry is the month whose report still has to reach the phone.
	// Used by monthlyLoop only.
	monthlyRetry string
	// summaryRetry is the daily summary that may not have reached the phone.
	// Used by summaryLoop only.
	summaryRetry phoneRetry
	// The last days settled, in case storing that failed.
	summaryDone, messageDone string
	messages                 pictureSender       // the daily summary by iMessage, nil when not set up
	messageRetry             phoneRetry          // the same for iMessage
	invest                   *invest.Service     // the owner's paper portfolios (D-070)
	autoinvest               *autoinvest.Service // monthly investing in its own account (D-077)
	daily                    *daily.Service      // daily strategies on free data (research only, D-067)
	rsu                      *rsu.Service        // company stock tracker (D-069)
	lab                      *lab.Lab            // AI strategy lab (lab.go)
	ops                      *opsState           // heartbeat, phone kill switch, self-check (ops.go)
	metrics                  *api.Metrics        // API request/error/latency counts (ops.go)
	corp                     corpActions         // splits and halt watch (corpactions.go)
	btSplits                 splitCache          // splits for backtests (backtest.go)
	// tradeStream wakes order processing on Alpaca trade_updates (paper only).
	tradeStream *alpacapaper.TradeStream
	orderKick   chan struct{}
	calCache    calibrationCache // fill calibration report (calibration.go)
	scoreCurve  intradayCurve    // the backtest on the scoreboard (scoreboard.go)
}

// New opens the database (running migrations) and builds the HTTP server.
func New(ctx context.Context, cfg config.Config, log *slog.Logger) (*App, error) {
	db, up, err := storage.OpenSafely(ctx, cfg.DatabasePath, cfg.BackupDir)
	if err != nil {
		return nil, err
	}
	v, _, _ := db.SchemaVersion(ctx)
	log.Info("database ready", "path", cfg.DatabasePath, "schema_version", v)
	if up.Backup != "" {
		log.Warn("database upgraded", "from", up.From, "to", up.To, "backup", up.Backup)
		_ = db.RecordAudit(ctx, storage.AuditEvent{Category: "system", Action: "schema_upgrade",
			Details: fmt.Sprintf(`{"from":%d,"to":%d,"backup":%q}`, up.From, up.To, up.Backup)})
	}

	a := &App{cfg: cfg, log: log, db: db}
	a.buildLive()
	if err := a.buildMarket(); err != nil {
		db.Close()
		return nil, err
	}
	if a.strats, err = strategy.NewManager(ctx, db.Strategies()); err != nil {
		db.Close()
		return nil, err
	}
	if err := a.buildAI(); err != nil {
		db.Close()
		return nil, err
	}
	if err := a.buildEngine(ctx); err != nil {
		db.Close()
		return nil, err
	}
	a.buildScreener(ctx)
	if err := a.buildSettings(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if err := a.buildMarketContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	a.buildAlerts()
	if err := a.buildSafeguards(ctx); err != nil {
		db.Close()
		return nil, err
	}
	a.buildOps()
	a.metrics = api.NewMetrics(time.Now())
	a.buildBacktest()
	a.buildLongterm(ctx)
	a.buildDaily(ctx)
	a.buildRSU()
	a.buildInvest(ctx)
	a.buildAutoinvest(ctx)
	if err := a.buildLab(ctx); err != nil {
		db.Close()
		return nil, err
	}
	a.buildReports()
	if err := a.buildAutopilot(ctx, a.labSources(), nil); err != nil {
		db.Close()
		return nil, err
	}
	a.scanner = scanner.New(a.market, db.Strategies(), a.strats.Enabled, scanner.Config{
		Timeframe: market.Timeframe(cfg.MarketTimeframe), Logger: log.With("component", "scanner"),
		OnNewSignal: a.onSignal,
	})
	if a.poller != nil {
		// Scan right after every market sync so signals use the freshest
		// bars, then let the simulation manage positions on the same data.
		a.poller.SetOnSync(func(ctx context.Context, rep market.SyncReport) {
			a.publishSync(rep)
			a.scanner.Run(ctx, a.symbols())
			if err := a.engine.Tick(ctx); err != nil {
				a.log.Error("simulation tick", "err", err)
			}
			a.kickLive()
		})
	}
	marketOpts := &api.MarketOptions{
		Service:        a.market,
		Symbols:        cfg.MarketSymbols,
		Timeframe:      market.Timeframe(cfg.MarketTimeframe),
		PollingEnabled: a.poller != nil,
	}
	if a.poller != nil {
		marketOpts.LastSync = a.poller.Last
	}
	handler := api.NewHandler(api.Options{
		Store:              db,
		Auditor:            a,
		Logger:             log,
		APIToken:           cfg.APIToken,
		LocalToken:         cfg.DashboardAutoToken,
		ReadAuth:           cfg.APIReadAuth,
		Version:            Version,
		TradingMode:        cfg.EffectiveTradingMode(),
		LiveTradingEnabled: cfg.LiveTradingEnabled,
		LiveDryRun:         cfg.LiveBrokerActive() && cfg.LiveDryRun,
		Market:             marketOpts,
		AI:                 &api.AIOptions{Analyzer: a.analyzer, BaseURL: cfg.OllamaBaseURL},
		Simulation:         &api.SimulationOptions{Engine: a.engine},
		Backtest: &api.BacktestOptions{Manager: a.backtests, DefaultSymbols: cfg.MarketSymbols,
			CanFetch: cfg.AlpacaConfigured(), DefaultCapitalCents: int64(money.FromDollars(int64(cfg.SimulationStartingCapital)))},
		Strategy: &api.StrategyOptions{
			Strategies: a.strats, Signals: db.Strategies(), Scanner: a.scanner, Symbols: cfg.MarketSymbols,
		},
		Symbols: a.symbols,
		Screener: &api.ScreenerOptions{View: a.screenerView, Run: func(ctx context.Context) (*screener.Result, error) {
			return a.RunScreener(ctx, "manual")
		}},
		Insights: &api.InsightsOptions{
			Store: db.Insights(), Reports: a.reports, Settings: a.settings, GenerateFinal: a.GenerateFinal,
			Monthly: a.MonthlyReports, SendMonth: a.SendMonthNow,
			Alerts: a.alerts.Since, TestAlert: func(ctx context.Context) {
				a.alerts.Send(ctx, "health", "Test alert", "Alerts are working. You will be notified about trades, halts and problems.")
				a.testMessage(ctx)
			},
			Backup: a.Backup, BackupDrill: a.BackupDrill, Backups: func() ([]storage.BackupInfo, error) { return storage.ListBackups(a.cfg.BackupDir) },
		},
		Profiles:      &api.ProfilesOptions{Current: a.currentProfileValues, Bounds: a.settings.Bounds(), Apply: a.applyProfile},
		MarketContext: a.mctx,
		Events:        &api.EventsOptions{Bus: a.bus},
		Leaderboard:   &api.LeaderboardOptions{Board: a.Leaderboard},
		Scoreboard:    a.Scoreboard,
		Setup:         a.setupCheck,
		Safeguards:    &api.SafeguardsOptions{Manager: a.guards},
		Autopilot:     &api.AutopilotOptions{Service: a.autopilot, Base: a.btCtx},
		Lab:           &api.LabOptions{Lab: a.lab},
		Longterm:      a.longterm,
		Daily:         a.daily,
		RSU:           a.rsu,
		Autoinvest:    a.autoinvest, Invest: a.invest,
		Ops:         a.OpsStatus,
		Calibration: a.CalibrationStatus,
		Stops:       a.StopsStatus,
		Metrics:     a.metrics,
		Live: &api.LiveOptions{
			Status: func(ctx context.Context) (any, error) { return a.LiveStatus(ctx) },
			Arm: func(ctx context.Context, phrase, source string) (any, error) {
				return a.ArmLive(ctx, phrase, source)
			},
			Disarm: func(ctx context.Context, reason, source string) (any, error) {
				return a.DisarmLive(ctx, reason, source)
			},
			Limits: func(ctx context.Context, strategy, manual money.Cents) (any, error) {
				return a.SetLiveLimits(ctx, strategy, manual)
			},
			Buy: a.BuyLive, Sell: a.SellLive,
		},
	})
	if handler, err = a.withFrontend(handler); err != nil {
		db.Close()
		return nil, err
	}
	a.server = &http.Server{
		Addr:              cfg.Addr(),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return a, nil
}

func (a *App) buildMarket() error {
	var provider market.Provider = market.NoProvider{}
	if a.cfg.AlpacaConfigured() {
		c, err := alpaca.New(alpaca.Config{
			KeyID: a.cfg.AlpacaAPIKey, SecretKey: a.cfg.AlpacaSecretKey,
			DataURL: a.cfg.AlpacaDataURL, TradingURL: a.cfg.AlpacaTradingURL,
		})
		if err != nil {
			return err
		}
		provider = c
	}
	a.market = market.NewService(provider, a.db.Market(), market.ServiceConfig{
		Feed:        market.Feed(a.cfg.AlpacaDataFeed),
		HistoryFeed: market.Feed(a.cfg.AlpacaHistoryFeed),
		Logger:      a.log.With("component", "market"),
	})
	switch {
	case !a.cfg.AlpacaConfigured():
		a.log.Warn("Alpaca keys not set: market data sync is disabled")
	case a.cfg.MarketSyncEnabled:
		a.poller = market.NewPoller(a.market, market.SyncRequest{
			Symbols:   a.cfg.MarketSymbols,
			Timeframe: market.Timeframe(a.cfg.MarketTimeframe),
			Lookback:  5 * 24 * time.Hour,
		}, time.Duration(a.cfg.MarketSyncInterval)*time.Second)
	}
	return nil
}

func (a *App) buildAI() error {
	// The runtime client is always built (it only talks to the local
	// Ollama URL) so AI can be switched on from the Settings page.
	var provider ai.Provider
	o, err := ai.NewOllama(a.cfg.OllamaBaseURL, time.Duration(a.cfg.AITimeout)*time.Second)
	if err != nil {
		if a.cfg.AIMode != "off" {
			return err
		}
		a.log.Warn("AI runtime unavailable", "err", err)
	} else {
		provider = o
	}
	a.aiProvider = provider
	a.analyzer = ai.NewAnalyzer(provider, a.db.AI(), ai.Config{
		Mode: ai.Mode(a.cfg.AIMode), Model: a.cfg.OllamaModel, BaseURL: a.cfg.OllamaBaseURL,
		MinConfidence: a.cfg.AIMinConfidence, NumCtx: a.cfg.OllamaNumCtx, Logger: a.log.With("component", "ai"),
	})
	a.log.Info("AI configured", "mode", a.cfg.AIMode, "model", a.cfg.OllamaModel)
	a.shadow = newShadowRunner(provider, a.db.Shadow(), ai.Config{BaseURL: a.cfg.OllamaBaseURL, NumCtx: a.cfg.OllamaNumCtx},
		time.Duration(a.cfg.AITimeout)*time.Second, a.analyzer.ShadowModels, a.bus, a.log.With("component", "ai_shadow"))
	return nil
}

func (a *App) buildEngine(ctx context.Context) error {
	c := a.cfg
	newBroker, err := a.brokerFactory(ctx)
	if err != nil {
		return err
	}
	if a.live == nil {
		if err := a.buildLiveManager(ctx, nil); err != nil {
			return err
		}
	}
	e, err := simulation.NewEngine(a.db.Simulation(), a.market, simulation.Config{
		Limits: c.RiskLimits(), Timeframe: market.Timeframe(c.MarketTimeframe),
		StartingCapital: money.FromDollars(int64(c.SimulationStartingCapital)), DurationDays: c.SimulationDurationDays,
		EODExitMinutes: c.SimEODExitMinutes, FallbackSpreadBps: c.SimFallbackSpreadBps,
		Execution: sim.Config{SlippageBps: c.SimSlippageBps, CommissionCents: money.Nearest(c.SimCommission),
			SellFeeBps: c.SimSellFeeBps, PartialFills: c.SimPartialFills, Fractional: c.SimFractionalShares},
		Logger: a.log.With("component", "simulation"), NewBroker: newBroker, ManualOrders: c.LiveBrokerActive(), RealMoney: c.LiveBrokerActive(),
		WholeSharesOnly: a.market.WholeSharesOnly,
	})
	if err != nil {
		return err
	}
	if err := e.Load(ctx); err != nil {
		return fmt.Errorf("resume simulation: %w", err)
	}
	a.engine = e
	return nil
}

// onSignal runs for every newly recorded signal. Entries are reviewed by
// the local model first; the AI can only veto (gate mode), never create or
// size an order. The simulation engine then applies the risk rules.
func (a *App) onSignal(ctx context.Context, sig strategy.Signal, ev strategy.Evaluation, today []market.Bar, sess market.Session) {
	allowed, reason := true, ""
	recent := today
	if len(recent) > 12 {
		recent = recent[len(recent)-12:]
	}
	if sig.Action == strategy.ActionEnterLong {
		var an *ai.Analysis
		if a.analyzer.Enabled() {
			res, err := a.analyzer.Analyze(ctx, sig.UID, ev, recent, sess, a.market.Feed())
			if err != nil {
				a.log.Error("AI review failed", "signal", sig.UID, "err", err)
			} else {
				an = &res
			}
		}
		v := a.analyzer.EntryVerdict(an)
		allowed, reason = v.Allowed, v.Reason
	}
	out := a.engine.HandleSignal(ctx, sig, allowed, reason)
	status := signalStatus(out.Status, sig.Action, reason)
	if status == "ai_reviewed" {
		out.Reason = reason + "; " + out.Reason
	}
	if err := a.db.Strategies().UpdateSignalStatusByUID(ctx, sig.UID, status, out.Reason); err != nil {
		a.log.Error("update signal status", "err", err)
	}
	a.publishSignal(sig, status, out.Reason)
	if sig.Action == strategy.ActionEnterLong {
		// Shadow models review the same signal only after the decision
		// was made, asynchronously; they can never change it.
		a.shadow.Submit(shadowJob{uid: sig.UID, ev: ev, recent: recent, sess: sess, feed: a.market.Feed()})
	}
}

// signalStatus maps an engine outcome to a status the signals table accepts
// (its CHECK constraint refuses the engine's own names). "accepted" means an
// order was submitted; "expired" means nothing was left to act on, such as an
// exit signal with no open position.
func signalStatus(outcome string, action strategy.Action, aiReason string) string {
	switch outcome {
	case "order_submitted":
		return "accepted"
	case "rejected_risk", "order_rejected":
		return "rejected"
	case "ignored":
		if action == strategy.ActionEnterLong && aiReason != "" {
			return "ai_reviewed"
		}
	}
	return "expired"
}

// simLoop ticks the simulation every minute so session end, recovery and
// snapshots happen even when market polling is off or the market is closed.
func (a *App) simLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := a.engine.Tick(ctx); err != nil {
				a.log.Error("simulation tick", "err", err)
			}
			a.kickLive()
		}
	}
}

// Record implements api.Auditor.
func (a *App) Record(ctx context.Context, category, action, details string) {
	if err := a.db.RecordAudit(context.WithoutCancel(ctx), storage.AuditEvent{
		Category: category, Action: action, Actor: "api", Details: details,
	}); err != nil {
		a.log.Error("audit write failed", "err", err)
	}
}

func (a *App) audit(ctx context.Context, action string, details map[string]any) {
	b, _ := json.Marshal(details)
	if err := a.db.RecordAudit(ctx, storage.AuditEvent{Category: "system", Action: action, Details: string(b)}); err != nil {
		a.log.Error("audit write failed", "err", err)
	}
}

// Run serves HTTP until ctx is cancelled, then shuts down gracefully.
func (a *App) Run(ctx context.Context) error {
	defer a.db.Close()

	ln, err := net.Listen("tcp", a.server.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", a.server.Addr, err)
	}
	a.audit(ctx, "startup", map[string]any{
		"version": Version, "addr": ln.Addr().String(), "env": a.cfg.Env,
		"trading_mode": a.cfg.EffectiveTradingMode(), "live_trading_enabled": a.cfg.LiveTradingEnabled,
		"api_token_configured": a.cfg.APIToken != "", "alpaca_configured": a.cfg.AlpacaConfigured(),
		"market_feed": a.cfg.AlpacaDataFeed, "market_polling": a.poller != nil,
	})
	a.log.Info("http server listening", "addr", ln.Addr().String(), "version", Version)
	if a.cfg.APIToken == "" {
		a.log.Warn("API_TOKEN is empty: all state-changing API requests will be refused")
	}

	if a.poller != nil {
		go a.poller.Run(ctx)
		a.log.Info("market polling started", "symbols", a.symbols(), "timeframe", a.cfg.MarketTimeframe, "feed", a.cfg.AlpacaDataFeed)
	}

	go a.simLoop(ctx)
	go a.reportLoop(ctx)
	go a.watchLoop(ctx)
	go a.screenerLoop(ctx)
	go a.marketContextLoop(ctx)
	go a.livePump(ctx)
	go a.shadow.Run(ctx)
	go a.safeguardLoop(ctx)
	go a.liveLoop(ctx)
	go a.longtermLoop(ctx)
	go a.dailyLoop(ctx)
	if a.invest != nil {
		go a.investLoop(ctx)
	}
	if a.autoinvest != nil {
		go a.autoinvestLoop(ctx)
	}
	go a.rsuLoop(ctx)
	go a.monthlyLoop(ctx)
	go a.summaryLoop(ctx)
	go a.autopilot.Loop(ctx)
	go a.opsLoop(ctx)
	if a.tradeStream != nil {
		go a.tradeStream.Run(ctx)
		go a.orderLoop(ctx)
	}

	errCh := make(chan error, 1)
	go func() { errCh <- a.server.Serve(ln) }()

	select {
	case err := <-errCh:
		a.btCancel()
		a.backtests.Wait()
		a.lab.Wait()
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	a.log.Info("shutting down")
	a.bus.Close() // ends live event streams so Shutdown does not wait on them
	a.btCancel()
	a.backtests.Wait()
	a.lab.Wait()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	a.audit(shutdownCtx, "shutdown", map[string]any{"version": Version})
	return nil
}
