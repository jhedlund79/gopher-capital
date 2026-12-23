// Package sim is the local simulated broker. It fills orders against the
// latest stored quote (or a conservative bar-based fallback), models
// spread, slippage, fees and partial fills, and keeps the whole book in
// SQLite. Submitting an order and its first fill happen in one database
// transaction, so a crash can never leave a half-applied fill, and the
// client order id makes resubmission after a restart a no-op.
package sim

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Price is what the simulator executes against.
type Price struct {
	Bid, Ask         float64
	BidSize, AskSize int64 // 0 = unknown
	Time             time.Time
	Source           string // "quote" or "bar_fallback"
}

// PriceSource supplies execution prices.
type PriceSource interface {
	Price(ctx context.Context, symbol string) (Price, error)
}

// Tx is the transactional view of the book the simulator needs.
type Tx interface {
	Account(ctx context.Context, id string) (broker.Account, error)
	UpdateAccount(ctx context.Context, a broker.Account) error
	Order(ctx context.Context, id string) (broker.Order, error)
	OrderByClientID(ctx context.Context, accountID, clientID string) (broker.Order, bool, error)
	InsertOrder(ctx context.Context, o broker.Order) error
	UpdateOrder(ctx context.Context, o broker.Order) error
	Orders(ctx context.Context, accountID string, f broker.OrderFilter) ([]broker.Order, error)
	Position(ctx context.Context, accountID, symbol string) (broker.Position, bool, error)
	Positions(ctx context.Context, accountID string) ([]broker.Position, error)
	SavePosition(ctx context.Context, p broker.Position) error
	DeletePosition(ctx context.Context, accountID, symbol string) error
	InsertFill(ctx context.Context, f broker.Fill) (int64, error)
	InsertTrade(ctx context.Context, t broker.Trade) (int64, error)
}

// Store runs fn in one database transaction.
type Store interface {
	InTx(ctx context.Context, fn func(Tx) error) error
}

// Config tunes the execution model. Defaults are conservative (D-025).
type Config struct {
	AccountID string
	// SlippageBps is applied against the trader on every fill (default 5).
	SlippageBps float64
	// MinSlippageCents per share (default 1).
	MinSlippageCents money.Cents
	// CommissionCents per order, charged on the first fill (default 0:
	// Alpaca stock trades are commission-free).
	CommissionCents money.Cents
	// SellFeeBps covers regulatory sell-side fees (SEC/FINRA), rounded up to
	// a whole cent per fill (default 0.3 bps, at least 1 cent).
	SellFeeBps float64
	// NoCosts fills at the middle price with no slippage, commission or fees
	// and ignores the costs above. Only for a backtest that asks whether a
	// strategy earns anything before costs (D-079); the engine refuses it on
	// any market but a replay.
	NoCosts bool
	// PartialFills limits each fill to the displayed size at the touch.
	PartialFills bool
	// Fractional allows fills in fractions of a share (D-028).
	Fractional bool
	// QuoteSizeShares is the number of shares per unit of quote size
	// (default 1, the conservative reading).
	QuoteSizeShares int64
	// MaxQuoteAge rejects quotes older than this for new fills (default 2m).
	MaxQuoteAge time.Duration
	// MaxFallbackAge bounds how old a bar-based fallback price may be
	// (default 15m). The engine only uses fallbacks for exits.
	MaxFallbackAge time.Duration
	Now            func() time.Time
	// IsOpen reports whether the market is in a regular session.
	IsOpen func(ctx context.Context) (bool, error)
	NewID  func() string
}

// Broker is the simulator. It implements broker.Broker.
type Broker struct {
	store  Store
	prices PriceSource
	cfg    Config
	mu     sync.Mutex
}

var _ broker.Broker = (*Broker)(nil)

