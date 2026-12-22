package strategy

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/indicators"
)

// MomentumParams configures the intraday momentum strategy. Defaults follow
// PROJECT.md §6 and are experimental, not optimised.
type MomentumParams struct {
	EMAFast           int     `json:"ema_fast"`
	EMASlow           int     `json:"ema_slow"`
	RSIPeriod         int     `json:"rsi_period"`
	RSIMin            float64 `json:"rsi_min"`  // entry needs RSI above this...
	RSIMax            float64 `json:"rsi_max"`  // ...and below this (not overbought)
	RSIExit           float64 `json:"rsi_exit"` // exit when RSI rises above this
	ATRPeriod         int     `json:"atr_period"`
	MomentumBars      int     `json:"momentum_bars"`   // rate-of-change lookback
	MomentumMin       float64 `json:"momentum_min"`    // minimum ROC, e.g. 0.002 = 0.2%
	RelVolLookback    int     `json:"relvol_lookback"` // sessions for relative volume
	RelVolMin         float64 `json:"relvol_min"`
	RequireAboveVWAP  bool    `json:"require_above_vwap"`
	MinPrice          float64 `json:"min_price"`
	NoEntryFirstMins  int     `json:"no_entry_first_minutes"`
	NoEntryLastMins   int     `json:"no_entry_last_minutes"`
	StopATR           float64 `json:"stop_atr"`   // stop = price - StopATR*ATR
	TargetATR         float64 `json:"target_atr"` // target = price + TargetATR*ATR
	ExitBelowEMAFast  bool    `json:"exit_below_ema_fast"`
	ExitBelowVWAP     bool    `json:"exit_below_vwap"`
	ExitMinutesBefore int     `json:"exit_minutes_before_close"` // flatten into the close (intraday)
}

// DefaultMomentumParams returns the initial experimental parameters.
func DefaultMomentumParams() MomentumParams {
	return MomentumParams{
		EMAFast: 9, EMASlow: 21, RSIPeriod: 14, RSIMin: 50, RSIMax: 70, RSIExit: 80,
		ATRPeriod: 14, MomentumBars: 6, MomentumMin: 0.002,
		RelVolLookback: 10, RelVolMin: 1.5, RequireAboveVWAP: true, MinPrice: 5,
		NoEntryFirstMins: 15, NoEntryLastMins: 30, StopATR: 1.5, TargetATR: 3,
		ExitBelowEMAFast: true, ExitBelowVWAP: true, ExitMinutesBefore: 10,
	}
}

// Validate rejects nonsensical parameters.
func (p MomentumParams) Validate() error {
	var errs []error
	pos := map[string]int{"ema_fast": p.EMAFast, "ema_slow": p.EMASlow, "rsi_period": p.RSIPeriod, "atr_period": p.ATRPeriod, "momentum_bars": p.MomentumBars, "relvol_lookback": p.RelVolLookback}
	for k, v := range pos {
		if v < 1 || v > 200 {
			errs = append(errs, fmt.Errorf("%s must be between 1 and 200", k))
		}
	}
	if p.EMAFast >= p.EMASlow {
		errs = append(errs, errors.New("ema_fast must be smaller than ema_slow"))
	}
	if !(p.RSIMin >= 0 && p.RSIMin < p.RSIMax && p.RSIMax <= p.RSIExit && p.RSIExit <= 100) {
		errs = append(errs, errors.New("need 0 <= rsi_min < rsi_max <= rsi_exit <= 100"))
	}
	if p.StopATR <= 0 || p.TargetATR <= 0 {
		errs = append(errs, errors.New("stop_atr and target_atr must be positive"))
	}
	if p.RelVolMin < 0 || p.MinPrice < 0 || p.NoEntryFirstMins < 0 || p.NoEntryLastMins < 0 || p.ExitMinutesBefore < 0 {
		errs = append(errs, errors.New("thresholds must not be negative"))
	}
	return errors.Join(errs...)
}

// Momentum is the intraday long-only momentum strategy.
type Momentum struct{ p MomentumParams }

// NewMomentum validates params and builds the strategy.
func NewMomentum(p MomentumParams) (*Momentum, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &Momentum{p: p}, nil
}

// MomentumID is the strategy's stable identifier.
const MomentumID = "momentum"

