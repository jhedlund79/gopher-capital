// Package app wires configuration, logging, storage and the HTTP server.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/api"
	"github.com/jhedlund79/microtrader-ai/backend/internal/config"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market/alpaca"
	"github.com/jhedlund79/microtrader-ai/backend/internal/scanner"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// Version is set at build time with -ldflags "-X .../app.Version=...".
var Version = "dev"

// App is the running application.
type App struct {
	cfg     config.Config
	log     *slog.Logger
	db      *storage.DB
	server  *http.Server
	market  *market.Service
	strats  *strategy.Manager
	scanner *scanner.Scanner
	poller  *market.Poller // nil unless MARKET_SYNC_ENABLED and Alpaca keys are set
}

// New opens the database (running migrations) and builds the HTTP server.
func New(ctx context.Context, cfg config.Config, log *slog.Logger) (*App, error) {
	db, err := storage.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return nil, err
	}
	v, _, _ := db.SchemaVersion(ctx)
	log.Info("database ready", "path", cfg.DatabasePath, "schema_version", v)

	a := &App{cfg: cfg, log: log, db: db}
	if err := a.buildMarket(); err != nil {
		db.Close()
		return nil, err
	}
	if a.strats, err = strategy.NewManager(ctx, db.Strategies()); err != nil {
		db.Close()
		return nil, err
	}
	a.scanner = scanner.New(a.market, db.Strategies(), a.strats.Current, scanner.Config{
		Timeframe: market.Timeframe(cfg.MarketTimeframe), Logger: log.With("component", "scanner"),
	})
	if a.poller != nil {
		// Scan right after every market sync so signals use the freshest bars.
		a.poller.SetOnSync(func(ctx context.Context, _ market.SyncReport) { a.scanner.Run(ctx, cfg.MarketSymbols) })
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
		Version:            Version,
		TradingMode:        cfg.TradingMode,
		LiveTradingEnabled: cfg.LiveTradingEnabled,
		Market:             marketOpts,
		Strategy: &api.StrategyOptions{
			Strategies: a.strats, Signals: db.Strategies(), Scanner: a.scanner, Symbols: cfg.MarketSymbols,
		},
	})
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
		Feed:   market.Feed(a.cfg.AlpacaDataFeed),
		Logger: a.log.With("component", "market"),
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
		"trading_mode": a.cfg.TradingMode, "live_trading_enabled": a.cfg.LiveTradingEnabled,
		"api_token_configured": a.cfg.APIToken != "", "alpaca_configured": a.cfg.AlpacaConfigured(),
		"market_feed": a.cfg.AlpacaDataFeed, "market_polling": a.poller != nil,
	})
	a.log.Info("http server listening", "addr", ln.Addr().String(), "version", Version)
	if a.cfg.APIToken == "" {
		a.log.Warn("API_TOKEN is empty: all state-changing API requests will be refused")
	}

	if a.poller != nil {
		go a.poller.Run(ctx)
		a.log.Info("market polling started", "symbols", a.cfg.MarketSymbols, "timeframe", a.cfg.MarketTimeframe, "feed", a.cfg.AlpacaDataFeed)
	}

	errCh := make(chan error, 1)
	go func() { errCh <- a.server.Serve(ln) }()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	a.log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	a.audit(shutdownCtx, "shutdown", map[string]any{"version": Version})
	return nil
}
