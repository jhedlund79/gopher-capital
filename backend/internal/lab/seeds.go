package lab

import (
	"context"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/rules"
)

// seedSpecs are deterministic starting points so the lab works with the AI
// off. They are ordinary specs, validated like any proposal.
var seedSpecs = []struct{ rationale, spec string }{
	{"Classic intraday mean-reversion-to-trend: after an early dip below VWAP, buy the first close back above it while the short trend is up and volume is normal or better.",
		`{"version":1,"name":"VWAP reclaim","description":"Buys the first close back above session VWAP in an intraday uptrend.",
		"entry":{"all":[{"left":{"feature":"close"},"op":"crosses_above","right":{"feature":"vwap"}},
		{"left":{"feature":"ema","period":9},"op":">","right":{"feature":"ema","period":21}},
		{"left":{"feature":"rvol","period":10},"op":">=","right":{"value":1}}]},
		"window":{"start_minute":30,"end_minute":300},
		"stop":{"type":"atr","value":1.5,"period":14},"target":{"type":"r_multiple","value":2},
		"exit":{"any":[{"left":{"feature":"close"},"op":"<","right":{"feature":"vwap","mult":0.995}}]},
		"max_hold_minutes":180,"min_price":5}`},
	{"Trend-following entry on a shallow pullback: in an established uptrend above VWAP, buy when price dips to the 20-bar EMA without RSI breaking down.",
		`{"version":1,"name":"Pullback to EMA","description":"Buys a dip to the 20-bar EMA in an uptrend above VWAP.",
		"entry":{"all":[{"left":{"feature":"ema","period":20},"op":">","right":{"feature":"ema","period":50}},
		{"left":{"feature":"close"},"op":">","right":{"feature":"vwap"}},
		{"left":{"feature":"low"},"op":"<=","right":{"feature":"ema","period":20,"mult":1.001}},
		{"left":{"feature":"close"},"op":">","right":{"feature":"ema","period":20}},
		{"left":{"feature":"rsi","period":14},"op":">","right":{"value":45}}]},
		"window":{"start_minute":45,"end_minute":330},
		"stop":{"type":"atr","value":1.25,"period":14},"target":{"type":"r_multiple","value":1.5},
		"exit":{"any":[{"left":{"feature":"close"},"op":"crosses_below","right":{"feature":"ema","period":50}}]},
		"max_hold_minutes":120,"min_price":5}`},
	{"Opening-range breakout filtered by relative volume and a positive day: only breakouts with participation, stop under the range.",
		`{"version":1,"name":"Volume ORB","description":"Breakout above the 30-minute opening range on above-normal volume.",
		"entry":{"all":[{"left":{"feature":"close"},"op":"crosses_above","right":{"feature":"or_high"}},
		{"left":{"feature":"rvol","period":10},"op":">=","right":{"value":1.5}},
		{"left":{"feature":"close"},"op":">","right":{"feature":"vwap"}}]},
		"window":{"start_minute":30,"end_minute":150},
		"stop":{"type":"range_low"},"target":{"type":"r_multiple","value":2},
		"opening_range_minutes":30,"min_price":5}`},
	{"Gap continuation: stocks that gap up modestly and hold above the prior close and VWAP often trend; buy a new intraday high with momentum.",
		`{"version":1,"name":"Gap and go","description":"Buys a new high of day on a modest gap up that holds above VWAP.",
		"entry":{"all":[{"left":{"feature":"gap_pct"},"op":">=","right":{"value":1}},
		{"left":{"feature":"gap_pct"},"op":"<=","right":{"value":6}},
		{"left":{"feature":"close"},"op":">","right":{"feature":"day_high"}},
		{"left":{"feature":"close"},"op":">","right":{"feature":"vwap"}},
		{"left":{"feature":"roc_pct","period":6},"op":">","right":{"value":0.3}}]},
		"window":{"start_minute":15,"end_minute":120},
		"stop":{"type":"percent","value":1.5},"target":{"type":"percent","value":3},
		"max_hold_minutes":120,"min_price":5}`},
	{"Oversold bounce inside an uptrend: buy when short-term RSI recovers from oversold while price stays above the prior day's low.",
		`{"version":1,"name":"RSI bounce","description":"Buys RSI recovering from oversold while price holds above yesterday's low.",
		"entry":{"all":[{"left":{"feature":"rsi","period":7},"op":"crosses_above","right":{"value":30}},
		{"left":{"feature":"close"},"op":">","right":{"feature":"prev_low"}},
		{"left":{"feature":"sma","period":50},"op":"<","right":{"feature":"close","mult":1.02}}]},
		"window":{"start_minute":30,"end_minute":330},
		"stop":{"type":"atr","value":2,"period":14},"target":{"type":"atr","value":3,"period":14},
		"exit":{"any":[{"left":{"feature":"rsi","period":7},"op":">=","right":{"value":70}}]},
		"max_hold_minutes":90,"min_price":5}`},
}

// SeedSpecs returns the parsed seed specs and their rationales.
func SeedSpecs() ([]rules.Spec, []string) {
	specs := make([]rules.Spec, 0, len(seedSpecs))
	why := make([]string, 0, len(seedSpecs))
	for _, s := range seedSpecs {
		sp, err := rules.Parse([]byte(s.spec))
		if err != nil {
			panic("lab: invalid seed spec: " + err.Error()) // caught by tests
		}
		specs = append(specs, sp)
		why = append(why, s.rationale)
	}
	return specs, why
}

// SeedSource proposes the built-in seed specs ("lab:seed").
type SeedSource struct{ Now func() time.Time }

var _ candidates.Source = SeedSource{}

func (SeedSource) Name() string { return "lab:seed" }

// Propose returns up to max seeds (every call returns the same list).
func (s SeedSource) Propose(_ context.Context, _ candidates.History, maxN int) ([]candidates.Candidate, error) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	specs, why := SeedSpecs()
	out := []candidates.Candidate{}
	for i, sp := range specs {
		if len(out) >= maxN {
			break
		}
		out = append(out, candidateFor(sp, "lab:seed", "", why[i], now()))
	}
	return out, nil
}

func candidateFor(sp rules.Spec, source, model, rationale string, at time.Time) candidates.Candidate {
	return candidates.Candidate{ID: "cand_" + sp.Hash(), Kind: candidates.KindRules, StrategyID: sp.ID(), RuleSpec: sp.JSON(),
		Source: source, Model: model, Rationale: rationale, CreatedAt: at.UTC()}
}
