package rules

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Schema returns a JSON schema for a Spec, for structured model output.
// Validate is still the authority: the schema only steers the model.
func Schema() map[string]any {
	operand := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"feature": map[string]any{"type": "string", "enum": FeatureNames()},
			"period":  map[string]any{"type": "integer", "minimum": 0, "maximum": MaxPeriod},
			"mult":    map[string]any{"type": "number", "minimum": 0, "maximum": 20},
			"value":   map[string]any{"type": "number"},
		},
		"additionalProperties": false,
	}
	cond := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"left":  operand,
			"op":    map[string]any{"type": "string", "enum": []string{OpGT, OpGE, OpLT, OpLE, OpCrossAbove, OpCrossBelow}},
			"right": operand,
		},
		"required":             []string{"left", "op", "right"},
		"additionalProperties": false,
	}
	conds := func(maxN int) map[string]any {
		return map[string]any{"type": "array", "items": cond, "maxItems": maxN}
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"version":     map[string]any{"type": "integer", "enum": []int{SpecVersion}},
			"name":        map[string]any{"type": "string", "minLength": 3, "maxLength": maxNameLen},
			"description": map[string]any{"type": "string", "maxLength": maxDescLen},
			"entry": map[string]any{"type": "object", "properties": map[string]any{
				"all": conds(MaxEntryConds), "any": conds(MaxEntryConds - 1)}, "required": []string{"all"}, "additionalProperties": false},
			"window": map[string]any{"type": "object", "properties": map[string]any{
				"start_minute": map[string]any{"type": "integer", "minimum": 0, "maximum": SessionMinutes},
				"end_minute":   map[string]any{"type": "integer", "minimum": 1, "maximum": SessionMinutes},
			}, "required": []string{"start_minute", "end_minute"}, "additionalProperties": false},
			"stop": map[string]any{"type": "object", "properties": map[string]any{
				"type":   map[string]any{"type": "string", "enum": []string{StopATR, StopPercent, StopRangeLow}},
				"value":  map[string]any{"type": "number"},
				"period": map[string]any{"type": "integer"},
			}, "required": []string{"type"}, "additionalProperties": false},
			"target": map[string]any{"type": "object", "properties": map[string]any{
				"type":   map[string]any{"type": "string", "enum": []string{TargetR, TargetATR, TargetPercent}},
				"value":  map[string]any{"type": "number"},
				"period": map[string]any{"type": "integer"},
			}, "required": []string{"type", "value"}, "additionalProperties": false},
			"max_hold_minutes":      map[string]any{"type": "integer", "minimum": 0, "maximum": SessionMinutes},
			"exit":                  map[string]any{"type": "object", "properties": map[string]any{"any": conds(MaxExitConds)}, "additionalProperties": false},
			"opening_range_minutes": map[string]any{"type": "integer", "minimum": 5, "maximum": 120},
			"max_entries_per_day":   map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
			"min_price":             map[string]any{"type": "number", "minimum": 0},
		},
		"required":             []string{"version", "name", "entry", "stop", "target"},
		"additionalProperties": false,
	}
}

// SchemaJSON is Schema as JSON.
func SchemaJSON() json.RawMessage {
	b, _ := json.Marshal(Schema())
	return b
}

// Guide is a compact text description of the spec language for prompts.
func Guide() string {
	var b strings.Builder
	b.WriteString(`A strategy is JSON (version 1). Long only, intraday, 5-minute bars; positions are flat before the close.
- entry.all: 1..8 conditions that must ALL hold on the latest closed bar. entry.any (optional): 2+ conditions of which at least one must hold. At most 8 entry conditions in total.
- A condition is {"left": operand, "op": one of ">", ">=", "<", "<=", "crosses_above", "crosses_below", "right": operand}.
- An operand is a feature {"feature": name, "period": n (only where required), "mult": optional multiplier 0.05..20} or a constant {"value": number}. The left side must be a feature. Price-level features compare with price-level features or constants; other features compare with constants (or use mult). No arithmetic, no division, nothing else.
- window (optional): {"start_minute": a, "end_minute": b} minutes after the 9:30 open when entries are allowed (0..390).
- stop: {"type":"atr","value":0.25..10,"period":2..200} | {"type":"percent","value":0.1..20} | {"type":"range_low"} (opening-range low).
- target: {"type":"r_multiple","value":0.5..10} | {"type":"atr","value":0.25..20,"period":2..200} | {"type":"percent","value":0.1..50}.
- max_hold_minutes: 0 (hold until target/stop/close) or 5..390. exit.any: up to 4 early-exit conditions.
- opening_range_minutes 5..120 (default 15), max_entries_per_day 1..5 (default 1), min_price ≥ 0.
Features (period rule in brackets):
`)
	for _, name := range FeatureNames() {
		fi := features[name]
		p := ""
		switch fi.period {
		case 1:
			p = " [period 2..200 required]"
		case 2:
			p = " [period = sessions 2..30, default 10]"
		}
		kind := ""
		if fi.price {
			kind = " (price level)"
		}
		fmt.Fprintf(&b, "  %s%s%s: %s\n", name, p, kind, fi.doc)
	}
	return b.String()
}
