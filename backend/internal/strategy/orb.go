package strategy

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/indicators"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// ORBID is the opening-range breakout strategy's stable identifier.
const ORBID = "orb"

// Stop modes for the opening-range breakout.
const (
	ORBStopRange = "range" // stop at the opening-range low
	ORBStopATR   = "atr"   // stop at entry - StopATR * ATR
)

// ORBParams configures the opening-range breakout strategy. Defaults are
// experimental, not optimised.
type ORBParams struct {
	RangeMinutes       int     `json:"range_minutes"`        // opening range length after the open
	BreakoutBufferPct  float64 `json:"breakout_buffer_pct"`  // close must clear range high by this fraction, e.g. 0.001 = 0.1%
	VolumeConfirm      bool    `json:"volume_confirm"`       // require a volume surge on the breakout bar
	VolumeMult         float64 `json:"volume_mult"`          // breakout volume ≥ this × average volume of today's earlier bars
	MaxRangePct        float64 `json:"max_range_pct"`        // skip ranges wider than this fraction of price (0 = no cap)
	StopMode           string  `json:"stop_mode"`            // "range" or "atr"
	StopATR            float64 `json:"stop_atr"`             // ATR multiple when stop_mode = atr
	ATRPeriod          int     `json:"atr_period"`           //
	TargetR            float64 `json:"target_r"`             // target = entry + TargetR × (entry − stop)
	EntryCutoffMinutes int     `json:"entry_cutoff_minutes"` // no entries on bars ending later than this many minutes after the open
	MinPrice           float64 `json:"min_price"`            //
	ExitMinutesBefore  int     `json:"exit_minutes_before_close"`
}

// DefaultORBParams returns the initial experimental parameters: a 15-minute
// range, 0.1% buffer, 1.5× volume surge, stop at the range low, 2R target,
// entries only in the first two hours, flat 10 minutes before the close.
func DefaultORBParams() ORBParams {
	return ORBParams{
		RangeMinutes: 15, BreakoutBufferPct: 0.001, VolumeConfirm: true, VolumeMult: 1.5, MaxRangePct: 0.04,
		StopMode: ORBStopRange, StopATR: 1.5, ATRPeriod: 14, TargetR: 2,
		EntryCutoffMinutes: 120, MinPrice: 5, ExitMinutesBefore: 10,
	}
}

// Validate rejects nonsensical parameters.
func (p ORBParams) Validate() error {
	var errs []error
	if p.RangeMinutes < 5 || p.RangeMinutes > 120 {
		errs = append(errs, errors.New("range_minutes must be between 5 and 120"))
	}
	if p.EntryCutoffMinutes <= p.RangeMinutes || p.EntryCutoffMinutes > 390 {
		errs = append(errs, errors.New("entry_cutoff_minutes must be after the range and at most 390"))
	}
	if p.BreakoutBufferPct < 0 || p.BreakoutBufferPct > 0.05 {
		errs = append(errs, errors.New("breakout_buffer_pct must be between 0 and 0.05"))
	}
	if p.VolumeMult < 0 || p.VolumeMult > 20 {
		errs = append(errs, errors.New("volume_mult must be between 0 and 20"))
	}
	if p.MaxRangePct < 0 || p.MaxRangePct > 0.5 {
		errs = append(errs, errors.New("max_range_pct must be between 0 and 0.5"))
	}
	if p.StopMode != ORBStopRange && p.StopMode != ORBStopATR {
		errs = append(errs, errors.New(`stop_mode must be "range" or "atr"`))
	}
	if p.StopATR <= 0 || p.TargetR <= 0 || p.TargetR > 20 {
		errs = append(errs, errors.New("stop_atr must be positive and target_r between 0 and 20"))
	}
	if p.ATRPeriod < 1 || p.ATRPeriod > 200 {
		errs = append(errs, errors.New("atr_period must be between 1 and 200"))
	}
	if p.MinPrice < 0 || p.ExitMinutesBefore < 0 {
		errs = append(errs, errors.New("thresholds must not be negative"))
	}
	return errors.Join(errs...)
}

// ORB is a long-only opening-range breakout: the first close above the
// opening range (plus a buffer), optionally on a volume surge, before a
// cutoff time. Stop at the range low (or an ATR multiple), target a multiple
// of the risk, flat by the end of the day.
type ORB struct{ p ORBParams }

