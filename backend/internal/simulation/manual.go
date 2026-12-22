package simulation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
)

// Stocks the owner buys by hand (D-072). They go through the same broker,
// book and safeguards as the strategy's entries, but the strategy leaves them
// alone: no stop, target, end-of-day or daily-loss exit. Only the owner's
// sale and an emergency stop (also the one a loss limit triggers) sell them.

// ManualPrefix starts the signal UID of every purchase by hand.
const ManualPrefix = "manual|"

const emergencyNote = "emergency stop: "

// ManualBuy buys a dollar amount at market. id makes it idempotent: the same
// id again returns the first order and never sends a second one.
func (e *Engine) ManualBuy(ctx context.Context, id, symbol string, amount money.Cents) SignalOutcome {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.cfg.ManualOrders {
		return SignalOutcome{Status: "ignored", Reason: "buying by hand is only for the live account"}
	}
	if e.session == nil {
		return SignalOutcome{Status: "ignored", Reason: "no trading session is running: start one first"}
	}
	fail := func(err error) SignalOutcome { return SignalOutcome{Status: "error", Reason: err.Error()} }
	uid := ManualPrefix + id
	var earlier broker.Order
	var sent bool
	if err := e.store.InTx(ctx, func(tx sim.Tx) (err error) {
		earlier, sent, err = tx.OrderByClientID(ctx, e.acct, "entry|"+uid)
		return err
	}); err != nil {
		return fail(err)
	}
	if sent {
		if earlier.Symbol != symbol {
			return SignalOutcome{Status: "ignored", Reason: "this request was already used for " + earlier.Symbol}
		}
		return orderOutcome(earlier, "already sent")
	}
	st, openBuys, err := e.entryState(ctx, symbol)
	if err != nil {
		return fail(err)
	}
	q, usable, issue := e.pricer.Quote(ctx, symbol)
	req := risk.ManualRequest{Symbol: symbol, Amount: amount, QuoteUsable: usable, QuoteIssue: issue}
	if usable {
		req.EstPrice = e.b.EstimateBuy(q)
	}
	d := e.cfg.Limits.CheckManual(st, req)
	if d.Allowed {
		e.guard(ctx, &d, GuardRequest{AccountID: e.acct, Symbol: symbol, Qty: d.Qty, EstPrice: d.EstPrice,
			EstCost: d.EstCost, Quote: q, QuoteOK: usable, Now: st.Now, OpenBuys: openBuys})
	}
	if !d.Allowed {
		e.event(ctx, "entry_rejected", symbol, uid, true, d.Reason, map[string]any{"checks": d.Checks})
		return SignalOutcome{Status: "rejected_risk", Reason: d.Reason, Decision: &d}
	}
	o, err := e.b.SubmitOrder(ctx, broker.OrderRequest{ClientOrderID: "entry|" + uid, Symbol: symbol, Side: broker.Buy,
		Type: broker.Market, Qty: d.Qty, Intent: broker.IntentEntry, Reason: "manual", SignalUID: uid})
	if err != nil {
		return fail(err)
	}
	if o.Status == broker.StatusRejected {
		e.event(ctx, "order_rejected", symbol, uid, true, o.RejectReason, map[string]any{"order_id": o.ID})
	} else {
		e.log.Info("bought by hand", "symbol", o.Symbol, "qty", o.Qty, "filled", o.FilledQty)
		e.event(ctx, "entry_accepted", symbol, uid, false, d.Reason, map[string]any{"checks": d.Checks, "order_id": o.ID, "est_cost_cents": d.EstCost})
		e.lastSnapshot = time.Time{}
	}
	out := orderOutcome(o, d.Reason)
	out.Decision = &d
	return out
}

func orderOutcome(o broker.Order, reason string) SignalOutcome {
	if o.Status == broker.StatusRejected {
		return SignalOutcome{Status: "order_rejected", Reason: o.RejectReason, Order: &o}
	}
	return SignalOutcome{Status: "order_submitted", Reason: reason, Order: &o}
}