// New builds a simulator for one account.
func New(store Store, prices PriceSource, cfg Config) (*Broker, error) {
	if cfg.AccountID == "" {
		return nil, errors.New("sim: account id required")
	}
	if cfg.NoCosts {
		cfg.SlippageBps, cfg.MinSlippageCents, cfg.CommissionCents, cfg.SellFeeBps = 0, 0, 0, 0
	} else {
		if cfg.SlippageBps == 0 {
			cfg.SlippageBps = 5
		}
		if cfg.MinSlippageCents == 0 {
			cfg.MinSlippageCents = 1
		}
		if cfg.SellFeeBps == 0 {
			cfg.SellFeeBps = 0.3
		}
	}
	if cfg.QuoteSizeShares == 0 {
		cfg.QuoteSizeShares = 1
	}
	if cfg.MaxQuoteAge == 0 {
		cfg.MaxQuoteAge = 2 * time.Minute
	}
	if cfg.MaxFallbackAge == 0 {
		cfg.MaxFallbackAge = 15 * time.Minute
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.IsOpen == nil {
		return nil, errors.New("sim: IsOpen required")
	}
	if cfg.NewID == nil {
		cfg.NewID = NewOrderID
	}
	return &Broker{store: store, prices: prices, cfg: cfg}, nil
}

// NewOrderID returns a random order id.
func NewOrderID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "ord_" + hex.EncodeToString(b)
}

// Name implements broker.Broker.
func (b *Broker) Name() string { return "simulator" }

// Config returns the execution model settings.
func (b *Broker) Config() Config { return b.cfg }

// Account implements broker.Broker.
func (b *Broker) Account(ctx context.Context) (broker.Account, error) {
	var a broker.Account
	err := b.store.InTx(ctx, func(tx Tx) (err error) { a, err = tx.Account(ctx, b.cfg.AccountID); return })
	return a, err
}

// Positions implements broker.Broker.
func (b *Broker) Positions(ctx context.Context) ([]broker.Position, error) {
	var ps []broker.Position
	err := b.store.InTx(ctx, func(tx Tx) (err error) { ps, err = tx.Positions(ctx, b.cfg.AccountID); return })
	return ps, err
}

// Orders implements broker.Broker.
func (b *Broker) Orders(ctx context.Context, f broker.OrderFilter) ([]broker.Order, error) {
	var os []broker.Order
	err := b.store.InTx(ctx, func(tx Tx) (err error) { os, err = tx.Orders(ctx, b.cfg.AccountID, f); return })
	return os, err
}

// SubmitOrder implements broker.Broker. The order is validated, stored and,
// if marketable, filled in the same transaction.
func (b *Broker) SubmitOrder(ctx context.Context, r broker.OrderRequest) (broker.Order, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r.Symbol = strings.ToUpper(strings.TrimSpace(r.Symbol))
	if r.ClientOrderID == "" {
		return broker.Order{}, errors.New("client order id required")
	}
	now := b.cfg.Now().UTC()
	open, openErr := b.cfg.IsOpen(ctx)
	price, priceErr := b.prices.Price(ctx, r.Symbol)

	var out broker.Order
	err := b.store.InTx(ctx, func(tx Tx) error {
		if o, ok, err := tx.OrderByClientID(ctx, b.cfg.AccountID, r.ClientOrderID); err != nil || ok {
			out = o
			return err
		}
		o := broker.Order{
			ID: b.cfg.NewID(), ClientOrderID: r.ClientOrderID, AccountID: b.cfg.AccountID, Symbol: r.Symbol,
			Side: r.Side, Type: r.Type, Qty: r.Qty, LimitPrice: r.LimitPrice, Status: broker.StatusAccepted,
			Intent: r.Intent, Reason: r.Reason, SignalUID: r.SignalUID, Stop: r.Stop, Target: r.Target,
			WorstPrice: r.WorstPrice, CreatedAt: now, UpdatedAt: now,
		}
		if o.Qty <= 0 {
			o.Qty = 1 // keep the CHECK constraint happy; the order is rejected below
			o.Status, o.RejectReason = broker.StatusRejected, "quantity must be positive"
		} else if reason := b.validate(ctx, tx, o, open, openErr, price, priceErr, now); reason != "" {
			o.Status, o.RejectReason = broker.StatusRejected, reason
		}
		if err := tx.InsertOrder(ctx, o); err != nil {
			return err
		}
		if o.Status == broker.StatusAccepted {
			if err := b.fill(ctx, tx, &o, price, now); err != nil {
				return err
			}
		}
		out = o
		return nil
	})
	return out, err
}

