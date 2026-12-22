package live

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Gate wraps the live Alpaca client. Reads and cancels pass through.
// PlaceOrder:
//   - dry run: nothing is sent; the order is logged, audited and refused
//     as "dry run: not sent";
//   - a buy (every buy opens or adds to a long position) needs live
//     trading armed, no tripwire set, and room under its money limit
//     (checked here again, whatever path the order came from);
//   - a sell (exit or protective stop) always goes through, so disarming
//     never traps a position.
type Gate struct {
	inner alpacapaper.API
	m     *Manager
	log   *slog.Logger
}

var _ alpacapaper.API = (*Gate)(nil)

// NewGate wraps the live client.
func NewGate(inner alpacapaper.API, m *Manager, log *slog.Logger) *Gate {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Gate{inner: inner, m: m, log: log}
}

// DryRunMessage is the rejection reason of every dry-run order.
const DryRunMessage = "dry run: not sent (LIVE_DRY_RUN=true)"

// PlaceOrder implements alpacapaper.API.
func (g *Gate) PlaceOrder(ctx context.Context, r alpacapaper.OrderRequest) (alpacapaper.Order, error) {
	if g.m.d.Config.DryRun || !g.m.d.Config.Active {
		g.m.recordDryRun(ctx, r)
		g.log.Warn("LIVE DRY RUN: order not sent", "symbol", r.Symbol, "side", r.Side, "type", r.Type, "qty", r.Qty,
			"limit_price", r.LimitPrice, "stop_price", r.StopPrice, "client_order_id", r.ClientOrderID)
		return alpacapaper.Order{}, &alpacapaper.RejectedError{Message: DryRunMessage}
	}
	if r.Side != "sell" {
		if ok, why := g.m.entryAllowed(ctx); !ok {
			g.log.Warn("live entry refused", "symbol", r.Symbol, "reason", why)
			return alpacapaper.Order{}, &alpacapaper.RejectedError{Message: why}
		}
		if ok, why := g.buyWithinCap(ctx, r); !ok {
			g.log.Warn("live entry refused: money limit", "symbol", r.Symbol, "reason", why)
			return alpacapaper.Order{}, &alpacapaper.RejectedError{Message: "money limit: " + why}
		}
	}
	g.log.Warn("LIVE ORDER: sending to the real-money account", "symbol", r.Symbol, "side", r.Side, "type", r.Type, "qty", r.Qty,
		"client_order_id", r.ClientOrderID)
	return g.inner.PlaceOrder(ctx, r)
}

func (g *Gate) buyWithinCap(ctx context.Context, r alpacapaper.OrderRequest) (bool, string) {
	qty, err := alpacapaper.ParseShares(r.Qty)
	if err != nil || qty <= 0 {
		return false, fmt.Sprintf("unreadable quantity %q", r.Qty)
	}
	var limit *string
	if r.LimitPrice != "" {
		limit = &r.LimitPrice
	}
	px, err := g.m.orderPrice(ctx, r.Symbol, limit)
	if err != nil {
		return false, err.Error() + " (fail closed)"
	}
	// The order is in the local book already, so its symbol tells whose it is.
	manual, err := g.m.manualSymbols(ctx)
	if err != nil {
		return false, err.Error() + " (fail closed)"
	}
	return g.m.capCheck(ctx, money.ValueUp(px, qty), manual[r.Symbol])
}

// Account implements alpacapaper.API.
func (g *Gate) Account(ctx context.Context) (alpacapaper.Account, error) { return g.inner.Account(ctx) }

// Positions implements alpacapaper.API.
func (g *Gate) Positions(ctx context.Context) ([]alpacapaper.Position, error) {
	return g.inner.Positions(ctx)
}

// OpenOrders implements alpacapaper.API.
func (g *Gate) OpenOrders(ctx context.Context) ([]alpacapaper.Order, error) {
	return g.inner.OpenOrders(ctx)
}

// OrderByClientID implements alpacapaper.API.
func (g *Gate) OrderByClientID(ctx context.Context, id string) (alpacapaper.Order, error) {
	return g.inner.OrderByClientID(ctx, id)
}

// CancelOrder implements alpacapaper.API. Cancelling is always allowed.
func (g *Gate) CancelOrder(ctx context.Context, id string) error { return g.inner.CancelOrder(ctx, id) }
