package risk

import (
	"fmt"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// ManualRequest is a purchase the owner asked for by hand (D-072).
type ManualRequest struct {
	Symbol      string
	Amount      money.Cents // to spend
	EstPrice    money.Cents // expected execution price incl. slippage
	QuoteUsable bool
	QuoteIssue  string
}

// CheckManual applies the account's limits to a purchase by hand. The rules
// about a strategy's signal (its age, the AI, a stop and the risk per trade,
// market context, minimum price) do not apply: the owner decided. It is never
// made smaller than asked, only refused.
func (l Limits) CheckManual(s State, r ManualRequest) Decision {
	d := Decision{EstPrice: r.EstPrice, SizeScale: 1, Allowed: true}
	add := func(name string, ok bool, format string, a ...any) {
		c := Check{Name: name, Passed: ok, Blocking: true, Detail: fmt.Sprintf(format, a...)}
		d.Checks = append(d.Checks, c)
		if !ok && d.Allowed {
			d.Allowed, d.Reason = false, c.Name+": "+c.Detail
		}
	}
	yesNo := func(ok bool, yes, no string) string {
		if ok {
			return yes
		}
		return no
	}
	add("session_running", s.SessionRunning, "%s", yesNo(s.SessionRunning, "trading session running", "the trading session is paused or over"))
	add("not_halted", !s.Halted, "%s", yesNo(!s.Halted, "trading not halted", "trading is halted today: "+s.HaltReason))
	add("market_open", s.MarketOpen, "%s", yesNo(s.MarketOpen, "regular session open", "the market is closed"))
	add("fresh_quote", r.QuoteUsable && r.EstPrice > 0, "%s", yesNo(r.QuoteUsable, "quote usable", "no usable current price: "+r.QuoteIssue))
	held := s.HasPosition || s.HasOpenOrder
	add("no_duplicate", !held, "%s", yesNo(!held, "not held yet", r.Symbol+" is already held or being bought"))
	add("max_open_positions", s.OpenPositions < l.MaxOpenPositions, "%d positions open (max %d)", s.OpenPositions, l.MaxOpenPositions)
	add("max_trades_per_day", s.TradesToday < l.MaxTradesPerDay, "%d purchases today (max %d)", s.TradesToday, l.MaxTradesPerDay)
	add("daily_loss", s.DayPnL > -l.DailyLossLimit, "day P&L %s (shutdown at -%s)", s.DayPnL, l.DailyLossLimit)
	if r.EstPrice > 0 && r.Amount > 0 {
		d.Qty = money.SharesFor(r.Amount, r.EstPrice)
		if !l.FractionalShares {
			d.Qty -= d.Qty % money.ShareUnit
		}
		d.EstCost = money.ValueUp(r.EstPrice, d.Qty)
	}
	add("position_size", d.Qty > 0 && r.Amount >= l.MinOrderValue, "%s buys %s shares (smallest order %s)", r.Amount, d.Qty, l.MinOrderValue)
	add("max_position_value", d.EstCost <= l.MaxPositionValue, "%s in one stock (max %s)", d.EstCost, l.MaxPositionValue)
	add("max_exposure", s.Exposure+d.EstCost <= l.MaxExposure, "%s invested after this (max %s)", s.Exposure+d.EstCost, l.MaxExposure)
	free := s.Cash - s.ReservedCash
	add("no_leverage", d.EstCost <= free, "cost %s, cash available %s", d.EstCost, free)
	if !d.Allowed {
		d.Qty, d.EstCost = 0, 0
		return d
	}
	d.Reason = fmt.Sprintf("bought by hand: %s shares at ~%s", d.Qty, d.EstPrice)
	return d
}
