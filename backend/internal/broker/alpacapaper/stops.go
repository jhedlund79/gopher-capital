package alpacapaper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// Broker-held protective stops (D-044).
//
// The engine checks stops itself about once a minute, which protects
// nothing while the app is down, the Mac is asleep or the internet is out.
// So for every open position the broker also keeps a DAY stop (market)
// sell order resting at Alpaca for the position's quantity at its stop
// price. Fractional quantities are allowed for stop orders with DAY time
// in force. The engine's own stop logic stays as a second line.
//
// Before any other sell of a symbol, its resting stop is canceled first
// (Alpaca reserves shares for open sell orders). If a stop executes, its
// fill is booked in the local ledger as an exit order with reason
// "broker_stop".

// StopClientPrefix starts every protective stop's client_order_id, so
// reconciliation can tell them from unknown orders.
const StopClientPrefix = "mt-stop-"

// ProtectiveStop is one placed stop order.
type ProtectiveStop struct {
	ClientID     string       `json:"client_id"`
	AccountID    string       `json:"account_id"`
	Symbol       string       `json:"symbol"`
	Seq          int          `json:"seq"`
	Qty          money.Shares `json:"qty"`
	StopCents    money.Cents  `json:"stop_cents"`
	Status       string       `json:"status"` // pending | working | done
	BrokerStatus string       `json:"broker_status"`
	FilledQty    money.Shares `json:"filled_qty"`
	Note         string       `json:"note,omitempty"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

// StopStore persists protective stops.
type StopStore interface {
	ActiveStops(ctx context.Context, accountID string) ([]ProtectiveStop, error)
	NextStopSeq(ctx context.Context, accountID, symbol string) (int, error)
	SaveStop(ctx context.Context, p ProtectiveStop) error
}

// stopKey is the local order key for a stop (used when its fill is booked).
func stopKey(symbol string, seq int) string { return fmt.Sprintf("pstop|%s|%d", symbol, seq) }

// StopClientID is the Alpaca client_order_id of a protective stop.
func StopClientID(accountID, symbol string, seq int) string {
	h := sha256.Sum256([]byte(accountID + "|" + stopKey(symbol, seq)))
	return StopClientPrefix + hex.EncodeToString(h[:16])
}

func centsString(c money.Cents) string { return fmt.Sprintf("%d.%02d", c/100, c%100) }

// syncStops makes the resting stops match the local positions: places
// missing ones, replaces ones whose quantity or price is out of date,
// cancels ones whose position is gone, and books executed stops. It runs
// with b.mu held.
func (b *Broker) syncStops(ctx context.Context) error {
	if b.cfg.Stops == nil {
		return nil
	}
	acct := b.cfg.Execution.AccountID
	active, err := b.cfg.Stops.ActiveStops(ctx, acct)
	if err != nil {
		return err
	}
	var errs []error
	// First learn what happened to every active stop.
	bySymbol := map[string]ProtectiveStop{}
	for _, p := range active {
		p, err := b.refreshStop(ctx, p)
		if err != nil {
			errs = append(errs, fmt.Errorf("stop %s: %w", p.Symbol, err))
			bySymbol[p.Symbol] = p // unknown state: leave it alone this round
			continue
		}
		if p.Status != "done" {
			bySymbol[p.Symbol] = p
		}
	}
	open, err := b.cfg.Execution.IsOpen(ctx)
	if err != nil || !open {
		return errors.Join(append(errs, err)...) // DAY orders can only be placed while open
	}
	positions, err := b.est.Positions(ctx)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	working, err := b.est.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	selling := map[string]bool{}
	for _, o := range working {
		if o.Side == broker.Sell {
			selling[o.Symbol] = true
		}
	}
	held := map[string]bool{}
	for _, pos := range positions {
		held[pos.Symbol] = true
		cur, has := bySymbol[pos.Symbol]
		if selling[pos.Symbol] || pos.Stop <= 0 {
			// An exit is working (its stop was released) or no stop is set.
			if has {
				if _, err := b.releaseStopLocked(ctx, cur, "exit working"); err != nil {
					errs = append(errs, err)
				}
			}
			continue
		}
		if has && cur.Qty == pos.Qty && cur.StopCents == pos.Stop {
			continue
		}
		if has {
			done, err := b.releaseStopLocked(ctx, cur, "replaced")
			if err != nil || !done {
				if err != nil {
					errs = append(errs, err)
				}
				continue // try again next tick once the old one is final
			}
			// The old stop may have filled while being canceled.
			if p, ok, err := b.positionNow(ctx, pos.Symbol); err != nil || !ok {
				continue
			} else {
				pos = p
			}
		}
		if err := b.placeStop(ctx, pos); err != nil {
			errs = append(errs, fmt.Errorf("place stop %s: %w", pos.Symbol, err))
		}
	}
	for sym, p := range bySymbol {
		if !held[sym] {
			if _, err := b.releaseStopLocked(ctx, p, "position closed"); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (b *Broker) positionNow(ctx context.Context, symbol string) (broker.Position, bool, error) {
	var p broker.Position
	var ok bool
	err := b.store.InTx(ctx, func(tx sim.Tx) (err error) {
		p, ok, err = tx.Position(ctx, b.cfg.Execution.AccountID, symbol)
		return err
	})
	return p, ok, err
}

func (b *Broker) placeStop(ctx context.Context, pos broker.Position) error {
	acct := b.cfg.Execution.AccountID
	seq, err := b.cfg.Stops.NextStopSeq(ctx, acct, pos.Symbol)
	if err != nil {
		return err
	}
	now := b.now()
	p := ProtectiveStop{ClientID: StopClientID(acct, pos.Symbol, seq), AccountID: acct, Symbol: pos.Symbol, Seq: seq,
		Qty: pos.Qty, StopCents: pos.Stop, Status: "pending", CreatedAt: now, UpdatedAt: now}
	// Record first, so a crash between here and Alpaca is resolved by lookup.
	if err := b.cfg.Stops.SaveStop(ctx, p); err != nil {
		return err
	}
	req := OrderRequest{Symbol: pos.Symbol, Qty: formatShares(pos.Qty), Side: "sell", Type: "stop", TimeInForce: "day",
		StopPrice: centsString(pos.Stop), ClientOrderID: p.ClientID}
	ro, err := b.api.PlaceOrder(ctx, req)
	if err != nil {
		var rej *RejectedError
		found, lerr := b.api.OrderByClientID(ctx, p.ClientID)
		switch {
		case lerr == nil:
			ro = found
		case errors.Is(lerr, ErrNotFound) && errors.As(err, &rej):
			p.Status, p.Note, p.UpdatedAt = "done", "rejected: "+rej.Error(), b.now()
			_ = b.cfg.Stops.SaveStop(ctx, p)
			return err
		default:
			return err // stays pending; refreshStop resolves it by lookup
		}
	}
	p.Status, p.BrokerStatus, p.UpdatedAt = "working", ro.Status, b.now()
	return b.cfg.Stops.SaveStop(ctx, p)
}

// refreshStop reads a stop's state at Alpaca and books any execution.
func (b *Broker) refreshStop(ctx context.Context, p ProtectiveStop) (ProtectiveStop, error) {
	ro, err := b.api.OrderByClientID(ctx, p.ClientID)
	if errors.Is(err, ErrNotFound) {
		if p.Status == "pending" && b.now().Sub(p.CreatedAt) < b.cfg.UnconfirmedAfter {
			return p, nil
		}
		p.Status, p.Note, p.UpdatedAt = "done", "not found at Alpaca", b.now()
		return p, b.cfg.Stops.SaveStop(ctx, p)
	}
	if err != nil {
		return p, err
	}
	filled, err := parseShares(ro.FilledQty)
	if err != nil {
		return p, err
	}
	if filled > 0 {
		if err := b.bookStopFill(ctx, p, ro); err != nil {
			return p, err
		}
	}
	_, final := mapStatus(ro.Status, filled > 0)
	p.BrokerStatus, p.FilledQty, p.UpdatedAt = ro.Status, filled, b.now()
	if final {
		p.Status = "done"
	} else {
		p.Status = "working"
	}
	return p, b.cfg.Stops.SaveStop(ctx, p)
}

// bookStopFill records an executed stop as a local exit order and books
// the (new part of the) fill.
func (b *Broker) bookStopFill(ctx context.Context, p ProtectiveStop, ro Order) error {
	key := stopKey(p.Symbol, p.Seq)
	var local broker.Order
	err := b.store.InTx(ctx, func(tx sim.Tx) error {
		x, ok, err := tx.OrderByClientID(ctx, p.AccountID, key)
		if err != nil {
			return err
		}
		if ok {
			local = x
			return nil
		}
		now := b.now()
		local = broker.Order{ID: "ord_" + p.ClientID[len(StopClientPrefix):][:24], ClientOrderID: key, AccountID: p.AccountID,
			Symbol: p.Symbol, Side: broker.Sell, Type: broker.Market, Qty: p.Qty, Status: broker.StatusAccepted,
			Intent: broker.IntentExit, Reason: "broker_stop", WorstPrice: 0, CreatedAt: now, UpdatedAt: now}
		return tx.InsertOrder(ctx, local)
	})
	if err != nil {
		return err
	}
	// apply checks the client id: the stop's Alpaca id is its own hash.
	ro.ClientOrderID = ""
	_, err = b.apply(ctx, local, ro)
	return err
}

// releaseStopLocked cancels a resting stop and books its final state.
// done reports that Alpaca has finished with it (canceled or filled).
func (b *Broker) releaseStopLocked(ctx context.Context, p ProtectiveStop, why string) (bool, error) {
	ro, err := b.api.OrderByClientID(ctx, p.ClientID)
	if errors.Is(err, ErrNotFound) {
		p.Status, p.Note, p.UpdatedAt = "done", why+" (not at Alpaca)", b.now()
		return true, b.cfg.Stops.SaveStop(ctx, p)
	}
	if err != nil {
		return false, err
	}
	if _, final := mapStatus(ro.Status, false); !final {
		if err := b.api.CancelOrder(ctx, ro.ID); err != nil && !errors.Is(err, ErrNotFound) {
			var rej *RejectedError
			if !errors.As(err, &rej) {
				return false, err
			}
		}
	}
	// Wait briefly for the cancel to finish: a sell placed while the stop
	// still holds the shares would be refused.
	for i := 0; i < 10; i++ {
		np, err := b.refreshStop(ctx, p)
		if err != nil {
			return false, err
		}
		if np.Status == "done" {
			np.Note = why
			return true, b.cfg.Stops.SaveStop(ctx, np)
		}
		p = np
		if b.cfg.Sleep(ctx, 300*time.Millisecond) != nil {
			break
		}
	}
	return false, nil
}

// releaseStop cancels the symbol's resting stop before another sell.
func (b *Broker) releaseStop(ctx context.Context, symbol string) error {
	if b.cfg.Stops == nil {
		return nil
	}
	active, err := b.cfg.Stops.ActiveStops(ctx, b.cfg.Execution.AccountID)
	if err != nil {
		return err
	}
	for _, p := range active {
		if p.Symbol != symbol {
			continue
		}
		done, err := b.releaseStopLocked(ctx, p, "released for exit")
		if err != nil {
			return err
		}
		if !done {
			return fmt.Errorf("protective stop for %s is still being canceled", symbol)
		}
	}
	return nil
}

// Stops lists the account's active protective stops (dashboard).
func (b *Broker) Stops(ctx context.Context) ([]ProtectiveStop, error) {
	if b.cfg.Stops == nil {
		return []ProtectiveStop{}, nil
	}
	return b.cfg.Stops.ActiveStops(ctx, b.cfg.Execution.AccountID)
}

// RemoteClientID maps a local order's client key to the client_order_id
// Alpaca knows it by: protective-stop executions ("pstop|SYM|seq") use the
// stop's id, everything else ClientOrderID.
func RemoteClientID(accountID, localKey string) string {
	var sym string
	var seq int
	if strings.HasPrefix(localKey, "pstop|") {
		parts := strings.Split(localKey, "|")
		if len(parts) == 3 {
			sym = parts[1]
			if n, err := strconv.Atoi(parts[2]); err == nil {
				seq = n
			}
		}
		if sym != "" && seq > 0 {
			return StopClientID(accountID, sym, seq)
		}
	}
	return ClientOrderID(accountID, localKey)
}