// NewORB validates params and builds the strategy.
func NewORB(p ORBParams) (*ORB, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &ORB{p: p}, nil
}

func (o *ORB) ID() string         { return ORBID }
func (o *ORB) Name() string       { return "Opening-range breakout" }
func (o *ORB) Version() int       { return 1 }
func (o *ORB) Params() any        { return o.p }
func (o *ORB) ParamsHash() string { return hashJSON(o.p) }
func (o *ORB) Description() string {
	return "Long-only opening-range breakout: marks the high and low of the first minutes of the session, then buys the first bar that closes above the range high plus a buffer, optionally on a volume surge, before a cutoff time. Stop at the range low (or an ATR multiple), target a multiple of the risk, flat before the close."
}
func (o *ORB) WarmupBars() int { return o.p.ATRPeriod + 1 }

// Evaluate implements Strategy. It is pure: the same bars give the same
// verdict.
func (o *ORB) Evaluate(in Input) Evaluation {
	p := o.p
	ev := Evaluation{Symbol: in.Symbol, Action: ActionNone, Indicators: map[string]float64{}, Entry: []Check{}, Exit: []Check{}}
	n := len(in.Bars)
	if n == 0 {
		ev.Note = "no bars"
		return ev
	}
	last := in.Bars[n-1]
	ev.BarStart, ev.Price = last.Start, last.Close
	if n < o.WarmupBars() {
		ev.Note = fmt.Sprintf("need %d bars of history, have %d", o.WarmupBars(), n)
		return ev
	}
	price := last.Close
	rangeEnd := in.Session.Open.Add(time.Duration(p.RangeMinutes) * time.Minute)
	barDur := last.End().Sub(last.Start)

	// Split today's bars into the opening range and what came after.
	var rng, after []market.Bar
	for _, b := range in.Bars {
		if b.Start.Before(in.Session.Open) || !b.Start.Before(in.Session.Close) {
			continue
		}
		if b.Start.Before(rangeEnd) {
			rng = append(rng, b)
		} else {
			after = append(after, b)
		}
	}
	expected := 1
	if barDur > 0 {
		expected = max(1, int(math.Ceil(float64(p.RangeMinutes)*float64(time.Minute)/float64(barDur))))
	}
	rangeHigh, rangeLow := math.Inf(-1), math.Inf(1)
	for _, b := range rng {
		rangeHigh, rangeLow = math.Max(rangeHigh, b.High), math.Min(rangeLow, b.Low)
	}
	haveRange := len(rng) > 0
	level := rangeHigh * (1 + p.BreakoutBufferPct)
	rangePct := 0.0
	if haveRange && rangeLow > 0 {
		rangePct = (rangeHigh - rangeLow) / rangeLow
	}

	// Average volume of today's bars before the latest one.
	var volSum float64
	var volN int
	for _, b := range append(append([]market.Bar{}, rng...), after...) {
		if b.Start.Before(last.Start) {
			volSum += float64(b.Volume)
			volN++
		}
	}
	volRatio := math.NaN()
	if volN > 0 && volSum > 0 {
		volRatio = float64(last.Volume) / (volSum / float64(volN))
	}
	atr := indicators.Last(indicators.ATR(in.Bars, p.ATRPeriod))
	defined := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	set := func(k string, v float64) {
		if defined(v) {
			ev.Indicators[k] = round(v, 6)
		}
	}
	set("close", price)
	set("atr", atr)
	set("volume_ratio", volRatio)
	if haveRange {
		set("range_high", rangeHigh)
		set("range_low", rangeLow)
		set("range_pct", rangePct)
		set("breakout_level", level)
	}

	barEnd := last.End()
	minsSinceOpen := barEnd.Sub(in.Session.Open).Minutes()
	minsToClose := in.Session.Close.Sub(barEnd).Minutes()
	inSession := !last.Start.Before(in.Session.Open) && last.Start.Before(in.Session.Close)
	isAfterRange := inSession && !last.Start.Before(rangeEnd)

	// The breakout must be the first close above the level today, so one
	// session gives at most one entry signal per symbol.
	first := true
	for _, b := range after {
		if b.Start.Before(last.Start) && b.Close > level {
			first = false
			break
		}
	}

	stop := math.NaN()
	switch p.StopMode {
	case ORBStopATR:
		if defined(atr) && atr > 0 {
			stop = price - p.StopATR*atr
		}
	default:
		if haveRange {
			stop = rangeLow
		}
	}

	add := func(list *[]Check, name string, ok bool, format string, args ...any) {
		*list = append(*list, Check{Name: name, Passed: ok, Detail: fmt.Sprintf(format, args...)})
	}
	add(&ev.Entry, "in_session", inSession, "latest bar %s within today's regular session", last.Start.In(time.UTC).Format("15:04Z"))
	add(&ev.Entry, "range_complete", isAfterRange && len(rng) >= expected,
		"opening range (%d min) has %d of %d bars and has ended", p.RangeMinutes, len(rng), expected)
	add(&ev.Entry, "entry_cutoff", inSession && minsSinceOpen <= float64(p.EntryCutoffMinutes) && minsToClose > float64(p.ExitMinutesBefore),
		"%.0f min since open (entries until %d)", minsSinceOpen, p.EntryCutoffMinutes)
	add(&ev.Entry, "min_price", price >= p.MinPrice, "price %.2f ≥ %.2f", price, p.MinPrice)
	if p.MaxRangePct > 0 {
		add(&ev.Entry, "range_width", haveRange && rangePct > 0 && rangePct <= p.MaxRangePct,
			"range %.2f%% of price (max %.2f%%)", 100*rangePct, 100*p.MaxRangePct)
	}
	add(&ev.Entry, "breakout", haveRange && price > level, "close %.4f > range high %.4f + %.2f%% = %.4f", price, rangeHigh, 100*p.BreakoutBufferPct, level)
	add(&ev.Entry, "first_breakout", haveRange && first, "first close above the level this session")
	if p.VolumeConfirm {
		add(&ev.Entry, "volume_confirm", defined(volRatio) && volRatio >= p.VolumeMult,
			"breakout volume %.2f× today's average (need ≥%.2f×)", volRatio, p.VolumeMult)
	}
	add(&ev.Entry, "valid_stop", defined(stop) && stop > 0 && stop < price, "stop %.4f below entry %.4f (%s)", stop, price, p.StopMode)

	add(&ev.Exit, "session_end", inSession && minsToClose <= float64(p.ExitMinutesBefore), "%.0f min to close (flatten at ≤%d)", minsToClose, p.ExitMinutesBefore)

	switch {
	case allPassed(ev.Entry):
		ev.Action = ActionEnterLong
		ev.Stop = round(stop, 4)
		ev.Target = round(price+p.TargetR*(price-stop), 4)
		ev.Score = round(o.score(price, level, rangeHigh-rangeLow, volRatio), 4)
	case anyPassed(ev.Exit):
		ev.Action = ActionExitLong
	}
	return ev
}

