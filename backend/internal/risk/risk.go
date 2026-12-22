// Package risk is the deterministic gate in front of every broker. It
// sizes entries and refuses any entry that would break a limit. It never
// blocks exits: reducing risk is always allowed.
package risk

import (
	"fmt"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Limits are the configured guardrails (PROJECT.md §6, experimental).
type Limits struct {
	MaxOpenPositions int           `json:"max_open_positions"`
	MaxExposure      money.Cents   `json:"max_exposure_cents"`
	MaxPositionValue money.Cents   `json:"max_position_value_cents"`
	RiskPerTradeMin  money.Cents   `json:"risk_per_trade_min_cents"` // target floor, informational (D-024)
	RiskPerTradeMax  money.Cents   `json:"risk_per_trade_max_cents"`
	DailyLossLimit   money.Cents   `json:"daily_loss_limit_cents"`
	MaxTradesPerDay  int           `json:"max_trades_per_day"`
	MaxSignalAge     time.Duration `json:"max_signal_age_ns"`
	MinPrice         float64       `json:"min_price"`
	// FractionalShares allows positions in fractions of a share (D-028);
	// otherwise quantities are rounded down to whole shares.
	FractionalShares bool `json:"fractional_shares"`
	// MinOrderValue is the smallest order allowed (Alpaca's fractional minimum is $1).
	MinOrderValue money.Cents `json:"min_order_value_cents"`

	// RisingStop moves a position's stop up behind the price (D-063): from
	// RisingStopStartR initial risks of profit it stays RisingStopDistanceR
	// below the best price. Off by default; it never lowers a stop.
	RisingStop          bool    `json:"rising_stop"`
	RisingStopStartR    float64 `json:"rising_stop_start_r"`
	RisingStopDistanceR float64 `json:"rising_stop_distance_r"`
	// LimitSimilar refuses an entry whose recent half-hour returns correlate
	// above MaxCorrelation with a stock already held (D-064). Off by default.
	LimitSimilar   bool    `json:"limit_similar"`
	MaxCorrelation float64 `json:"max_correlation"`
}

// DefaultLimits are the plan's initial values.
func DefaultLimits() Limits {
	return Limits{
		MaxOpenPositions: 2, MaxExposure: 50000, MaxPositionValue: 25000,
		RiskPerTradeMin: 300, RiskPerTradeMax: 500, DailyLossLimit: 1000, MaxTradesPerDay: 3,
		MaxSignalAge: 10 * time.Minute, MinPrice: 5, FractionalShares: true, MinOrderValue: 100,
		RisingStopStartR: 1, RisingStopDistanceR: 1, MaxCorrelation: 0.7,
	}
}

// Validate checks the limits are coherent.
func (l Limits) Validate() error {
	switch {
	case l.MaxOpenPositions < 1:
		return fmt.Errorf("max open positions must be >= 1")
	case l.MaxExposure <= 0 || l.MaxPositionValue <= 0:
		return fmt.Errorf("exposure limits must be positive")
	case l.MaxPositionValue > l.MaxExposure:
		return fmt.Errorf("max position value exceeds max exposure")
	case l.RiskPerTradeMax <= 0 || l.RiskPerTradeMin < 0 || l.RiskPerTradeMin > l.RiskPerTradeMax:
		return fmt.Errorf("risk per trade range is invalid")
	case l.DailyLossLimit <= 0:
		return fmt.Errorf("daily loss limit must be positive")
	case l.MaxTradesPerDay < 1:
		return fmt.Errorf("max trades per day must be >= 1")
	case l.RisingStop && !(l.RisingStopStartR >= 0.25 && l.RisingStopStartR <= 5 && l.RisingStopDistanceR >= 0.25 && l.RisingStopDistanceR <= 5):
		return fmt.Errorf("rising stop start and distance must be 0.25 to 5 times the initial risk")
	case l.LimitSimilar && !(l.MaxCorrelation >= 0.1 && l.MaxCorrelation <= 0.99):
		return fmt.Errorf("similar-stock correlation limit must be between 0.1 and 0.99")
	}
	return nil
}

// State is the account and market context for a decision.
type State struct {
	Now            time.Time
	SessionRunning bool
	Halted         bool
	HaltReason     string
	MarketOpen     bool
	Cash           money.Cents
	ReservedCash   money.Cents // open buy orders
	// The strategy's own positions, invested money (market value plus open
	// buy orders) and entries: stocks bought by hand are not in them (D-072).
	OpenPositions int
	Exposure      money.Cents
	TradesToday   int
	DayPnL        money.Cents // equity now − start-of-day equity
	HasPosition   bool        // in the requested symbol
	HasOpenOrder  bool        // in the requested symbol
}

// EntryRequest is a proposed long entry.
type EntryRequest struct {
	Symbol      string
	SignalTime  time.Time
	Stop        float64 // dollars
	Ask         float64 // current ask, dollars
	QuoteUsable bool
	QuoteIssue  string
	EstPrice    money.Cents // expected execution price incl. slippage
	AIAllowed   bool
	AIReason    string
	// Gates are market-context rules evaluated by other packages (market
	// regime, earnings/news). They can block an entry or shrink its size;
	// they can never enlarge it.
	Gates []Gate
}

// Gate is one market-context rule outcome. A failed blocking gate refuses
// the entry; a gate with 0 < Scale < 1 shrinks the risk and position
// budgets (the smallest scale wins). Scale 0 or >= 1 means no change.
type Gate struct {
	Check
	Scale float64 `json:"scale,omitempty"`
}

// Check is one named rule outcome.
type Check struct {
	Name     string `json:"name"`
	Passed   bool   `json:"passed"`
	Blocking bool   `json:"blocking"`
	Detail   string `json:"detail"`
}

// Decision is the result of CheckEntry.
type Decision struct {
	Allowed     bool         `json:"allowed"`
	Qty         money.Shares `json:"qty"`
	EstPrice    money.Cents  `json:"est_price_cents"`
	EstCost     money.Cents  `json:"est_cost_cents"`
	PlannedRisk money.Cents  `json:"planned_risk_cents"`
	// SizeScale is the market-context size multiplier applied (1 = full size).
	SizeScale float64 `json:"size_scale"`
	Reason    string  `json:"reason"`
	Checks    []Check `json:"checks"`
}

// CheckEntry evaluates every rule and sizes the position. Every check is
// listed, so a rejected (or accepted) entry can be explained.
func (l Limits) CheckEntry(s State, r EntryRequest) Decision {
	d := Decision{EstPrice: r.EstPrice}
	add := func(name string, ok, blocking bool, format string, a ...any) {
		d.Checks = append(d.Checks, Check{Name: name, Passed: ok, Blocking: blocking, Detail: fmt.Sprintf(format, a...)})
	}
	add("session_running", s.SessionRunning, true, "simulation session running")
	add("not_halted", !s.Halted, true, "trading not halted %s", s.HaltReason)
	add("market_open", s.MarketOpen, true, "regular session open")
	add("ai_gate", r.AIAllowed, true, "%s", r.AIReason)
	add("fresh_quote", r.QuoteUsable, true, "quote usable %s", r.QuoteIssue)
	age := s.Now.Sub(r.SignalTime)
	add("fresh_signal", l.MaxSignalAge <= 0 || age <= l.MaxSignalAge, true, "signal age %s (max %s)", age.Round(time.Second), l.MaxSignalAge)
	add("no_duplicate", !s.HasPosition && !s.HasOpenOrder, true, "no existing position or open order in %s", r.Symbol)
	add("max_open_positions", s.OpenPositions < l.MaxOpenPositions, true, "%d open (max %d)", s.OpenPositions, l.MaxOpenPositions)
	add("max_trades_per_day", s.TradesToday < l.MaxTradesPerDay, true, "%d entries today (max %d)", s.TradesToday, l.MaxTradesPerDay)
	add("daily_loss", s.DayPnL > -l.DailyLossLimit, true, "day P&L %s (shutdown at -%s)", s.DayPnL, l.DailyLossLimit)
	add("min_price", r.Ask >= l.MinPrice, true, "price %.2f (min %.2f)", r.Ask, l.MinPrice)
	scale := 1.0
	for _, g := range r.Gates {
		d.Checks = append(d.Checks, g.Check)
		if g.Scale > 0 && g.Scale < scale {
			scale = g.Scale
		}
	}
	d.SizeScale = scale

	stop := money.Down(r.Stop)
	perShare := r.EstPrice - stop
	add("valid_stop", r.Stop > 0 && perShare > 0, true, "stop %.2f below entry %s", r.Stop, r.EstPrice)

	if r.EstPrice > 0 && perShare > 0 {
		riskBudget, posBudget := l.RiskPerTradeMax, l.MaxPositionValue
		if scale < 1 {
			riskBudget = money.Cents(float64(riskBudget) * scale)
			posBudget = money.Cents(float64(posBudget) * scale)
		}
		byRisk := money.SharesFor(riskBudget, perShare)
		byPos := money.SharesFor(posBudget, r.EstPrice)
		byExp := money.SharesFor(max(l.MaxExposure-s.Exposure, 0), r.EstPrice)
		byCash := money.SharesFor(max(s.Cash-s.ReservedCash, 0), r.EstPrice)
		qty := min(byRisk, byPos, byExp, byCash)
		limiter := map[money.Shares]string{byCash: "buying power", byExp: "max exposure", byPos: "max position value", byRisk: "max risk per trade"}[qty]
		if scale < 1 && (qty == byRisk || qty == byPos) {
			limiter += fmt.Sprintf(" × %.0f%% market-context size", scale*100)
		}
		if !l.FractionalShares {
			qty -= qty % money.ShareUnit
		}
		d.Qty = max(qty, 0)
		d.EstCost = money.ValueUp(r.EstPrice, d.Qty)
		d.PlannedRisk = money.ValueUp(perShare, d.Qty)
		if l.FractionalShares {
			add("position_size", d.Qty > 0 && d.EstCost >= l.MinOrderValue, true, "%s shares ≈ %s (limited by %s; risk/share %s; min order %s)",
				d.Qty, d.EstCost, limiter, perShare, l.MinOrderValue)
		} else {
			add("position_size", d.Qty >= money.ShareUnit, true, "%s shares (whole shares only; limited by %s; risk/share %s)", d.Qty, limiter, perShare)
		}
		add("max_exposure", s.Exposure+d.EstCost <= l.MaxExposure, true, "exposure after %s (max %s)", s.Exposure+d.EstCost, l.MaxExposure)
		add("no_leverage", d.EstCost <= s.Cash-s.ReservedCash, true, "cost %s, cash available %s", d.EstCost, s.Cash-s.ReservedCash)
		add("risk_per_trade_max", d.PlannedRisk <= l.RiskPerTradeMax, true, "planned risk %s (max %s)", d.PlannedRisk, l.RiskPerTradeMax)
		add("risk_per_trade_target", d.PlannedRisk >= l.RiskPerTradeMin, false, "planned risk %s (target at least %s; informational)", d.PlannedRisk, l.RiskPerTradeMin)
	}

	d.Allowed = true
	for _, c := range d.Checks {
		if c.Blocking && !c.Passed {
			d.Allowed = false
			if d.Reason == "" {
				d.Reason = c.Name + ": " + c.Detail
			}
		}
	}
	if !d.Allowed {
		d.Qty, d.EstCost, d.PlannedRisk = 0, 0, 0
	} else {
		d.Reason = fmt.Sprintf("buy %s at ~%s, planned risk %s", d.Qty, d.EstPrice, d.PlannedRisk)
		if scale < 1 {
			d.Reason += fmt.Sprintf(" (size reduced to %.0f%% by market context)", scale*100)
		}
	}
	return d
}

// DailyLossBreached reports whether the day's loss reached the shutdown level.
func (l Limits) DailyLossBreached(dayPnL money.Cents) bool { return dayPnL <= -l.DailyLossLimit }
