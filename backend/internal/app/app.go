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
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// Version is set at build time with -ldflags "-X .../app.Version=...".
var Version = "dev"

// App is the running application.
type App struct {
	cfg    config.Config
	log    *slog.Logger
	db     *storage.DB
	server *http.Server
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
	handler := api.NewHandler(api.Options{
		Store:              db,
		Auditor:            a,
		Logger:             log,
		APIToken:           cfg.APIToken,
		Version:            Version,
		TradingMode:        cfg.TradingMode,
		LiveTradingEnabled: cfg.LiveTradingEnabled,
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

// RecordSecurityEvent implements api.Auditor.
func (a *App) RecordSecurityEvent(ctx context.Context, action, details string) {
	if err := a.db.RecordAudit(context.WithoutCancel(ctx), storage.AuditEvent{
		Category: "security", Action: action, Actor: "api", Details: details,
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
		"api_token_configured": a.cfg.APIToken != "",
	})
	a.log.Info("http server listening", "addr", ln.Addr().String(), "version", Version)
	if a.cfg.APIToken == "" {
		a.log.Warn("API_TOKEN is empty: all state-changing API requests will be refused")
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
