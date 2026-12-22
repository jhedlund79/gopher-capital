package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/api"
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
		Store:         a.db.Insights(),
		Config:        live.Config{Active: a.cfg.LiveBrokerActive(), DryRun: a.cfg.LiveDryRun, Limits: live.DefaultLimits},
		Remote:        remote,
		ManualSymbols: a.db.Simulation().ManualSymbols,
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
	if v := a.cfg.LiveMaxCapitalIgnored; v != "" {
		a.log.Warn("LIVE_MAX_CAPITAL in .env is no longer used: the real-money limits are on the Real money page", "value", v)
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
		a.log.Warn("LIVE BROKER ACTIVE: real-money orders are sent once Jason arms live trading", "host", alpacapaper.LiveHost)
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

// SetLiveLimits changes the real-money limits (bearer-token API only).
func (a *App) SetLiveLimits(ctx context.Context, strategy, manual money.Cents) (live.View, error) {
	if err := a.live.SetLimits(ctx, live.Limits{Strategy: strategy, Manual: manual}, "api"); err != nil {
		return live.View{}, err
	}
	return a.live.Status(ctx)
}

// DisarmLive stops real-money entries.
func (a *App) DisarmLive(ctx context.Context, reason, source string) (live.State, error) {
	return a.live.Disarm(ctx, reason, source)
}

var (
	manualID     = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)
	manualSymbol = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)
)

// BuyLive buys a dollar amount of a stock in the live account because the
// owner asked for it (D-072). It passes the pre-trade safeguards, the arming lock
// and its own money limit. In
// dry run the order is logged and not sent.
func (a *App) BuyLive(ctx context.Context, id, symbol string, amount money.Cents) (api.LiveOrder, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	switch {
	case !a.live.Config().Active:
		return api.LiveOrder{}, live.ErrNotActive
	case !manualID.MatchString(id):
		return api.LiveOrder{}, errors.New("a request_id of 8 to 64 letters, digits or dashes is required")
	case !manualSymbol.MatchString(symbol):
		return api.LiveOrder{}, fmt.Errorf("%q is not a ticker", symbol)
	case amount < 100:
		return api.LiveOrder{}, errors.New("the smallest order is $1")
	}
	if _, err := a.market.RefreshQuotes(ctx, []string{symbol}); err != nil {
		return api.LiveOrder{}, fmt.Errorf("no current price for %s: %w", symbol, err)
	}
	return a.manualOrder(ctx, "live_manual_buy", symbol, map[string]any{"amount_cents": int64(amount), "request_id": id},
		a.engine.ManualBuy(ctx, id, symbol, amount))
}

// SellLive sells a stock the owner bought by hand. Exits need no arming.
func (a *App) SellLive(ctx context.Context, symbol string) (api.LiveOrder, error) {
	if !a.live.Config().Active {
		return api.LiveOrder{}, live.ErrNotActive
	}
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	return a.manualOrder(ctx, "live_manual_sell", symbol, map[string]any{}, a.engine.ManualSell(ctx, symbol))
}

func (a *App) manualOrder(ctx context.Context, action, symbol string, details map[string]any, out simulation.SignalOutcome) (api.LiveOrder, error) {
	details["symbol"], details["status"], details["reason"] = symbol, out.Status, out.Reason
	a.auditAs(ctx, "live", action, details)
	a.kickLive()
	res := api.LiveOrder{Status: "sent", Symbol: symbol, Message: out.Reason}
	if out.Order != nil {
		res.Qty, res.Filled = out.Order.Qty.String(), out.Order.FilledQty.String()
	}
	switch {
	case out.Status == "order_submitted":
		return res, nil
	case out.Status == "order_rejected" && strings.Contains(out.Reason, live.DryRunMessage):
		res.Status, res.Message = "dry_run", "Dry run: the order was logged and not sent."
		return res, nil
	}
	return api.LiveOrder{}, errors.New(out.Reason)
}

func (a *App) auditAs(ctx context.Context, category, action string, details map[string]any) {
	b, _ := json.Marshal(details)
	if err := a.db.RecordAudit(context.WithoutCancel(ctx), storage.AuditEvent{Category: category, Action: action, Details: string(b)}); err != nil {
		a.log.Error("audit write failed", "err", err)
	}
}
