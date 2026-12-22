package app

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/safeguards"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

// brokerFactory picks the engine's broker: live (locked, realmoney.go),
// Alpaca paper, or nil for the internal simulator.
func (a *App) brokerFactory(ctx context.Context) (simulation.BrokerFactory, error) {
	if a.cfg.LiveBrokerActive() {
		return a.liveBrokerFactory(ctx)
	}
	return a.paperBrokerFactory()
}

// paperBrokerFactory returns the engine's broker factory: the Alpaca
// PAPER broker when TRADING_MODE=paper and PAPER_BROKER_ENABLED=true,
// otherwise nil (the internal simulator). The client can only reach
// paper-api.alpaca.markets.
func (a *App) paperBrokerFactory() (simulation.BrokerFactory, error) {
	if !a.cfg.PaperBrokerActive() {
		if a.cfg.PaperBrokerEnabled || a.cfg.TradingMode == "paper" {
			a.log.Warn("paper broker not active: it needs both TRADING_MODE=paper and PAPER_BROKER_ENABLED=true; using the simulator")
		}
		return nil, nil
	}
	c, err := alpacapaper.NewClient(alpacapaper.ClientConfig{KeyID: a.cfg.AlpacaAPIKey, SecretKey: a.cfg.AlpacaSecretKey})
	if err != nil {
		return nil, err
	}
	a.paper = c
	if a.cfg.PaperTradeStream {
		ts, err := alpacapaper.NewTradeStream(alpacapaper.StreamConfig{KeyID: a.cfg.AlpacaAPIKey, SecretKey: a.cfg.AlpacaSecretKey,
			Logger: a.log.With("component", "trade_stream")}, a.onTradeUpdate)
		if err != nil {
			return nil, err
		}
		a.tradeStream = ts
	}
	a.log.Warn("PAPER BROKER ACTIVE: orders are routed to the Alpaca paper account (virtual money)", "host", alpacapaper.PaperHost)
	return func(store sim.Store, prices sim.PriceSource, ec sim.Config) (simulation.ExecBroker, error) {
		cfg := alpacapaper.Config{Execution: ec}
		if a.cfg.PaperBrokerStops {
			cfg.Stops = a.db.Stops()
		}
		return alpacapaper.New(c, store, prices, cfg)
	}, nil
}

// buildSafeguards wires the kill switch, reconciliation and pre-trade
// checks in front of the active broker.
func (a *App) buildSafeguards(ctx context.Context) error {
	sims := a.db.Simulation()
	host := net.ParseIP(a.cfg.Host)
	d := safeguards.Deps{
		Store:  a.db.Insights(),
		Engine: a.engine,
		LocalAccount: func(ctx context.Context, id string) (acct broker.Account, err error) {
			err = sims.InTx(ctx, func(tx sim.Tx) error { acct, err = tx.Account(ctx, id); return err })
			return acct, err
		},
		Fills: sims.AllFills,
		LocalOrders: func(ctx context.Context, id string, since time.Time) (os []broker.Order, err error) {
			err = sims.InTx(ctx, func(tx sim.Tx) error {
				os, err = tx.Orders(ctx, id, broker.OrderFilter{Since: since, Limit: 5000})
				return err
			})
			return os, err
		},
		EndedOrders: sims.EndedOrders,
		Alert:       func(ctx context.Context, kind, title, body string) { a.alerts.Send(ctx, kind, title, body) },
		AlertsToPhone: func() bool {
			return a.settings.Get().Alerts.NtfyTopic != ""
		},
		CompletedSessionDays: func(ctx context.Context) int {
			// The longest completed session, so starting a new (e.g. live)
			// session does not hide the finished track record.
			ss, err := a.db.Insights().Sessions(ctx)
			if err != nil {
				return 0
			}
			best := 0
			for _, s := range ss {
				if s.Status == simulation.StatusCompleted && s.EndedAt != nil {
					best = max(best, int(s.EndedAt.Sub(s.StartedAt).Hours()/24))
				}
			}
			return best
		},
		ProfitCheck: func(ctx context.Context) (bool, string, error) {
			if a.reports == nil {
				return false, "The profit check is not available.", nil
			}
			c, err := a.reports.ProfitCheck(ctx)
			if errors.Is(err, reports.ErrNoSession) {
				return false, "No run has started yet.", nil
			}
			if err != nil {
				return false, "", err
			}
			return c.Passed, c.Summary + " Details: Real money page.", nil
		},
		Static: safeguards.Static{TradingMode: a.cfg.EffectiveTradingMode(), PaperBrokerActive: a.cfg.PaperBrokerActive(),
			LiveTradingEnabled: a.cfg.LiveTradingEnabled, LiveBrokerActive: a.cfg.LiveBrokerActive(), APITokenSet: a.cfg.APIToken != "",
			Loopback: a.cfg.Host == "localhost" || (host != nil && host.IsLoopback()), BackupsEnabled: a.cfg.BackupDir != "",
			AccountType: a.cfg.AccountType, DataFeed: a.cfg.AlpacaDataFeed},
		Now: a.market.Now,
		Loss: safeguards.LossDeps{
			Equity: a.engine.Equity,
			EquitySince: func(ctx context.Context, acct string, since time.Time) ([]safeguards.EquityPoint, error) {
				snaps, err := sims.Snapshots(ctx, acct, since, 5000)
				if err != nil {
					return nil, err
				}
				out := make([]safeguards.EquityPoint, 0, len(snaps))
				for _, s := range snaps {
					out = append(out, safeguards.EquityPoint{At: s.TakenAt, Equity: s.Equity})
				}
				return out, nil
			},
			OrdersSince: sims.CountOrdersSince,
			DayStart:    simulation.ExchangeDayStart,
		},
	}
	if a.paper != nil {
		d.Remote = a.paper
	}
	d.OnTrip = func(ctx context.Context, reason string) {
		// Disarm real money at once, not at the next minute check.
		if a.live != nil {
			if _, err := a.live.Disarm(ctx, reason, "auto"); err != nil {
				a.log.Error("live disarm on trip", "err", err)
			}
		}
	}
	g, err := safeguards.New(ctx, d)
	if err != nil {
		return err
	}
	a.guards = g
	a.engine.SetGuard(func(ctx context.Context, r simulation.GuardRequest) []risk.Check {
		checks := g.Guard(ctx, r)
		if a.live != nil {
			// live_armed and live_capital_cap (only with the live broker).
			checks = append(checks, a.live.GuardChecks(ctx, r.EstCost, r.Manual)...)
		}
		return checks
	})
	return nil
}

// safeguardLoop reconciles the book with the broker every minute.
func (a *App) safeguardLoop(ctx context.Context) {
	if _, err := a.guards.Reconcile(ctx); err != nil {
		a.log.Error("reconciliation", "err", err)
	}
	a.guards.Run(ctx, time.Minute)
}