func (b *Broker) validate(ctx context.Context, tx Tx, o broker.Order, open bool, openErr error, p Price, pErr error, now time.Time) string {
	switch {
	case o.Symbol == "":
		return "symbol required"
	case o.Side != broker.Buy && o.Side != broker.Sell:
		return "invalid side"
	case o.Type != broker.Market && o.Type != broker.Limit:
		return "invalid order type"
	case o.Type == broker.Limit && o.LimitPrice <= 0:
		return "limit price required"
	case o.Intent != broker.IntentEntry && o.Intent != broker.IntentExit:
		return "invalid intent"
	case o.Side == broker.Buy && o.Intent != broker.IntentEntry, o.Side == broker.Sell && o.Intent != broker.IntentExit:
		return "long-only: buys open and sells close positions"
	case openErr != nil:
		return "market calendar unavailable: " + openErr.Error()
	case !open:
		return "market is closed"
	case pErr != nil:
		return "no usable price: " + pErr.Error()
	}
	if reason := b.priceProblem(p, now); reason != "" {
		return reason
	}
	others, err := tx.Orders(ctx, b.cfg.AccountID, broker.OrderFilter{Symbol: o.Symbol, OpenOnly: true})
	if err != nil {
		return "load open orders: " + err.Error()
	}
	if o.Side == broker.Sell {
		pos, ok, err := tx.Position(ctx, b.cfg.AccountID, o.Symbol)
		if err != nil {
			return "load position: " + err.Error()
		}
		held := money.Shares(0)
		if ok {
			held = pos.Qty
		}
		for _, x := range others {
			if x.Side == broker.Sell {
				held -= x.Remaining()
			}
		}
		if o.Qty > held {
			return fmt.Sprintf("short selling is disabled: sell %s exceeds %s available shares", o.Qty, held)
		}
		return ""
	}
	acct, err := tx.Account(ctx, b.cfg.AccountID)
	if err != nil {
		return "load account: " + err.Error()
	}
	reserved := money.Cents(0)
	for _, x := range others {
		if x.Side == broker.Buy {
			reserved += money.Cents(x.Remaining()) * b.buyPrice(p, x)
		}
	}
	cost := money.ValueUp(b.buyPrice(p, o), o.Qty) + b.cfg.CommissionCents
	if cost > acct.Cash-reserved {
		return fmt.Sprintf("insufficient buying power: need %s, available %s (no leverage)", cost, acct.Cash-reserved)
	}
	return ""
}

func (b *Broker) priceProblem(p Price, now time.Time) string {
	maxAge := b.cfg.MaxQuoteAge
	if p.Source != "quote" {
		maxAge = b.cfg.MaxFallbackAge
	}
	switch {
	case !(p.Bid > 0) || !(p.Ask > 0):
		return "no bid/ask"
	case p.Bid > p.Ask:
		return "crossed quote"
	case maxAge > 0 && now.Sub(p.Time) > maxAge:
		return fmt.Sprintf("price is stale (%s old)", now.Sub(p.Time).Round(time.Second))
	}
	return ""
}

// buyBase is the price a buy executes from before slippage: the ask. Prices
// round against the trader, or to the nearest cent without costs.
func (b *Broker) buyBase(p Price) money.Cents {
	if b.cfg.NoCosts {
		return money.Nearest(p.Ask)
	}
	return money.Up(p.Ask)
}

// buyPrice is the simulated execution price for a buy (ask + slippage,
// rounded up), capped at the limit price.
func (b *Broker) buyPrice(p Price, o broker.Order) money.Cents {
	base := b.buyBase(p)
	px := base
	if !b.cfg.NoCosts {
		px = money.Max(money.Up(p.Ask*(1+b.cfg.SlippageBps/10000)), base+b.cfg.MinSlippageCents)
	}
	if o.Type == broker.Limit {
		px = money.Min(px, o.LimitPrice)
	}
	return px
}

// EstimateBuy is the price a market buy would execute at now.
func (b *Broker) EstimateBuy(p Price) money.Cents {
	return b.buyPrice(p, broker.Order{Type: broker.Market})
}

// EstimateSell is the price a market sell would execute at now.
func (b *Broker) EstimateSell(p Price) money.Cents {
	return b.sellPrice(p, broker.Order{Type: broker.Market})
}

// sellBase is the price a sell executes from before slippage: the bid,
// capped by WorstPrice (a stop that was hit between polls).
func (b *Broker) sellBase(p Price, o broker.Order) money.Cents {
	base := money.Down(p.Bid)
	if b.cfg.NoCosts {
		base = money.Nearest(p.Bid)
	}
	if o.WorstPrice > 0 {
		base = money.Min(base, o.WorstPrice)
	}
	return base
}

func (b *Broker) sellPrice(p Price, o broker.Order) money.Cents {
	base := b.sellBase(p, o)
	px := base
	if !b.cfg.NoCosts {
		px = money.Min(money.Down(base.Dollars()*(1-b.cfg.SlippageBps/10000)), base-b.cfg.MinSlippageCents)
	}
	if o.Type == broker.Limit {
		px = money.Max(px, o.LimitPrice)
	}
	return money.Max(px, 1)
}

