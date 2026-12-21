// Package profiles defines the risk-appetite presets (Conservative,
// Balanced, Aggressive). A profile bundles the editable risk limits
// (integer cents) with momentum strategy parameter adjustments. Profiles
// only ever choose values inside the hard bounds: exposure never exceeds the
// $1,000 starting capital and risk per trade never exceeds the $5 cap, even
// for Aggressive. Balanced is exactly the plan defaults.
package profiles

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
	"github.com/jhedlund79/microtrader-ai/backend/internal/settings"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// IDs of the built-in profiles.
const (
	Conservative = "conservative"
	Balanced     = "balanced"
	Aggressive   = "aggressive"
	// Custom is reported when the current values match no profile.
	Custom = "custom"
)

// Hard caps every profile respects (PROJECT.md §6).
const (
	// RiskPerTradeCap is the most a single trade may lose at its stop.
	RiskPerTradeCap money.Cents = 500
	// DesignCapital is the starting capital the profiles are sized for.
	DesignCapital money.Cents = 100_000
)

// Profile is one preset.
type Profile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Summary string `json:"summary"`
	// Highlights are short, plain-language bullet points.
	Highlights []string                `json:"highlights"`
	Risk       settings.Risk           `json:"risk"`
	Params     strategy.MomentumParams `json:"params"`
	ParamDelta map[string]any          `json:"param_changes"` // keys that differ from the strategy defaults
}

// IDs lists the profiles from least to most risk.
var IDs = []string{Conservative, Balanced, Aggressive}

// All returns the built-in profiles, least risk first.
func All() []Profile {
	out := make([]Profile, 0, len(IDs))
	for _, id := range IDs {
		p, _ := Get(id)
		out = append(out, p)
	}
	return out
}

// Valid reports whether id names a built-in profile.
func Valid(id string) bool { return slices.Contains(IDs, id) }

// Get returns a profile by ID.
func Get(id string) (Profile, bool) {
	d := strategy.DefaultMomentumParams()
	base := settings.RiskFrom(risk.DefaultLimits())
	var p Profile
	switch id {
	case Conservative:
		p = Profile{ID: id, Name: "Conservative", Summary: "Fewer, higher-quality entries with small positions and a tight daily loss limit.",
			Highlights: []string{"One position at a time, at most $250 invested", "Risk $2.50 per trade, stop for the day after −$5",
				"Stricter entry filters: stronger momentum and volume, no entries in the first 30 or last 45 minutes",
				"Tighter stop (1.25 ATR) and nearer target (2.5 ATR)"},
			Risk: settings.Risk{MaxOpenPositions: 1, MaxExposureCents: 25_000, MaxPositionValueCents: 20_000,
				RiskPerTradeMinCents: 150, RiskPerTradeMaxCents: 250, DailyLossLimitCents: 500, MaxTradesPerDay: 2}}
		d.RSIMin, d.RSIMax = 55, 68
		d.MomentumMin = 0.003
		d.RelVolMin = 2.0
		d.NoEntryFirstMins, d.NoEntryLastMins = 30, 45
		d.StopATR, d.TargetATR = 1.25, 2.5
	case Balanced:
		p = Profile{ID: id, Name: "Balanced", Summary: "The plan defaults: two positions, half the account invested at most, $5 risk per trade.",
			Highlights: []string{"Up to two positions, at most $500 invested", "Risk $3–$5 per trade, stop for the day after −$10",
				"Default entry filters (RSI 50–70, 0.2% momentum, 1.5× relative volume)", "Stop 1.5 ATR, target 3 ATR"},
			Risk: base}
	case Aggressive:
		p = Profile{ID: id, Name: "Aggressive", Summary: "More and larger positions with looser entry filters. Per-trade risk stays at the $5 hard cap.",
			Highlights: []string{"Up to three positions, at most $900 invested (never above the $1,000 capital)",
				"Risk $4–$5 per trade (the $5 cap still applies), stop for the day after −$20",
				"Looser entry filters (RSI 45–75, 0.1% momentum, 1.2× relative volume), entries from 10 minutes after the open",
				"Wider stop (2 ATR) and farther target (3.5 ATR)"},
			Risk: settings.Risk{MaxOpenPositions: 3, MaxExposureCents: 90_000, MaxPositionValueCents: 35_000,
				RiskPerTradeMinCents: 400, RiskPerTradeMaxCents: RiskPerTradeCap, DailyLossLimitCents: 2_000, MaxTradesPerDay: 5}}
		d.RSIMin, d.RSIMax, d.RSIExit = 45, 75, 85
		d.MomentumMin = 0.001
		d.RelVolMin = 1.2
		d.NoEntryFirstMins, d.NoEntryLastMins = 10, 20
		d.StopATR, d.TargetATR = 2.0, 3.5
	default:
		return Profile{}, false
	}
	p.Params = d
	p.ParamDelta = paramDelta(strategy.DefaultMomentumParams(), d)
	return p, true
}