// score blends breakout strength (how far past the level, relative to the
// range) and the volume surge into 0..1.
func (o *ORB) score(price, level, width, volRatio float64) float64 {
	strength := 0.0
	if width > 0 {
		strength = clamp01((price - level) / (0.5 * width))
	}
	vol := 0.5
	if !math.IsNaN(volRatio) {
		vol = clamp01(volRatio / (2 * math.Max(o.p.VolumeMult, 1)))
	}
	return clamp01((strength + vol) / 2)
}

func allPassed(cs []Check) bool {
	for _, c := range cs {
		if !c.Passed {
			return false
		}
	}
	return true
}

func anyPassed(cs []Check) bool {
	for _, c := range cs {
		if c.Passed {
			return true
		}
	}
	return false
}

// ORBParamsFromJSON overlays stored JSON values on the defaults. Unknown
// keys are reported as errors.
func ORBParamsFromJSON(stored map[string]json.RawMessage) (ORBParams, error) {
	p := DefaultORBParams()
	if err := overlayParams(&p, stored, ORBID); err != nil {
		return p, err
	}
	return p, p.Validate()
}

// overlayParams merges stored key → raw JSON values over the struct p
// points to (which holds the defaults).
func overlayParams(p any, stored map[string]json.RawMessage, name string) error {
	if len(stored) == 0 {
		return nil
	}
	merged := ParamsToJSON(p)
	for k, v := range stored {
		if _, ok := merged[k]; !ok {
			return fmt.Errorf("unknown %s parameter %q", name, k)
		}
		merged[k] = v
	}
	b, _ := json.Marshal(merged)
	if err := json.Unmarshal(b, p); err != nil {
		return fmt.Errorf("%s parameters: %w", name, err)
	}
	return nil
}