func (b *Broker) marketable(p Price, o broker.Order) bool {
	if o.Type != broker.Limit {
		return true
	}
	if o.Side == broker.Buy {
		return b.buyBase(p) <= o.LimitPrice
	}
	return b.sellBase(p, o) >= o.LimitPrice
}

// fill executes as much of o as the price allows and updates the book.
func (b *Broker) fill(ctx context.Context, tx Tx, o *broker.Order, p Price, now time.Time) error {
	if o.Status.Final() || b.priceProblem(p, now) != "" || !b.marketable(p, *o) {
		return nil
	}
	qty := o.Remaining()
	if b.cfg.PartialFills && p.Source == "quote" {
		size := p.AskSize
		if o.Side == broker.Sell {
			size = p.BidSize
		}
		if size > 0 {
			qty = min(qty, money.WholeShares(size*b.cfg.QuoteSizeShares))
		}
	}
	acct, err := tx.Account(ctx, b.cfg.AccountID)
	if err != nil {
		return err
	}
	var px, base money.Cents
	fee := money.Cents(0)
	if o.FilledQty == 0 {
		fee = b.cfg.CommissionCents
	}
	if o.Side == broker.Buy {
		px, base = b.buyPrice(p, *o), b.buyBase(p)
		if afford := money.SharesFor(acct.Cash-fee, px); qty > afford {
			qty = max(afford, 0)
			if !b.cfg.Fractional {
				qty -= qty % money.ShareUnit
			}
		}
		if qty == 0 {
			b.finishUnfilled(o, "insufficient buying power at fill", now)
			return tx.UpdateOrder(ctx, *o)
		}
	} else {
		px, base = b.sellPrice(p, *o), b.sellBase(p, *o)
		if !b.cfg.NoCosts {
			fee += money.Max(money.MulBpsUp(money.ValueDown(px, qty), b.cfg.SellFeeBps), 1)
		}
	}
	return ApplyFill(ctx, tx, o, Execution{Qty: qty, Price: px, Base: base, Fee: fee, Bid: p.Bid, Ask: p.Ask, Source: p.Source, At: now})
}

// Execution is one fill to book: from the simulator's own execution model
// or reported by an outside broker (the Alpaca paper broker).
type Execution struct {
	Qty   money.Shares
	Price money.Cents
	// Base is the price before slippage (0 = same as Price).
	Base     money.Cents
	Fee      money.Cents
	Bid, Ask float64
	Source   string
	At       time.Time
}