func (m *Momentum) ID() string         { return MomentumID }
func (m *Momentum) Name() string       { return "Intraday momentum" }
func (m *Momentum) Version() int       { return 1 }
func (m *Momentum) Params() any        { return m.p }
func (m *Momentum) ParamsHash() string { return hashJSON(m.p) }
func (m *Momentum) Description() string {
	return "Long-only intraday momentum on 5-minute bars: fast EMA above slow EMA, price above session VWAP, RSI in a rising-but-not-overbought band, positive rate of change and elevated same-time-of-day relative volume. Stops and targets are ATR multiples."
}
func (m *Momentum) WarmupBars() int {
	return max(m.p.EMASlow, m.p.RSIPeriod+1, m.p.ATRPeriod, m.p.MomentumBars+1)
}

// Evaluate implements Strategy.
func (m *Momentum) Evaluate(in Input) Evaluation {
	p := m.p
	ev := Evaluation{Symbol: in.Symbol, Action: ActionNone, Indicators: map[string]float64{}, Entry: []Check{}, Exit: []Check{}}
	n := len(in.Bars)
	if n == 0 {
		ev.Note = "no bars"
		return ev
	}
	last := in.Bars[n-1]
	ev.BarStart, ev.Price = last.Start, last.Close
	if n < m.WarmupBars() {
		ev.Note = fmt.Sprintf("need %d bars of history, have %d", m.WarmupBars(), n)
		return ev
	}

	closes := indicators.Closes(in.Bars)
	emaF := indicators.Last(indicators.EMA(closes, p.EMAFast))
	emaS := indicators.Last(indicators.EMA(closes, p.EMASlow))
	rsi := indicators.Last(indicators.RSI(closes, p.RSIPeriod))
	atr := indicators.Last(indicators.ATR(in.Bars, p.ATRPeriod))
	vwap := indicators.Last(indicators.VWAP(in.Bars))
	roc := indicators.Last(indicators.ROC(closes, p.MomentumBars))
	rvol := indicators.Last(indicators.RelativeVolume(in.Bars, p.RelVolLookback))
	price := last.Close
	for k, v := range map[string]float64{"ema_fast": emaF, "ema_slow": emaS, "rsi": rsi, "atr": atr, "vwap": vwap, "momentum": roc, "relative_volume": rvol, "close": price} {
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			ev.Indicators[k] = round(v, 6)
		}
	}

	barEnd := last.End()
	minsSinceOpen := barEnd.Sub(in.Session.Open).Minutes()
	minsToClose := in.Session.Close.Sub(barEnd).Minutes()
	inSession := !last.Start.Before(in.Session.Open) && last.Start.Before(in.Session.Close)

	add := func(list *[]Check, name string, ok bool, format string, args ...any) {
		*list = append(*list, Check{Name: name, Passed: ok, Detail: fmt.Sprintf(format, args...)})
	}
	defined := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

	// Entry rules — all must pass.
	add(&ev.Entry, "in_session", inSession, "latest bar %s within today's regular session", last.Start.In(time.UTC).Format("15:04Z"))
	add(&ev.Entry, "entry_window", minsSinceOpen >= float64(p.NoEntryFirstMins) && minsToClose >= float64(p.NoEntryLastMins),
		"%.0f min since open (need ≥%d), %.0f min to close (need ≥%d)", minsSinceOpen, p.NoEntryFirstMins, minsToClose, p.NoEntryLastMins)
	add(&ev.Entry, "min_price", price >= p.MinPrice, "price %.2f ≥ %.2f", price, p.MinPrice)
	add(&ev.Entry, "trend", defined(emaF) && defined(emaS) && emaF > emaS, "EMA%d %.4f > EMA%d %.4f", p.EMAFast, emaF, p.EMASlow, emaS)
	add(&ev.Entry, "above_ema_fast", defined(emaF) && price > emaF, "close %.4f > EMA%d %.4f", price, p.EMAFast, emaF)
	if p.RequireAboveVWAP {
		add(&ev.Entry, "above_vwap", defined(vwap) && price > vwap, "close %.4f > VWAP %.4f", price, vwap)
	}
	add(&ev.Entry, "rsi_band", defined(rsi) && rsi > p.RSIMin && rsi < p.RSIMax, "RSI %.1f in (%.0f, %.0f)", rsi, p.RSIMin, p.RSIMax)
	add(&ev.Entry, "momentum", defined(roc) && roc >= p.MomentumMin, "%d-bar change %.3f%% ≥ %.3f%%", p.MomentumBars, 100*roc, 100*p.MomentumMin)
	add(&ev.Entry, "relative_volume", defined(rvol) && rvol >= p.RelVolMin, "relative volume %.2f ≥ %.2f (same time of day, %d sessions)", rvol, p.RelVolMin, p.RelVolLookback)
	add(&ev.Entry, "volatility", defined(atr) && atr > 0, "ATR(%d) %.4f", p.ATRPeriod, atr)

	// Exit rules — any one triggers.
	if p.ExitBelowEMAFast {
		add(&ev.Exit, "below_ema_fast", defined(emaF) && price < emaF, "close %.4f < EMA%d %.4f", price, p.EMAFast, emaF)
	}
	if p.ExitBelowVWAP {
		add(&ev.Exit, "below_vwap", defined(vwap) && price < vwap, "close %.4f < VWAP %.4f", price, vwap)
	}
	add(&ev.Exit, "trend_reversal", defined(emaF) && defined(emaS) && emaF < emaS, "EMA%d < EMA%d", p.EMAFast, p.EMASlow)
	add(&ev.Exit, "overbought", defined(rsi) && rsi >= p.RSIExit, "RSI %.1f ≥ %.0f", rsi, p.RSIExit)
	add(&ev.Exit, "session_end", inSession && minsToClose <= float64(p.ExitMinutesBefore), "%.0f min to close (flatten at ≤%d)", minsToClose, p.ExitMinutesBefore)

	allPass := func(cs []Check) bool {
		for _, c := range cs {
			if !c.Passed {
				return false
			}
		}
		return true
	}
	anyPass := func(cs []Check) bool {
		for _, c := range cs {
			if c.Passed {
				return true
			}
		}
		return false
	}

	switch {
	case allPass(ev.Entry):
		ev.Action = ActionEnterLong
		ev.Stop = round(price-p.StopATR*atr, 4)
		ev.Target = round(price+p.TargetATR*atr, 4)
		ev.Score = round(m.score(rsi, roc, rvol), 4)
	case anyPass(ev.Exit):
		ev.Action = ActionExitLong
	}
	return ev
}

