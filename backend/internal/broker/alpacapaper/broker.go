package alpacapaper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// API is the Alpaca paper endpoint set the broker uses (Client in
// production, replaceable in tests).
type API interface {
	Account(ctx context.Context) (Account, error)
	Positions(ctx context.Context) ([]Position, error)
	OpenOrders(ctx context.Context) ([]Order, error)
	OrderByClientID(ctx context.Context, clientID string) (Order, error)
	PlaceOrder(ctx context.Context, r OrderRequest) (Order, error)
	CancelOrder(ctx context.Context, id string) error
}

// Config configures the broker.
type Config struct {
	// Execution is the simulator's execution model; the paper broker uses
	// it only for pre-trade estimates (sizing). AccountID, Now and IsOpen
	// must be set.
	Execution sim.Config
	// UnconfirmedAfter: an order Alpaca still does not know this long
	// after it was recorded locally is marked rejected ("never reached the
	// broker"). Default 2 minutes.
	UnconfirmedAfter time.Duration
	// Stops, when set, keeps a protective stop order resting at Alpaca for
	// every open position (stops.go). nil disables broker-held stops.
	Stops StopStore
	// Sleep waits between cancel checks (replaceable in tests).
	Sleep func(ctx context.Context, d time.Duration) error
	// Name is the broker name recorded on fills and shown in the
	// dashboard: "alpaca_paper" (default) or "alpaca_live".
	Name string
}

// Broker routes orders to Alpaca paper and books the reported fills in
// the local ledger. It implements broker.Broker (and the engine's
// ExecBroker).
type Broker struct {
	api   API
	store sim.Store
	est   *sim.Broker
	cfg   Config
	mu    sync.Mutex
	// prices and quotes record the quote seen when each order was sent,
	// so its fills carry the touch they are measured against (fill
	// calibration). In memory only: a restart loses the quote, and those
	// fills are then left out of calibration.
	prices sim.PriceSource
	quotes map[string]sim.Price
}

var _ broker.Broker = (*Broker)(nil)

// New builds a paper broker for one local account.
func New(api API, store sim.Store, prices sim.PriceSource, cfg Config) (*Broker, error) {
	if api == nil {
		return nil, errors.New("alpacapaper: api required")
	}
	est, err := sim.New(store, prices, cfg.Execution)
	if err != nil {
		return nil, err
	}
	if cfg.Name == "" {
		cfg.Name = "alpaca_paper"
	}
	if cfg.UnconfirmedAfter == 0 {
		cfg.UnconfirmedAfter = 2 * time.Minute
	}
	cfg.Execution = est.Config()
	if cfg.Sleep == nil {
		cfg.Sleep = func(ctx context.Context, d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		}
	}
	return &Broker{api: api, store: store, est: est, cfg: cfg, prices: prices, quotes: map[string]sim.Price{}}, nil
}

// Name implements broker.Broker.
func (b *Broker) Name() string { return b.cfg.Name }

// Config is the execution model used for estimates.
func (b *Broker) Config() sim.Config { return b.cfg.Execution }

// EstimateBuy is the conservative price a market buy is sized at.
func (b *Broker) EstimateBuy(p sim.Price) money.Cents { return b.est.EstimateBuy(p) }

// RemoteAccount reads the Alpaca paper account (buying power, margin
// type, restrictions) for the safeguards.
func (b *Broker) RemoteAccount(ctx context.Context) (Account, error) { return b.api.Account(ctx) }

// RemotePositions reads the Alpaca paper positions.
func (b *Broker) RemotePositions(ctx context.Context) ([]Position, error) {
	return b.api.Positions(ctx)
}

// RemoteOpenOrders reads the Alpaca paper open orders.
func (b *Broker) RemoteOpenOrders(ctx context.Context) ([]Order, error) {
	return b.api.OpenOrders(ctx)
}

// ClientOrderID derives Alpaca's client_order_id from the local account
// and the engine's idempotency key (which is built from the signal or
// order id). It is deterministic, so a retry after an uncertain outcome
// reuses the same id and can never create a second order.
func ClientOrderID(accountID, key string) string {
	h := sha256.Sum256([]byte(accountID + "|" + key))
	return "mt-" + hex.EncodeToString(h[:20])
}

// Account implements broker.Broker: the local ledger (virtual session
// capital), not the Alpaca account. See RemoteAccount.
func (b *Broker) Account(ctx context.Context) (broker.Account, error) { return b.est.Account(ctx) }

// Positions implements broker.Broker (local ledger, synced from fills).
func (b *Broker) Positions(ctx context.Context) ([]broker.Position, error) {
	return b.est.Positions(ctx)
}

// Orders implements broker.Broker (local ledger).
func (b *Broker) Orders(ctx context.Context, f broker.OrderFilter) ([]broker.Order, error) {
	return b.est.Orders(ctx, f)
}

