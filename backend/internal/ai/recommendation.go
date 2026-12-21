// Package ai provides local-model analysis of strategy candidates. The model
// is an advisor only: it returns a validated Recommendation that later code
// may use to veto an entry, but it cannot place orders, change risk limits or
// balances, or see credentials. Any failure produces no recommendation.
package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Action values the model may return.
const (
	ActionBuy      = "BUY"
	ActionSell     = "SELL"
	ActionHold     = "HOLD"
	ActionNoAction = "NO_ACTION"
)

// Recommendation is the only structure accepted from a model.
type Recommendation struct {
	Symbol                 string   `json:"symbol"`
	Action                 string   `json:"action"`
	Confidence             float64  `json:"confidence"`
	Reasoning              string   `json:"reasoning"`
	RiskFlags              []string `json:"risk_flags"`
	SuggestedHoldingPeriod string   `json:"suggested_holding_period"`
}

// Schema is the JSON schema sent to the model (Ollama structured outputs).
var Schema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "symbol": {"type": "string"},
    "action": {"type": "string", "enum": ["BUY", "SELL", "HOLD", "NO_ACTION"]},
    "confidence": {"type": "number", "minimum": 0, "maximum": 1},
    "reasoning": {"type": "string"},
    "risk_flags": {"type": "array", "items": {"type": "string"}},
    "suggested_holding_period": {"type": "string", "enum": ["intraday", "multi_day", "none"]}
  },
  "required": ["symbol", "action", "confidence", "reasoning", "risk_flags", "suggested_holding_period"],
  "additionalProperties": false
}`)

// ErrInvalidOutput wraps every validation failure.
var ErrInvalidOutput = errors.New("invalid model output")

// ParseRecommendation strictly decodes and validates model output. Unknown
// fields, wrong types, out-of-range values, a different symbol or trailing
// data all fail.
func ParseRecommendation(raw, wantSymbol string) (Recommendation, error) {
	raw = strings.TrimSpace(raw)
	// Some models wrap JSON in a markdown fence despite instructions.
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "```json"), "```")
	raw = strings.TrimSpace(strings.TrimSuffix(raw, "```"))
	if len(raw) > 16<<10 {
		return Recommendation{}, fmt.Errorf("%w: response too large (%d bytes)", ErrInvalidOutput, len(raw))
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	var r Recommendation
	if err := dec.Decode(&r); err != nil {
		return Recommendation{}, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	if dec.More() {
		return Recommendation{}, fmt.Errorf("%w: trailing data after JSON object", ErrInvalidOutput)
	}
	// Required fields: detect absence (zero values) explicitly.
	var present map[string]json.RawMessage
	_ = json.Unmarshal([]byte(raw), &present)
	for _, k := range []string{"symbol", "action", "confidence", "reasoning", "risk_flags", "suggested_holding_period"} {
		if _, ok := present[k]; !ok {
			return Recommendation{}, fmt.Errorf("%w: missing field %q", ErrInvalidOutput, k)
		}
	}
	var errs []error
	if !strings.EqualFold(strings.TrimSpace(r.Symbol), wantSymbol) {
		errs = append(errs, fmt.Errorf("symbol %q does not match %q", r.Symbol, wantSymbol))
	}
	r.Symbol = wantSymbol
	switch r.Action {
	case ActionBuy, ActionSell, ActionHold, ActionNoAction:
	default:
		errs = append(errs, fmt.Errorf("action %q not allowed", r.Action))
	}
	if !(r.Confidence >= 0 && r.Confidence <= 1) {
		errs = append(errs, fmt.Errorf("confidence %v outside 0..1", r.Confidence))
	}
	r.Reasoning = strings.TrimSpace(r.Reasoning)
	if r.Reasoning == "" || utf8.RuneCountInString(r.Reasoning) > 2000 {
		errs = append(errs, errors.New("reasoning must be 1..2000 characters"))
	}
	if len(r.RiskFlags) > 10 {
		errs = append(errs, errors.New("at most 10 risk flags"))
	}
	for _, f := range r.RiskFlags {
		if utf8.RuneCountInString(f) > 200 {
			errs = append(errs, errors.New("risk flag longer than 200 characters"))
		}
	}
	if r.RiskFlags == nil {
		r.RiskFlags = []string{}
	}
	switch r.SuggestedHoldingPeriod {
	case "intraday", "multi_day", "none":
	default:
		errs = append(errs, fmt.Errorf("suggested_holding_period %q not allowed", r.SuggestedHoldingPeriod))
	}
	if err := errors.Join(errs...); err != nil {
		return Recommendation{}, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	return r, nil
}