// score blends how far each signal clears its threshold into 0..1.
func (m *Momentum) score(rsi, roc, rvol float64) float64 {
	p := m.p
	mid := (p.RSIMin + p.RSIMax) / 2
	rsiScore := 1 - math.Abs(rsi-mid)/((p.RSIMax-p.RSIMin)/2) // best mid-band
	rocScore := math.Min(roc/(4*math.Max(p.MomentumMin, 1e-6)), 1)
	rvScore := math.Min(rvol/(2*math.Max(p.RelVolMin, 1e-6)), 1)
	s := (clamp01(rsiScore) + clamp01(rocScore) + clamp01(rvScore)) / 3
	return clamp01(s)
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func round(v float64, places int) float64 {
	f := math.Pow(10, float64(places))
	return math.Round(v*f) / f
}

// MomentumParamsFromJSON overlays stored JSON values (key → raw JSON) on the
// defaults. Unknown keys are reported as errors.
func MomentumParamsFromJSON(stored map[string]json.RawMessage) (MomentumParams, error) {
	p := DefaultMomentumParams()
	if len(stored) == 0 {
		return p, nil
	}
	base, _ := json.Marshal(p)
	var merged map[string]json.RawMessage
	_ = json.Unmarshal(base, &merged)
	for k, v := range stored {
		if _, ok := merged[k]; !ok {
			return p, fmt.Errorf("unknown momentum parameter %q", k)
		}
		merged[k] = v
	}
	b, _ := json.Marshal(merged)
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("momentum parameters: %w", err)
	}
	return p, p.Validate()
}

// ParamsToJSON splits a params struct into key → raw JSON for storage.
func ParamsToJSON(params any) map[string]json.RawMessage {
	b, _ := json.Marshal(params)
	var out map[string]json.RawMessage
	_ = json.Unmarshal(b, &out)
	return out
}