func (b *Broker) now() time.Time { return b.cfg.Execution.Now().UTC() }

func reject(reason string) func(*broker.Order) {
	return func(o *broker.Order) { o.Status, o.RejectReason = broker.StatusRejected, reason }
}

// SubmitOrder implements broker.Broker. The order is recorded locally
// first (so a crash can be recovered), then sent to Alpaca once with a
// deterministic client_order_id. If the outcome is uncertain the order is
// looked up by that id before any retry; it is resent only if Alpaca
// definitely does not have it.
func (b *Broker) SubmitOrder(ctx context.Context, r broker.OrderRequest) (broker.Order, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r.Symbol = strings.ToUpper(strings.TrimSpace(r.Symbol))
	if r.ClientOrderID == "" {
		return broker.Order{}, errors.New("client order id required")
	}
	acct := b.cfg.Execution.AccountID
	if r.Side == broker.Sell {
		// Alpaca holds the shares of a resting stop: release it first. If
		// it executed meanwhile, its fill is booked and this sell is then
		// refused locally as larger than the position.
		if err := b.releaseStop(ctx, r.Symbol); err != nil {
			return broker.Order{}, fmt.Errorf("release protective stop: %w", err)
		}
	}
	now := b.now()

	var o broker.Order
	var existing bool
	err := b.store.InTx(ctx, func(tx sim.Tx) error {
		x, ok, err := tx.OrderByClientID(ctx, acct, r.ClientOrderID)
		if err != nil || ok {
			o, existing = x, ok
			return err
		}
		o = broker.Order{
			ID: "ord_" + ClientOrderID(acct, r.ClientOrderID)[3:27], ClientOrderID: r.ClientOrderID, AccountID: acct,
			Symbol: r.Symbol, Side: r.Side, Type: r.Type, Qty: r.Qty, LimitPrice: r.LimitPrice, Status: broker.StatusAccepted,
			Intent: r.Intent, Reason: r.Reason, SignalUID: r.SignalUID, Stop: r.Stop, Target: r.Target,
			WorstPrice: r.WorstPrice, CreatedAt: now, UpdatedAt: now,
		}
		if o.Qty <= 0 {
			o.Qty = 1
			reject("quantity must be positive")(&o)
		} else if reason := b.validate(ctx, tx, o); reason != "" {
			reject(reason)(&o)
		}
		return tx.InsertOrder(ctx, o)
	})
	if err != nil {
		return broker.Order{}, err
	}
	if existing {
		if !o.Status.Final() {
			return b.refresh(ctx, o)
		}
		return o, nil
	}
	if o.Status.Final() {
		return o, nil
	}
	b.captureQuote(ctx, o)
	return b.send(ctx, o)
}

// captureQuote remembers the current two-sided quote for a new order.
// A missing quote only means its fills are not used for calibration.
func (b *Broker) captureQuote(ctx context.Context, o broker.Order) {
	if b.prices == nil {
		return
	}
	q, err := b.prices.Price(ctx, o.Symbol)
	if err != nil || q.Bid <= 0 || q.Ask <= 0 || q.Ask < q.Bid {
		return
	}
	b.quotes[o.ID] = q
}

// fillExecution builds the booked execution for a paper fill, with the
// quote captured at submit as its reference: Base is the touch (ask
// for buys, bid for sells), so the fill's slippage is the real
// difference between Alpaca's price and the quote.
func (b *Broker) fillExecution(o broker.Order, qty money.Shares, px money.Cents, now time.Time) sim.Execution {
	x := sim.Execution{Qty: qty, Price: px, Source: b.cfg.Name, At: now}
	q, ok := b.quotes[o.ID]
	if !ok {
		return x
	}
	x.Bid, x.Ask = q.Bid, q.Ask
	touch := q.Ask
	if o.Side == broker.Sell {
		touch = q.Bid
	}
	if c := money.Cents(math.Round(touch * 100)); c > 0 {
		x.Base = c
	}
	return x
}

// validate mirrors the simulator's basic order rules (long only, market
// open, no short selling) before anything is sent.
func (b *Broker) validate(ctx context.Context, tx sim.Tx, o broker.Order) string {
	switch {
	case o.Symbol == "":
		return "symbol required"
	case o.Side != broker.Buy && o.Side != broker.Sell:
		return "invalid side"
	case o.Type != broker.Market && o.Type != broker.Limit:
		return "invalid order type"
	case o.Type == broker.Limit && o.LimitPrice <= 0:
		return "limit price required"
	case o.Side == broker.Buy && o.Intent != broker.IntentEntry, o.Side == broker.Sell && o.Intent != broker.IntentExit:
		return "long-only: buys open and sells close positions"
	}
	open, err := b.cfg.Execution.IsOpen(ctx)
	if err != nil {
		return "market calendar unavailable: " + err.Error()
	}
	if !open {
		return "market is closed"
	}
	if o.Side == broker.Sell {
		pos, ok, err := tx.Position(ctx, o.AccountID, o.Symbol)
		if err != nil {
			return "load position: " + err.Error()
		}
		if !ok || pos.Qty < o.Qty {
			return "short selling is disabled: sell exceeds the position"
		}
	}
	return ""
}

