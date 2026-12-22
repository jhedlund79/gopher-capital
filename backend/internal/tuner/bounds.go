// Package tuner proposes strategy parameter candidates for the autopilot.
// It never applies anything: a candidate is data that the autopilot replays
// on stored history and promotes only if every guardrail passes.
//
// Only strategy parameters are tunable, each inside a strict range. Risk
// limits (daily loss cap, the $5 per-trade cap, exposure, position caps,
// the kill switch) are not parameters of a strategy and can never appear
// in a candidate.
package tuner

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Bound is the allowed range of one tunable parameter.
type Bound struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
	Int bool    `json:"int,omitempty"`
}

// Span is the width of the range.
func (b Bound) Span() float64 { return b.Max - b.Min }

// MaxMove is the largest change allowed in one cycle when the per-cycle
// step is step (a fraction of the range); integers may always move by 1.
func (b Bound) MaxMove(step float64) float64 {
	m := b.Span() * step
	if b.Int {
		m = math.Max(1, math.Floor(m))
	}
	return m
}

// Contains reports whether v lies in the range (and is whole for integers).
func (b Bound) Contains(v float64) bool {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < b.Min-1e-12 || v > b.Max+1e-12 {
		return false
	}
	return !b.Int || v == math.Trunc(v)
}

// bounds are the tunable parameters of each built-in strategy.
//
// Momentum ranges span the Conservative..Aggressive presets
// (internal/profiles); parameters the presets do not vary (EMA lengths,
// momentum lookback) get a narrow band around the plan defaults. ORB has no
// presets: its ranges are a narrow band around the defaults inside the
// strategy's own validation. Booleans, the stop mode, the minimum price,
// indicator periods and the end-of-day flatten time are never tuned.
var bounds = map[string]map[string]Bound{
	strategy.MomentumID: {
		"ema_fast":               {Min: 7, Max: 12, Int: true},
		"ema_slow":               {Min: 18, Max: 26, Int: true},
		"momentum_bars":          {Min: 4, Max: 8, Int: true},
		"rsi_min":                {Min: 45, Max: 55},
		"rsi_max":                {Min: 68, Max: 75},
		"rsi_exit":               {Min: 80, Max: 85},
		"momentum_min":           {Min: 0.001, Max: 0.003},
		"relvol_min":             {Min: 1.2, Max: 2.0},
		"no_entry_first_minutes": {Min: 10, Max: 30, Int: true},
		"no_entry_last_minutes":  {Min: 20, Max: 45, Int: true},
		"stop_atr":               {Min: 1.25, Max: 2.0},
		"target_atr":             {Min: 2.5, Max: 3.5},
	},
	strategy.ORBID: {
		"range_minutes":        {Min: 10, Max: 30, Int: true},
		"breakout_buffer_pct":  {Min: 0, Max: 0.003},
		"volume_mult":          {Min: 1.2, Max: 2.5},
		"max_range_pct":        {Min: 0.02, Max: 0.06},
		"stop_atr":             {Min: 1.0, Max: 2.5},
		"target_r":             {Min: 1.5, Max: 3.0},
		"entry_cutoff_minutes": {Min: 60, Max: 180, Int: true},
	},
}

// Bounds returns the tunable parameters of a strategy (nil if none).
func Bounds(strategyID string) map[string]Bound {
	b, ok := bounds[strategyID]
	if !ok {
		return nil
	}
	out := make(map[string]Bound, len(b))
	for k, v := range b {
		out[k] = v
	}
	return out
}

// AllBounds returns every strategy's tunable parameters.
func AllBounds() map[string]map[string]Bound {
	out := map[string]map[string]Bound{}
	for id := range bounds {
		out[id] = Bounds(id)
	}
	return out
}

// Tunable reports whether a strategy has tunable parameters.
func Tunable(strategyID string) bool { return len(bounds[strategyID]) > 0 }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Number converts a JSON-decoded value to float64.
func Number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// Check validates a full candidate parameter set against the current
// parameters: every changed key must be tunable, inside its range and
// within step (a fraction of the range) of the current value, at least one
// value must change, and the result must pass the strategy's own
// validation. Unchanged keys may hold any value (a user may have set a
// value outside the tuner's range by hand; the tuner then leaves it alone).
func Check(strategyID string, current, next map[string]any, step float64) error {
	b := bounds[strategyID]
	if b == nil {
		return fmt.Errorf("strategy %q has no tunable parameters", strategyID)
	}
	if step <= 0 || step > 1 {
		return errors.New("step must be in (0, 1]")
	}
	var errs []error
	changed := 0
	for _, k := range sortedKeys(next) {
		nv := next[k]
		cv, known := current[k]
		if !known {
			errs = append(errs, fmt.Errorf("unknown parameter %q", k))
			continue
		}
		if equalValue(cv, nv) {
			continue
		}
		changed++
		bd, ok := b[k]
		if !ok {
			errs = append(errs, fmt.Errorf("%s is not tunable", k))
			continue
		}
		n, ok := Number(nv)
		if !ok {
			errs = append(errs, fmt.Errorf("%s must be a number", k))
			continue
		}
		if !bd.Contains(n) {
			errs = append(errs, fmt.Errorf("%s = %v is outside %v..%v", k, n, bd.Min, bd.Max))
			continue
		}
		c, ok := Number(cv)
		if !ok {
			errs = append(errs, fmt.Errorf("%s: current value is not a number", k))
			continue
		}
		if mv := bd.MaxMove(step); math.Abs(n-c) > mv+1e-9 {
			errs = append(errs, fmt.Errorf("%s moves %v → %v, more than the %.4g allowed per cycle", k, c, n, mv))
		}
	}
	if changed == 0 && len(errs) == 0 {
		errs = append(errs, errors.New("no parameter changes"))
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if _, err := strategy.Build(strategyID, ToJSON(Merge(current, next))); err != nil {
		return fmt.Errorf("strategy validation: %w", err)
	}
	return nil
}

// Merge overlays next on current (a copy; neither is modified).
func Merge(current, next map[string]any) map[string]any {
	out := make(map[string]any, len(current))
	for k, v := range current {
		out[k] = v
	}
	for k, v := range next {
		out[k] = v
	}
	return out
}

// ToJSON converts a generic parameter map to the strategy's stored form.
func ToJSON(p map[string]any) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(p))
	for k, v := range p {
		b, err := json.Marshal(v)
		if err != nil {
			continue
		}
		out[k] = b
	}
	return out
}

// FieldMap returns a params struct's JSON fields as generic values.
func FieldMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	out := map[string]any{}
	_ = json.Unmarshal(b, &out)
	return out
}

// Diff lists the keys whose values differ between a and b, sorted.
func Diff(a, b map[string]any) []string {
	var out []string
	for _, k := range sortedKeys(b) {
		if !equalValue(a[k], b[k]) {
			out = append(out, k)
		}
	}
	return out
}

func equalValue(a, b any) bool {
	fa, okA := Number(a)
	fb, okB := Number(b)
	if okA && okB {
		return math.Abs(fa-fb) < 1e-9
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// Key identifies a parameter set (for de-duplication).
func Key(strategyID string, p map[string]any) string {
	var s string
	for _, k := range sortedKeys(p) {
		v := p[k]
		if n, ok := Number(v); ok {
			s += fmt.Sprintf("%s=%.6g;", k, n)
		} else {
			b, _ := json.Marshal(v)
			s += k + "=" + string(b) + ";"
		}
	}
	return strategyID + "|" + s
}
