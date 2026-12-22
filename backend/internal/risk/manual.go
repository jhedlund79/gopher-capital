package risk

import (
	"fmt"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// ManualRequest is a purchase the owner asked for by hand (D-072).
type ManualRequest struct {
	Symbol      string
	Amount      money.Cents // to spend
	EstPrice    money.Cents // expected execution price incl. slippage
	QuoteUsable bool
	QuoteIssue  string
}

// CheckManual applies the basic order rules to a purchase by hand. The
// strategy's limits (positions, trades a day, money, loss, signal, stop) are
// not the owner's: their purchases have a money limit of their own, checked by
// the live lock (package live) with the other safeguards. A purchase is never
// made smaller than asked, only refused.
func (l Limits) CheckManual(s State, r ManualRequest) Decision {
	d := Decision{EstPrice: r.EstPrice, SizeScale: 1, Allowed: true}
	add := func(name string, ok bool, yes, no string) {
		c := Check{Name: name, Passed: ok, Blocking: true, Detail: yes}
		if !ok {
			c.Detail = no
		}
		d.Checks = append(d.Checks, c)
		if !ok && d.Allowed {
			d.Allowed, d.Reason = false, c.Name+": "+c.Detail
		}
	}
	add("session_running", s.SessionRunning, "trading session running", "the trading session is paused or over")
	add("market_open", s.MarketOpen, "regular session open", "the market is closed")
	add("fresh_quote", r.QuoteUsable && r.EstPrice > 0, "quote usable", "no usable current price: "+r.QuoteIssue)
	add("no_duplicate", !s.HasPosition && !s.HasOpenOrder, "not held yet", r.Symbol+" is already held or being bought")
	if r.EstPrice > 0 && r.Amount > 0 {
		d.Qty = money.SharesFor(r.Amount, r.EstPrice)
		if !l.FractionalShares {
			d.Qty -= d.Qty % money.ShareUnit
		}
		d.EstCost = money.ValueUp(r.EstPrice, d.Qty)
	}
	size := fmt.Sprintf("%s buys %s shares (smallest order %s)", r.Amount, d.Qty, l.MinOrderValue)
	add("position_size", d.Qty > 0 && r.Amount >= l.MinOrderValue, size, size)
	if !d.Allowed {
		d.Qty, d.EstCost = 0, 0
		return d
	}
	d.Reason = fmt.Sprintf("bought by hand: %s shares at ~%s", d.Qty, d.EstPrice)
	return d
}