func toRequest(accountID string, o broker.Order) OrderRequest {
	r := OrderRequest{Symbol: o.Symbol, Qty: formatShares(o.Qty), Side: string(o.Side), Type: string(o.Type),
		TimeInForce: "day", ClientOrderID: ClientOrderID(accountID, o.ClientOrderID)}
	if o.Type == broker.Limit {
		r.LimitPrice = fmt.Sprintf("%d.%02d", o.LimitPrice/100, o.LimitPrice%100)
	}
	return r
}

// send places the order and resolves an uncertain outcome by lookup.
func (b *Broker) send(ctx context.Context, o broker.Order) (broker.Order, error) {
	req := toRequest(o.AccountID, o)
	for attempt := 1; attempt <= 2; attempt++ {
		ro, err := b.api.PlaceOrder(ctx, req)
		if err == nil {
			return b.apply(ctx, o, ro)
		}
		var rej *RejectedError
		if errors.As(err, &rej) || errors.Is(err, ErrUncertain) {
			// A 422 can be "client_order_id must be unique"; a transport
			// error can hide an accepted order. Either way, look it up.
			found, lerr := b.api.OrderByClientID(ctx, req.ClientOrderID)
			switch {
			case lerr == nil:
				return b.apply(ctx, o, found)
			case errors.Is(lerr, ErrNotFound) && rej != nil:
				return b.finish(ctx, o, reject(rej.Error()))
			case errors.Is(lerr, ErrNotFound):
				continue // definitely not placed: safe to send again with the same id
			default:
				// Still uncertain: keep the order working locally; Process
				// resolves it by lookup and never resends.
				return o, nil
			}
		}
		if errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrNotPaper) || errors.Is(err, ErrNotLive) {
			return b.finish(ctx, o, reject(err.Error()))
		}
		return o, nil // unknown error: left for Process to resolve by lookup
	}
	return o, nil
}

// finish updates the local order with mutate (no fills).
func (b *Broker) finish(ctx context.Context, o broker.Order, mutate func(*broker.Order)) (broker.Order, error) {
	var out broker.Order
	err := b.store.InTx(ctx, func(tx sim.Tx) error {
		cur, err := tx.Order(ctx, o.ID)
		if err != nil {
			return err
		}
		mutate(&cur)
		cur.UpdatedAt = b.now()
		out = cur
		return tx.UpdateOrder(ctx, cur)
	})
	if err == nil && out.Status.Final() {
		delete(b.quotes, out.ID)
	}
	return out, err
}

// mapStatus converts Alpaca's status to the local lifecycle.
func mapStatus(s string, filled bool) (broker.OrderStatus, bool) {
	switch s {
	case "filled":
		return broker.StatusFilled, true
	case "canceled", "expired", "done_for_day", "replaced", "stopped", "suspended":
		return broker.StatusCanceled, true
	case "rejected":
		if filled {
			return broker.StatusCanceled, true
		}
		return broker.StatusRejected, true
	}
	if filled {
		return broker.StatusPartiallyFilled, false
	}
	return broker.StatusAccepted, false
}

// apply books any new fills reported by Alpaca and updates the status.
// Fills are applied as the delta between Alpaca's cumulative filled
// quantity/value and the local order's, so re-applying is a no-op.
func (b *Broker) apply(ctx context.Context, o broker.Order, ro Order) (broker.Order, error) {
	if ro.ClientOrderID != "" && ro.ClientOrderID != ClientOrderID(o.AccountID, o.ClientOrderID) {
		return o, fmt.Errorf("alpacapaper: order %s does not match client id", ro.ID)
	}
	filledQty, err := parseShares(ro.FilledQty)
	if err != nil {
		return o, err
	}
	var avg money.Cents
	if ro.FilledAvgPrice != nil && *ro.FilledAvgPrice != "" {
		if avg, err = priceCents(*ro.FilledAvgPrice, o.Side == broker.Buy); err != nil {
			return o, err
		}
	}
	now := b.now()
	var out broker.Order
	err = b.store.InTx(ctx, func(tx sim.Tx) error {
		cur, err := tx.Order(ctx, o.ID)
		if err != nil {
			return err
		}
		if cur.Status.Final() {
			out = cur
			return nil
		}
		if delta := min(filledQty, cur.Qty) - cur.FilledQty; delta > 0 && avg > 0 {
			// Price of the new part: cumulative value minus what is booked.
			total := money.ValueUp(avg, cur.FilledQty+delta)
			if cur.Side == broker.Sell {
				total = money.ValueDown(avg, cur.FilledQty+delta)
			}
			px := avg
			if cur.FilledQty > 0 {
				px = money.Cents((int64(total-cur.FilledValue)*int64(money.ShareUnit) + int64(delta)/2) / int64(delta))
				if px <= 0 {
					px = avg
				}
			}
			if err := sim.ApplyFill(ctx, tx, &cur, b.fillExecution(cur, delta, px, now)); err != nil {
				return err
			}
			if cur.Status == broker.StatusRejected { // local book refused (position smaller than sell)
				out = cur
				return nil
			}
		}
		st, final := mapStatus(ro.Status, cur.FilledQty > 0)
		if cur.FilledQty >= cur.Qty {
			st, final = broker.StatusFilled, true
		}
		if st != cur.Status || final {
			cur.Status = st
			if final && st != broker.StatusFilled && cur.RejectReason == "" {
				cur.RejectReason = "alpaca status " + ro.Status
			}
			cur.UpdatedAt = now
			if err := tx.UpdateOrder(ctx, cur); err != nil {
				return err
			}
		}
		out = cur
		return nil
	})
	if err == nil && out.Status.Final() {
		delete(b.quotes, out.ID)
	}
	return out, err
}

