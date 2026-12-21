package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/live"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/simulation"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// keychainRunner reads the Keychain (replaceable in tests).
var keychainRunner live.Runner

// buildLiveManager creates the arming state. It exists in every mode so
// the dashboard can show the lock; only TRADING_MODE=live with
// LIVE_TRADING_ENABLED=true makes it active (D-057).
func (a *App) buildLiveManager(ctx context.Context, remote live.Remote) error {
	m, err := live.New(ctx, live.Deps{
		Store: a.db.Insights(),
		Config: live.Config{Active: a.cfg.LiveBrokerActive(), DryRun: a.cfg.LiveDryRun,
			MaxCapital: money.Nearest(a.cfg.LiveMaxCapital)},
		Remote: remote,
		// Outside the database and never backed up: a restored or copied
		// database cannot bring an armed state back (D-057).
		MarkerPath: filepath.Join(filepath.Dir(a.cfg.DatabasePath), "live-armed"),
		Price: func(ctx context.Context, symbol string) (money.Cents, error) {
			p, err := (&simulation.Pricer{M: a.market, Timeframe: market.Timeframe(a.cfg.MarketTimeframe),
				FallbackSpreadBps: a.cfg.SimFallbackSpreadBps}).Price(ctx, symbol)
			if err != nil {
				return 0, err
			}
			if p.Ask <= 0 {
				return 0, fmt.Errorf("no ask for %s", symbol)
			}
			return money.Up(p.Ask), nil
		},
		Blockers: func(ctx context.Context) ([]string, error) {
			if a.guards == nil {
				return []string{"safeguards not running"}, nil
			}
			return a.guards.Blockers(ctx)
		},
		Tripwires: func(ctx context.Context) []string {
			if a.guards == nil {
				return []string{"safeguards not running"}
			}
			return a.guards.Tripwires(ctx)
		},
		Alert: func(ctx context.Context, kind, title, body string) {
			if a.alerts != nil {
				a.alerts.Send(ctx, kind, title, body)
			}
		},
		Audit: func(ctx context.Context, action string, details map[string]any) {
			a.auditAs(ctx, "live", action, details)
		},
		Now: time.Now,
	})
	if err != nil {
		return err
	}
	a.live = m
	return nil
}

// liveBrokerFactory wires the real-money broker: live keys from the
// Keychain, a client bound to api.alpaca.markets, wrapped in the arming
// gate. Dry run (the default) sends nothing.
func (a *App) liveBrokerFactory(ctx context.Context) (simulation.BrokerFactory, error) {
	keys, err := live.KeychainKeys(ctx, a.cfg.LiveKeychainService, keychainRunner)
	if err != nil {
		return nil, err
	}
	c, err := alpacapaper.NewLiveClient(alpacapaper.ClientConfig{KeyID: keys.KeyID, SecretKey: keys.Secret})
	if err != nil {
		return nil, err
	}
	if err := a.buildLiveManager(ctx, c); err != nil {
		return nil, err
	}
	gate := live.NewGate(c, a.live, a.log.With("component", "live_gate"))
	a.paper = c // read-only use by the safeguards (account, positions, orders)
	if a.cfg.PaperTradeStream {
		ts, err := alpacapaper.NewTradeStream(alpacapaper.StreamConfig{KeyID: keys.KeyID, SecretKey: keys.Secret, Live: true,
			Logger: a.log.With("component", "trade_stream")}, a.onTradeUpdate)
		if err != nil {
			return nil, err
		}
		a.tradeStream = ts
	}
	if a.cfg.LiveDryRun {
		a.log.Warn("LIVE BROKER IN DRY RUN: reading the real-money account, orders are logged and never sent", "host", alpacapaper.LiveHost)
	} else {
		a.log.Warn("LIVE BROKER ACTIVE: real-money orders are sent once Jason arms live trading", "host", alpacapaper.LiveHost,
			"max_capital", money.Nearest(a.cfg.LiveMaxCapital).String())
	}
	return func(store sim.Store, prices sim.PriceSource, ec sim.Config) (simulation.ExecBroker, error) {
		cfg := alpacapaper.Config{Execution: ec, Name: "alpaca_live"}
		if a.cfg.PaperBrokerStops {
			cfg.Stops = a.db.Stops()
		}
		return alpacapaper.New(gate, store, prices, cfg)
	}, nil
}

// liveLoop disarms within a minute of a tripwire even when no entry is
// attempted (entries are refused at once anyway).
func (a *App) liveLoop(ctx context.Context) {
	if a.live == nil || !a.live.Config().Active {
		return
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := a.live.Check(ctx); err != nil {
				a.log.Error("live check", "err", err)
			}
		}
	}
}

// LiveStatus is the dashboard view of the live lock.
func (a *App) LiveStatus(ctx context.Context) (live.View, error) { return a.live.Status(ctx) }

// ArmLive arms live trading after every check (bearer-token API only).
func (a *App) ArmLive(ctx context.Context, phrase, source string) (live.State, error) {
	return a.live.Arm(ctx, phrase, source)
}

// DisarmLive stops real-money entries.
func (a *App) DisarmLive(ctx context.Context, reason, source string) (live.State, error) {
	return a.live.Disarm(ctx, reason, source)
}

func (a *App) auditAs(ctx context.Context, category, action string, details map[string]any) {
	b, _ := json.Marshal(details)
	if err := a.db.RecordAudit(context.WithoutCancel(ctx), storage.AuditEvent{Category: category, Action: action, Details: string(b)}); err != nil {
		a.log.Error("audit write failed", "err", err)
	}
}