// ManualSell sells everything of a stock that was bought by hand. Like every
// exit it is never held back by the safeguards.
func (e *Engine) ManualSell(ctx context.Context, symbol string) SignalOutcome {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return SignalOutcome{Status: "ignored", Reason: "no trading session is running"}
	}
	fail := func(err error) SignalOutcome { return SignalOutcome{Status: "error", Reason: err.Error()} }
	find := func() (p broker.Position, ok bool, err error) {
		ps, err := e.b.Positions(ctx)
		for _, p := range ps {
			if p.Symbol == symbol && e.isManual(ctx, p) {
				return p, true, err
			}
		}
		return p, false, err
	}
	if _, ok, err := find(); err != nil {
		return fail(err)
	} else if !ok {
		return SignalOutcome{Status: "ignored", Reason: "you hold no " + symbol + " bought by hand"}
	}
	if open, err := e.isOpen(ctx); err != nil {
		return fail(err)
	} else if !open {
		return SignalOutcome{Status: "ignored", Reason: "the market is closed"}
	}
	// The rest of a purchase still being filled is not wanted any more.
	e.cancelOpen(ctx, "sold by hand", func(o broker.Order) bool { return o.Symbol == symbol && o.Intent == broker.IntentEntry })
	p, ok, err := find()
	if err != nil {
		return fail(err)
	}
	if !ok {
		return SignalOutcome{Status: "ignored", Reason: symbol + " is already sold"}
	}
	o, err := e.exit(ctx, p, "manual", 0)
	if err != nil {
		return fail(err)
	}
	if o == nil {
		return SignalOutcome{Status: "order_submitted", Reason: "a sale of " + symbol + " is already working"}
	}
	return orderOutcome(*o, "sale sent")
}

// manualOrder tells whether an order is a purchase by hand.
func manualOrder(o broker.Order) bool { return strings.HasPrefix(o.SignalUID, ManualPrefix) }

// isManual tells whether a position was bought by hand.
func (e *Engine) isManual(ctx context.Context, p broker.Position) bool {
	if m, ok := e.manual[p.EntryOrderID]; ok {
		return m
	}
	var o broker.Order
	if err := e.store.InTx(ctx, func(tx sim.Tx) (err error) { o, err = tx.Order(ctx, p.EntryOrderID); return }); err != nil {
		if !errors.Is(err, broker.ErrNotFound) && e.manualErr != p.EntryOrderID { // once, not on every refresh
			e.manualErr = p.EntryOrderID
			e.log.Error("load entry order", "order", p.EntryOrderID, "err", err)
		}
		return p.Stop <= 0 // a strategy's position always has a stop
	}
	if e.manual == nil {
		e.manual = map[string]bool{}
	}
	m := manualOrder(o)
	e.manual[p.EntryOrderID] = m
	return m
}

// day is the day's risk state and the strategy's result so far today, which
// the daily loss limit looks at. The start-of-day equity leaves out whatever
// stocks bought by hand have made or lost, so they neither trip the limit nor
// hide the strategy's losses (D-072). The weekly and drop-from-peak limits
// (package safeguards) still cover the whole account.
func (e *Engine) day(ctx context.Context, v Valuation, now time.Time) (DailyState, money.Cents, error) {
	byHand, err := e.store.ManualRealized(ctx, e.acct)
	if err != nil {
		return DailyState{}, 0, err
	}
	for _, p := range v.Positions {
		if p.Manual {
			byHand += p.Realized + p.Unrealized
		}
	}
	own := v.Equity - byHand
	d, err := e.store.EnsureDailyState(ctx, e.acct, market.ExchangeDate(now), own, now)
	return d, own - d.StartEquity, err
}

// emergency tells whether an emergency stop is in force. One pressed while
// the market was closed sells at the next open.
func (e *Engine) emergency() bool {
	return e.session.Status == StatusPaused && strings.HasPrefix(e.session.Notes, emergencyNote)
}

// entryState is the risk state for an entry, with the broker's latest fills.
func (e *Engine) entryState(ctx context.Context, symbol string) (risk.State, []OpenBuy, error) {
	st, openBuys, err := e.riskState(ctx, symbol)
	if err != nil || len(openBuys) == 0 || !st.MarketOpen || e.b.Name() == "simulator" {
		return st, openBuys, err
	}
	// Book what the broker has filled meanwhile, so the guard does not
	// count a buy as open that the account already shows. On an error it
	// does count it, which can only refuse the entry.
	if err := e.b.Process(ctx); err != nil {
		e.log.Error("process orders", "err", err)
	}
	return e.riskState(ctx, symbol)
}

// guard adds the pre-trade safeguards to a decision; a failed one refuses it.
func (e *Engine) guard(ctx context.Context, d *risk.Decision, r GuardRequest) {
	if e.cfg.Guard == nil {
		return
	}
	checks := e.cfg.Guard(ctx, r)
	d.Checks = append(d.Checks, checks...)
	for _, c := range checks {
		if c.Blocking && !c.Passed {
			d.Allowed, d.Reason = false, fmt.Sprintf("safeguard %s: %s", c.Name, c.Detail)
			d.Qty, d.EstCost, d.PlannedRisk = 0, 0, 0
			return
		}
	}
}