// ApplyFill books an execution of o in the transaction: cash, position,
// realized P&L, the closed trade when a position goes flat, the fill row
// and the order's filled totals and status. A sell larger than the
// position is refused (the order is marked rejected instead).
func ApplyFill(ctx context.Context, tx Tx, o *broker.Order, x Execution) error {
	qty, px, fee, now := x.Qty, x.Price, x.Fee, x.At
	base := x.Base
	if base == 0 {
		base = px
	}
	acct, err := tx.Account(ctx, o.AccountID)
	if err != nil {
		return err
	}
	// Buyers pay the value rounded up to a cent; sellers receive it rounded down.
	value := money.ValueDown(px, qty)
	if o.Side == broker.Buy {
		value = money.ValueUp(px, qty)
	}
	f := broker.Fill{
		OrderID: o.ID, AccountID: o.AccountID, Symbol: o.Symbol, Side: o.Side, Qty: qty, Price: px, Fee: fee,
		Slippage: money.ValueUp(absC(px-base), qty), Bid: x.Bid, Ask: x.Ask, PriceSource: x.Source, FilledAt: now,
	}

	pos, havePos, err := tx.Position(ctx, o.AccountID, o.Symbol)
	if err != nil {
		return err
	}
	if o.Side == broker.Buy {
		acct.Cash -= value + fee
		if !havePos {
			pos = broker.Position{AccountID: o.AccountID, Symbol: o.Symbol, Stop: o.Stop, Target: o.Target,
				EntryOrderID: o.ID, OpenedAt: now}
		}
		pos.Qty += qty
		pos.CostBasis += value + fee
		pos.EntryQty += qty
		pos.EntryValue += value
		pos.Fees += fee
		pos.UpdatedAt = now
		if err := tx.SavePosition(ctx, pos); err != nil {
			return err
		}
	} else {
		if !havePos || pos.Qty < qty {
			o.Status, o.RejectReason, o.UpdatedAt = broker.StatusRejected, "position smaller than sell quantity", now
			return tx.UpdateOrder(ctx, *o)
		}
		costPart := pos.CostBasis
		if qty < pos.Qty {
			costPart = money.Prorate(pos.CostBasis, qty, pos.Qty)
		}
		realized := value - fee - costPart
		acct.Cash += value - fee
		acct.Realized += realized
		pos.Qty -= qty
		pos.CostBasis -= costPart
		pos.ExitQty += qty
		pos.ExitValue += value
		pos.Fees += fee
		pos.Realized += realized
		pos.UpdatedAt = now
		if pos.Qty == 0 {
			t := broker.Trade{
				AccountID: pos.AccountID, Symbol: pos.Symbol, Qty: pos.EntryQty, EntryOrderID: pos.EntryOrderID,
				ExitOrderID: o.ID, EntryPrice: avgDollars(pos.EntryValue, pos.EntryQty),
				ExitPrice: avgDollars(pos.ExitValue, pos.ExitQty), GrossPnL: pos.ExitValue - pos.EntryValue,
				Fees: pos.Fees, NetPnL: pos.Realized, ExitReason: o.Reason, OpenedAt: pos.OpenedAt, ClosedAt: now,
			}
			if _, err := tx.InsertTrade(ctx, t); err != nil {
				return err
			}
			if err := tx.DeletePosition(ctx, pos.AccountID, pos.Symbol); err != nil {
				return err
			}
		} else if err := tx.SavePosition(ctx, pos); err != nil {
			return err
		}
	}
	acct.Fees += fee
	acct.UpdatedAt = now
	if err := tx.UpdateAccount(ctx, acct); err != nil {
		return err
	}
	if _, err := tx.InsertFill(ctx, f); err != nil {
		return err
	}
	o.FilledQty += qty
	o.FilledValue += value
	o.Fees += fee
	o.AvgFillPrice = money.Cents(math.Round(float64(o.FilledValue) / o.FilledQty.Float()))
	o.Status = broker.StatusPartiallyFilled
	if o.FilledQty == o.Qty {
		o.Status = broker.StatusFilled
	}
	o.UpdatedAt = now
	return tx.UpdateOrder(ctx, *o)
}

// finishUnfilled ends an order that cannot fill any further.
func (b *Broker) finishUnfilled(o *broker.Order, reason string, now time.Time) {
	if o.FilledQty == 0 {
		o.Status = broker.StatusRejected
	} else {
		o.Status = broker.StatusCanceled
	}
	o.RejectReason, o.UpdatedAt = reason, now
}

// Process works open orders (limit orders, partial-fill remainders) against
// current prices. Call it on every tick while the market is open.
func (b *Broker) Process(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if open, err := b.cfg.IsOpen(ctx); err != nil || !open {
		return err
	}
	open, err := b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if err != nil {
		return err
	}
	var errs []error
	for _, o := range open {
		p, err := b.prices.Price(ctx, o.Symbol)
		if err != nil {
			continue // no price now: try again next tick
		}
		now := b.cfg.Now().UTC()
		errs = append(errs, b.store.InTx(ctx, func(tx Tx) error {
			cur, err := tx.Order(ctx, o.ID)
			if err != nil {
				return err
			}
			return b.fill(ctx, tx, &cur, p, now)
		}))
	}
	return errors.Join(errs...)
}

// CancelOrder implements broker.Broker.
func (b *Broker) CancelOrder(ctx context.Context, id, reason string) (broker.Order, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out broker.Order
	err := b.store.InTx(ctx, func(tx Tx) error {
		o, err := tx.Order(ctx, id)
		if err != nil {
			return err
		}
		if o.AccountID != b.cfg.AccountID {
			return broker.ErrNotFound
		}
		if o.Status.Final() {
			out = o
			return broker.ErrFinal
		}
		o.Status, o.RejectReason, o.UpdatedAt = broker.StatusCanceled, reason, b.cfg.Now().UTC()
		out = o
		return tx.UpdateOrder(ctx, o)
	})
	return out, err
}

func absC(c money.Cents) money.Cents {
	if c < 0 {
		return -c
	}
	return c
}

func avgDollars(v money.Cents, q money.Shares) float64 {
	if q == 0 {
		return 0
	}
	return math.Round(float64(v)/q.Float()) / 100
}