// Validate checks a profile against the hard bounds and the same rules the
// settings manager and strategy enforce.
func (p Profile) Validate(b settings.Bounds) error {
	if p.Risk.RiskPerTradeMaxCents > RiskPerTradeCap {
		return fmt.Errorf("%s: risk per trade %s exceeds the %s cap", p.ID, p.Risk.RiskPerTradeMaxCents, RiskPerTradeCap)
	}
	if err := p.Params.Validate(); err != nil {
		return fmt.Errorf("%s: %w", p.ID, err)
	}
	v := settings.Values{Symbols: []string{"SPY"}, Risk: p.Risk}
	v.AI.Mode, v.AI.MinConfidence = "off", 0.7
	if err := v.Validate(b); err != nil {
		return fmt.Errorf("%s: %w", p.ID, err)
	}
	return nil
}

// ParamsJSON returns the full parameter set as a strategy update.
func (p Profile) ParamsJSON() map[string]json.RawMessage { return strategy.ParamsToJSON(p.Params) }

// Match is which profile the current values correspond to.
type Match struct {
	// Profile is the profile whose risk and parameters both match, or Custom.
	Profile string `json:"profile"`
	// Risk and Params report each half separately (a profile ID or Custom).
	Risk   string `json:"risk"`
	Params string `json:"params"`
}

// Detect finds the profile that the given values match exactly.
func Detect(r settings.Risk, p strategy.MomentumParams) Match {
	m := Match{Profile: Custom, Risk: Custom, Params: Custom}
	for _, pr := range All() {
		rOK, pOK := pr.Risk == r, paramsEqual(pr.Params, p)
		if rOK && m.Risk == Custom {
			m.Risk = pr.ID
		}
		if pOK && m.Params == Custom {
			m.Params = pr.ID
		}
		if rOK && pOK {
			m.Profile = pr.ID
		}
	}
	return m
}

// Change is one value a profile would change.
type Change struct {
	Section string `json:"section"` // risk | strategy
	Key     string `json:"key"`
	From    any    `json:"from"`
	To      any    `json:"to"`
	Money   bool   `json:"money,omitempty"` // values are integer cents
}

// Preview lists exactly what applying p to the current values changes.
func (p Profile) Preview(r settings.Risk, cur strategy.MomentumParams) []Change {
	out := []Change{}
	from, to := fieldMap(r), fieldMap(p.Risk)
	for _, k := range sortedKeys(to) {
		if !reflect.DeepEqual(from[k], to[k]) {
			out = append(out, Change{Section: "risk", Key: k, From: from[k], To: to[k], Money: isMoneyKey(k)})
		}
	}
	pf, pt := fieldMap(cur), fieldMap(p.Params)
	for _, k := range sortedKeys(pt) {
		if !equalValue(pf[k], pt[k]) {
			out = append(out, Change{Section: "strategy", Key: k, From: pf[k], To: pt[k]})
		}
	}
	return out
}

func isMoneyKey(k string) bool { return len(k) > 6 && k[len(k)-6:] == "_cents" }

// paramDelta lists the parameters that differ from base.
func paramDelta(base, p strategy.MomentumParams) map[string]any {
	out := map[string]any{}
	b, n := fieldMap(base), fieldMap(p)
	for k, v := range n {
		if !equalValue(b[k], v) {
			out[k] = v
		}
	}
	return out
}

func paramsEqual(a, b strategy.MomentumParams) bool {
	fa, fb := fieldMap(a), fieldMap(b)
	for k := range fa {
		if !equalValue(fa[k], fb[k]) {
			return false
		}
	}
	return true
}

// equalValue compares JSON-decoded values, treating floats within 1e-9 as
// equal (parameters round-trip through JSON and the dashboard).
func equalValue(a, b any) bool {
	fa, okA := a.(float64)
	fb, okB := b.(float64)
	if okA && okB {
		return math.Abs(fa-fb) < 1e-9
	}
	return reflect.DeepEqual(a, b)
}

// fieldMap returns v's JSON fields as generic values.
func fieldMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	out := map[string]any{}
	_ = json.Unmarshal(b, &out)
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