// refresh looks a working order up at Alpaca and books its progress. An
// order Alpaca has never seen is ended once it is older than
// UnconfirmedAfter (it was recorded locally but never reached Alpaca,
// e.g. a crash between the two); it is never resent late.
func (b *Broker) refresh(ctx context.Context, o broker.Order) (broker.Order, error) {
	ro, err := b.api.OrderByClientID(ctx, ClientOrderID(o.AccountID, o.ClientOrderID))
	if errors.Is(err, ErrNotFound) {
		if b.now().Sub(o.CreatedAt) >= b.cfg.UnconfirmedAfter {
			return b.finish(ctx, o, func(x *broker.Order) {
				if x.FilledQty > 0 {
					x.Status = broker.StatusCanceled
				} else {
					x.Status = broker.StatusRejected
				}
				x.RejectReason = "not confirmed by Alpaca paper (never placed)"
			})
		}
		return o, nil
	}
	if err != nil {
		return o, err
	}
	return b.apply(ctx, o, ro)
}

// Process implements the engine's order processing: every locally open
// order is looked up at Alpaca and its fills booked.
func (b *Broker) Process(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	open, err := b.est.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if err != nil {
		return err
	}
	var errs []error
	for _, o := range open {
		if _, err := b.refresh(ctx, o); err != nil {
			errs = append(errs, fmt.Errorf("order %s: %w", o.ID, err))
		}
	}
	if err := b.syncStops(ctx); err != nil {
		errs = append(errs, fmt.Errorf("protective stops: %w", err))
	}
	return errors.Join(errs...)
}

// CancelOrder implements broker.Broker: it asks Alpaca to cancel, then
// books the final state Alpaca reports (fills that raced the cancel are
// kept).
func (b *Broker) CancelOrder(ctx context.Context, id, reason string) (broker.Order, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var o broker.Order
	err := b.store.InTx(ctx, func(tx sim.Tx) (err error) { o, err = tx.Order(ctx, id); return })
	if err != nil {
		return broker.Order{}, err
	}
	if o.AccountID != b.cfg.Execution.AccountID {
		return broker.Order{}, broker.ErrNotFound
	}
	if o.Status.Final() {
		return o, broker.ErrFinal
	}
	cid := ClientOrderID(o.AccountID, o.ClientOrderID)
	ro, err := b.api.OrderByClientID(ctx, cid)
	if errors.Is(err, ErrNotFound) {
		return b.finish(ctx, o, func(x *broker.Order) {
			x.Status = broker.StatusCanceled
			if x.FilledQty == 0 {
				x.Status = broker.StatusRejected
			}
			x.RejectReason = reason + " (never reached Alpaca)"
		})
	}
	if err != nil {
		return o, err
	}
	if err := b.api.CancelOrder(ctx, ro.ID); err != nil && !errors.Is(err, ErrNotFound) {
		var rej *RejectedError
		if !errors.As(err, &rej) { // 422 = no longer cancelable: sync below
			return o, err
		}
	}
	if ro, err = b.api.OrderByClientID(ctx, cid); err != nil {
		return o, err
	}
	out, err := b.apply(ctx, o, ro)
	if err != nil {
		return out, err
	}
	if !out.Status.Final() {
		// pending_cancel: Process books the final state on the next tick.
		return out, nil
	}
	if out.Status == broker.StatusCanceled && strings.HasPrefix(out.RejectReason, "alpaca status") {
		out, err = b.finish(ctx, out, func(x *broker.Order) { x.RejectReason = reason })
	}
	return out, err
}
