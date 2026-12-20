// Package broker defines the order-execution boundary. The first
// implementation is the local simulator (broker/sim). A paper (and, only
// with Jason's explicit authorization, live) Alpaca broker can implement
// the same interface later (D-018); every implementation sits behind the
// risk engine, which callers must consult before SubmitOrder.
package broker

import (
	"context"
	"errors"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// Side of an order.
type Side string

// Order sides. Short selling is not supported: a sell can only reduce a long.
const (
	Buy  Side = "buy"
	Sell Side = "sell"
)

// OrderType is market or limit.
type OrderType string

// Order types.
const (
	Market OrderType = "market"
	Limit  OrderType = "limit"
)

// OrderStatus is the lifecycle state of an order.
type OrderStatus string

// Order statuses. accepted → partially_filled → filled, or → canceled /
// rejected. filled, canceled and rejected are final.
const (
	StatusAccepted        OrderStatus = "accepted"
	StatusPartiallyFilled OrderStatus = "partially_filled"
	StatusFilled          OrderStatus = "filled"
	StatusCanceled        OrderStatus = "canceled"
	StatusRejected        OrderStatus = "rejected"
)

// Final reports whether no further fills can happen.
func (s OrderStatus) Final() bool {
	return s == StatusFilled || s == StatusCanceled || s == StatusRejected
}

// Intent says why an order exists.
type Intent string

// Order intents.
const (
	IntentEntry Intent = "entry"
	IntentExit  Intent = "exit"
)

// OrderRequest asks the broker for an order. ClientOrderID makes
// submission idempotent: submitting the same id again returns the existing
// order instead of creating a second one.
type OrderRequest struct {
	ClientOrderID string
	Symbol        string
	Side          Side
	Type          OrderType
	Qty           money.Shares
	LimitPrice    money.Cents // limit orders only
	Intent        Intent
	Reason        string // signal, stop, target, end_of_day, daily_loss, emergency, ...
	SignalUID     string
	// Stop and Target are carried onto the position opened by an entry.
	Stop   money.Cents
	Target money.Cents
	// WorstPrice, for a sell, caps the simulated execution base price: the
	// fill is at most this price (before slippage). Used to model a stop that
	// was hit between polls (D-025). Zero means no cap.
	WorstPrice money.Cents
}

// Order is an order and its lifecycle.
type Order struct {
	ID            string       `json:"id"`
	ClientOrderID string       `json:"client_order_id"`
	AccountID     string       `json:"account_id"`
	Symbol        string       `json:"symbol"`
	Side          Side         `json:"side"`
	Type          OrderType    `json:"type"`
	Qty           money.Shares `json:"qty"`
	FilledQty     money.Shares `json:"filled_qty"`
	LimitPrice    money.Cents  `json:"limit_price_cents,omitempty"`
	AvgFillPrice  money.Cents  `json:"avg_fill_price_cents"`
	FilledValue   money.Cents  `json:"filled_value_cents"`
	Fees          money.Cents  `json:"fees_cents"`
	Status        OrderStatus  `json:"status"`
	RejectReason  string       `json:"reject_reason,omitempty"`
	Intent        Intent       `json:"intent"`
	Reason        string       `json:"reason"`
	SignalUID     string       `json:"signal_uid,omitempty"`
	Stop          money.Cents  `json:"stop_cents,omitempty"`
	Target        money.Cents  `json:"target_cents,omitempty"`
	WorstPrice    money.Cents  `json:"worst_price_cents,omitempty"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

// Remaining is the unfilled quantity.
func (o Order) Remaining() money.Shares { return o.Qty - o.FilledQty }

// Fill is one execution of (part of) an order.
type Fill struct {
	ID          int64        `json:"id"`
	OrderID     string       `json:"order_id"`
	AccountID   string       `json:"account_id"`
	Symbol      string       `json:"symbol"`
	Side        Side         `json:"side"`
	Qty         money.Shares `json:"qty"`
	Price       money.Cents  `json:"price_cents"`
	Fee         money.Cents  `json:"fee_cents"`
	Slippage    money.Cents  `json:"slippage_cents"` // total cost of slippage vs. the base price
	Bid         float64      `json:"bid"`
	Ask         float64      `json:"ask"`
	PriceSource string       `json:"price_source"` // quote or bar_fallback
	FilledAt    time.Time    `json:"filled_at"`
}

// Position is an open long position.
type Position struct {
	AccountID    string       `json:"account_id"`
	Symbol       string       `json:"symbol"`
	Qty          money.Shares `json:"qty"`
	CostBasis    money.Cents  `json:"cost_basis_cents"` // remaining cost incl. entry fees
	Stop         money.Cents  `json:"stop_cents,omitempty"`
	Target       money.Cents  `json:"target_cents,omitempty"`
	EntryOrderID string       `json:"entry_order_id"`
	OpenedAt     time.Time    `json:"opened_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
	// Lifetime totals used to build the Trade when the position closes.
	EntryQty   money.Shares `json:"entry_qty"`
	EntryValue money.Cents  `json:"entry_value_cents"`
	ExitQty    money.Shares `json:"exit_qty"`
	ExitValue  money.Cents  `json:"exit_value_cents"`
	Fees       money.Cents  `json:"fees_cents"`
	Realized   money.Cents  `json:"realized_pnl_cents"`
}

// AvgCost is the average cost per share (cents, rounded).
func (p Position) AvgCost() float64 {
	if p.Qty == 0 {
		return 0
	}
	return float64(p.CostBasis) / p.Qty.Float()
}

// Trade is a closed round trip.
type Trade struct {
	ID           int64        `json:"id"`
	AccountID    string       `json:"account_id"`
	Symbol       string       `json:"symbol"`
	Qty          money.Shares `json:"qty"`
	EntryOrderID string       `json:"entry_order_id"`
	ExitOrderID  string       `json:"exit_order_id"`
	EntryPrice   float64      `json:"entry_price"` // average, dollars
	ExitPrice    float64      `json:"exit_price"`
	GrossPnL     money.Cents  `json:"gross_pnl_cents"`
	Fees         money.Cents  `json:"fees_cents"`
	NetPnL       money.Cents  `json:"net_pnl_cents"`
	ExitReason   string       `json:"exit_reason"`
	OpenedAt     time.Time    `json:"opened_at"`
	ClosedAt     time.Time    `json:"closed_at"`
	// Strategy is the ID of the strategy whose signal opened the position
	// (derived from the entry order's signal UID when trades are loaded).
	Strategy string `json:"strategy,omitempty"`
}

// Account is the cash side of the book.
type Account struct {
	ID           string      `json:"id"`
	SessionID    string      `json:"session_id"`
	StartingCash money.Cents `json:"starting_cash_cents"`
	Cash         money.Cents `json:"cash_cents"`
	Realized     money.Cents `json:"realized_pnl_cents"`
	Fees         money.Cents `json:"fees_cents"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
}

// OrderFilter selects orders. Zero values mean "any".
type OrderFilter struct {
	Symbol   string
	OpenOnly bool
	Since    time.Time
	Limit    int
}

// Broker executes orders for one account.
type Broker interface {
	Name() string
	Account(ctx context.Context) (Account, error)
	// SubmitOrder is idempotent on ClientOrderID. A rejected order is
	// returned with StatusRejected and a nil error; errors mean the request
	// could not be processed at all.
	SubmitOrder(ctx context.Context, r OrderRequest) (Order, error)
	CancelOrder(ctx context.Context, orderID, reason string) (Order, error)
	Orders(ctx context.Context, f OrderFilter) ([]Order, error)
	Positions(ctx context.Context) ([]Position, error)
}

// Errors.
var (
	ErrNotFound = errors.New("not found")
	ErrFinal    = errors.New("order is already final")
)
