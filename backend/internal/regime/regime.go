// Package regime classifies the broad market as risk_on, neutral or
// risk_off from index ETF bars (SPY, optionally QQQ): the price against its
// 20- and 50-day EMAs plus today's intraday drawdown. It is deterministic
// and uses only bars that had completed by the evaluation time, so the same
// function drives the live simulation and backtests. The result becomes a
// risk-engine gate that can block or shrink new entries; it never affects
// exits.
package regime

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/indicators"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
)

// Level is the market regime.
type Level string

// Regime levels.
const (
	RiskOn  Level = "risk_on"
	Neutral Level = "neutral"
	RiskOff Level = "risk_off"
	Unknown Level = "unknown" // not enough data
)

func (l Level) severity() int {
	switch l {
	case RiskOff:
		return 3
	case Neutral:
		return 2
	case RiskOn:
		return 1
	}
	return 0
}

// Action is what a risk_off regime does to new entries.
const (
	ActionBlock  = "block"
	ActionShrink = "shrink"
)

// DailyTimeframe is the bar size used for the trend EMAs.
const DailyTimeframe market.Timeframe = "1Day"

// Config holds the toggle and thresholds (dashboard Settings).
type Config struct {
	Enabled bool `json:"enabled"`
	// Symbols are the index ETFs to read; the worst regime wins.
	Symbols []string `json:"symbols"`
	FastEMA int      `json:"fast_ema"`
	SlowEMA int      `json:"slow_ema"`
	// RiskOffDrawdownPct: an intraday drop of at least this much from the
	// higher of the previous close and today's high is risk_off.
	RiskOffDrawdownPct float64 `json:"risk_off_drawdown_pct"`
	// CautionDrawdownPct: a smaller drop that downgrades risk_on to neutral.
	CautionDrawdownPct float64 `json:"caution_drawdown_pct"`
	// RiskOffAction is "block" (no new entries) or "shrink".
	RiskOffAction  string `json:"risk_off_action"`
	RiskOffSizePct int    `json:"risk_off_size_pct"` // used when RiskOffAction is shrink
	NeutralSizePct int    `json:"neutral_size_pct"`  // 100 = full size
}

// DefaultConfig is on, SPY only, 20/50 EMA, block on risk_off.
func DefaultConfig() Config {
	return Config{Enabled: true, Symbols: []string{"SPY"}, FastEMA: 20, SlowEMA: 50, RiskOffDrawdownPct: 1.5,
		CautionDrawdownPct: 0.75, RiskOffAction: ActionBlock, RiskOffSizePct: 50, NeutralSizePct: 100}
}

// Validate checks the thresholds.
func (c Config) Validate() error {
	var errs []error
	if len(c.Symbols) == 0 || len(c.Symbols) > 2 {
		errs = append(errs, errors.New("regime: choose SPY and optionally QQQ"))
	}
	for _, s := range c.Symbols {
		if s != "SPY" && s != "QQQ" {
			errs = append(errs, fmt.Errorf("regime: symbol %q not supported (SPY or QQQ)", s))
		}
	}
	if c.FastEMA < 2 || c.SlowEMA > 200 || c.FastEMA >= c.SlowEMA {
		errs = append(errs, errors.New("regime: EMAs must satisfy 2 <= fast < slow <= 200"))
	}
	if c.RiskOffDrawdownPct <= 0 || c.RiskOffDrawdownPct > 10 || c.CautionDrawdownPct <= 0 || c.CautionDrawdownPct > c.RiskOffDrawdownPct {
		errs = append(errs, errors.New("regime: drawdowns must satisfy 0 < caution <= risk-off <= 10%"))
	}
	if c.RiskOffAction != ActionBlock && c.RiskOffAction != ActionShrink {
		errs = append(errs, errors.New("regime: risk-off action must be block or shrink"))
	}
	if c.RiskOffSizePct < 10 || c.RiskOffSizePct > 100 || c.NeutralSizePct < 10 || c.NeutralSizePct > 100 {
		errs = append(errs, errors.New("regime: size percentages must be between 10 and 100"))
	}
	return errors.Join(errs...)
}

// Normalize upper-cases and de-duplicates symbols.
func (c *Config) Normalize() {
	var out []string
	for _, s := range c.Symbols {
		s = strings.ToUpper(strings.TrimSpace(s))
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	c.Symbols = out
}

// Reading is one index ETF's state.
type Reading struct {
	Symbol      string   `json:"symbol"`
	Level       Level    `json:"level"`
	Price       float64  `json:"price"`
	PriceSource string   `json:"price_source"` // intraday | previous_close
	EMAFast     float64  `json:"ema_fast"`
	EMASlow     float64  `json:"ema_slow"`
	PrevClose   float64  `json:"prev_close"`
	DayHigh     float64  `json:"day_high"`
	DrawdownPct float64  `json:"drawdown_pct"` // <= 0
	DailyBars   int      `json:"daily_bars"`
	Reasons     []string `json:"reasons"`
}

// Regime is the combined classification.
type Regime struct {
	Level    Level     `json:"level"`
	Enabled  bool      `json:"enabled"`
	AsOf     time.Time `json:"as_of"`
	Summary  string    `json:"summary"`
	Effect   string    `json:"effect"` // what it does to new entries
	SizePct  int       `json:"size_pct"`
	Blocks   bool      `json:"blocks_entries"`
	Readings []Reading `json:"readings"`
}

// Input is the data for one symbol: prior sessions' daily bars (oldest
// first) and today's completed intraday bars.
type Input struct {
	Symbol   string
	Daily    []market.Bar
	Intraday []market.Bar
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// Classify computes one symbol's reading.
func Classify(c Config, in Input) Reading {
	r := Reading{Symbol: in.Symbol, DailyBars: len(in.Daily), Level: Unknown, Reasons: []string{}}
	if len(in.Daily) < c.SlowEMA {
		r.Reasons = append(r.Reasons, fmt.Sprintf("only %d daily bars stored (need %d for the %d-day EMA)", len(in.Daily), c.SlowEMA, c.SlowEMA))
		return r
	}
	closes := indicators.Closes(in.Daily)
	r.EMAFast, r.EMASlow = round2(indicators.Last(indicators.EMA(closes, c.FastEMA))), round2(indicators.Last(indicators.EMA(closes, c.SlowEMA)))
	r.PrevClose = closes[len(closes)-1]
	r.Price, r.PriceSource = r.PrevClose, "previous_close"
	ref := r.PrevClose
	if n := len(in.Intraday); n > 0 {
		r.Price, r.PriceSource = in.Intraday[n-1].Close, "intraday"
		for _, b := range in.Intraday {
			r.DayHigh = max(r.DayHigh, b.High)
		}
		ref = max(ref, r.DayHigh)
	}
	if ref > 0 {
		r.DrawdownPct = round2(math.Min(0, (r.Price/ref-1)*100))
	}
	belowFast, belowSlow := r.Price < r.EMAFast, r.Price < r.EMASlow
	pos := func(below bool, n int, v float64) string {
		if below {
			return fmt.Sprintf("below its %d-day EMA %.2f", n, v)
		}
		return fmt.Sprintf("above its %d-day EMA %.2f", n, v)
	}
	r.Reasons = append(r.Reasons, fmt.Sprintf("%s %.2f is %s and %s", in.Symbol, r.Price, pos(belowFast, c.FastEMA, r.EMAFast), pos(belowSlow, c.SlowEMA, r.EMASlow)))
	if r.PriceSource == "intraday" {
		r.Reasons = append(r.Reasons, fmt.Sprintf("intraday drawdown %.2f%% from %.2f", r.DrawdownPct, ref))
	} else {
		r.Reasons = append(r.Reasons, "no intraday bars yet: using the previous close")
	}
	switch {
	case belowFast && belowSlow:
		r.Level = RiskOff
		r.Reasons = append(r.Reasons, "downtrend: price below both EMAs")
	case r.DrawdownPct <= -c.RiskOffDrawdownPct:
		r.Level = RiskOff
		r.Reasons = append(r.Reasons, fmt.Sprintf("sell-off: drawdown reached the %.2f%% risk-off threshold", c.RiskOffDrawdownPct))
	case !belowFast && !belowSlow && r.EMAFast >= r.EMASlow && r.DrawdownPct > -c.CautionDrawdownPct:
		r.Level = RiskOn
		r.Reasons = append(r.Reasons, "uptrend: price above both EMAs and the fast EMA above the slow")
	default:
		r.Level = Neutral
		if r.DrawdownPct <= -c.CautionDrawdownPct {
			r.Reasons = append(r.Reasons, fmt.Sprintf("caution: drawdown past %.2f%%", c.CautionDrawdownPct))
		} else {
			r.Reasons = append(r.Reasons, "mixed trend signals")
		}
	}
	return r
}

// Combine merges readings: the worst known level wins; all unknown is unknown.
func Combine(c Config, readings []Reading, asOf time.Time) Regime {
	g := Regime{Level: Unknown, Enabled: c.Enabled, AsOf: asOf.UTC(), Readings: readings, SizePct: 100}
	if g.Readings == nil {
		g.Readings = []Reading{}
	}
	for _, r := range readings {
		if r.Level.severity() > g.Level.severity() {
			g.Level = r.Level
		}
	}
	names := map[Level]string{RiskOn: "Risk-on", Neutral: "Neutral", RiskOff: "Risk-off", Unknown: "Unknown"}
	var parts []string
	for _, r := range readings {
		if len(r.Reasons) > 0 {
			parts = append(parts, r.Reasons[len(r.Reasons)-1]+" ("+r.Symbol+")")
		}
	}
	g.Summary = names[g.Level] + ": " + strings.Join(parts, "; ")
	switch {
	case !c.Enabled:
		g.Effect = "filter off: the regime is shown but does not affect entries"
	case g.Level == RiskOff && c.RiskOffAction == ActionBlock:
		g.Effect, g.Blocks, g.SizePct = "new entries blocked", true, 0
	case g.Level == RiskOff:
		g.Effect, g.SizePct = fmt.Sprintf("new entries sized at %d%%", c.RiskOffSizePct), c.RiskOffSizePct
	case g.Level == Neutral || g.Level == Unknown:
		g.SizePct = c.NeutralSizePct
		g.Effect = fmt.Sprintf("new entries sized at %d%%", c.NeutralSizePct)
		if c.NeutralSizePct == 100 {
			g.Effect = "new entries at full size"
		}
		if g.Level == Unknown {
			g.Effect += " (not enough index data to classify; treated as neutral)"
		}
	default:
		g.Effect = "new entries at full size"
	}
	return g
}

// Gate turns the regime into a risk-engine gate (nil when the filter is off).
func (g Regime) Gate() *risk.Gate {
	if !g.Enabled {
		return nil
	}
	detail := g.Summary + " → " + g.Effect
	gate := &risk.Gate{Check: risk.Check{Name: "market_regime", Passed: !g.Blocks, Blocking: true, Detail: detail}}
	if g.Level == Unknown {
		gate.Blocking = false
	}
	if !g.Blocks && g.SizePct < 100 {
		gate.Scale = float64(g.SizePct) / 100
	}
	return gate
}

// Source loads stored bars.
type Source interface {
	StoredBars(ctx context.Context, symbol string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error)
}

// Evaluate loads bars and classifies the regime at now. daily supplies
// 1Day bars; intraday supplies intraday bars of timeframe tf. sess is the
// current session (zero Open when the market is closed: the previous close
// is used). Only daily bars from sessions before now's exchange date count,
// so a backtest never sees the day it is replaying.
func Evaluate(ctx context.Context, c Config, daily, intraday Source, tf market.Timeframe, sess market.Session, now time.Time) Regime {
	today := market.ExchangeDate(now)
	var readings []Reading
	for _, sym := range c.Symbols {
		in := Input{Symbol: sym}
		bars, err := daily.StoredBars(ctx, sym, DailyTimeframe, now.AddDate(0, 0, -(c.SlowEMA*2+40)), now)
		if err != nil {
			readings = append(readings, Reading{Symbol: sym, Level: Unknown, Reasons: []string{"daily bars unavailable: " + err.Error()}})
			continue
		}
		for _, b := range bars {
			if market.ExchangeDate(b.Start) < today {
				in.Daily = append(in.Daily, b)
			}
		}
		if !sess.Open.IsZero() && !now.Before(sess.Open) {
			if ib, err := intraday.StoredBars(ctx, sym, tf, sess.Open, now); err == nil {
				for _, b := range ib {
					if market.IsComplete(b, now) {
						in.Intraday = append(in.Intraday, b)
					}
				}
			}
		}
		readings = append(readings, Classify(c, in))
	}
	return Combine(c, readings, now)
}
