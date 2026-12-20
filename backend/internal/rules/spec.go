// Package rules is a declarative, versioned language for long-only intraday
// strategies. A Spec is plain JSON data: entry conditions over a fixed
// whitelist of features, a stop, a target, a maximum hold and optional exit
// conditions. Specs are validated strictly and compiled by this package into
// a deterministic strategy.Strategy. Nothing in a Spec is ever executed as
// code: there is no arithmetic beyond an optional positive multiplier, no
// division, no loops and no references outside the whitelist.
package rules

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode"
)

// SpecVersion is the only spec version this package understands.
const SpecVersion = 1

// Limits that keep every spec small and cheap to evaluate.
const (
	MaxSpecBytes      = 16 << 10
	MaxEntryConds     = 8 // all + any together
	MaxExitConds      = 4
	MinPeriod         = 2
	MaxPeriod         = 200
	MaxRVolSessions   = 30
	DefaultRVolPeriod = 10
	DefaultATRPeriod  = 14
	DefaultORMinutes  = 15
	SessionMinutes    = 390
	exitBeforeClose   = 10 // minutes; flatten like the built-in strategies
	maxNameLen        = 60
	maxDescLen        = 500
)

// Feature names (the whitelist).
const (
	FClose      = "close"
	FOpen       = "open"
	FHigh       = "high"
	FLow        = "low"
	FEMA        = "ema"
	FSMA        = "sma"
	FRSI        = "rsi"
	FATR        = "atr"
	FVWAP       = "vwap"
	FRVol       = "rvol"
	FROC        = "roc_pct"
	FORHigh     = "or_high"
	FORLow      = "or_low"
	FMinutes    = "minutes_since_open"
	FPrevClose  = "prev_close"
	FPrevHigh   = "prev_high"
	FPrevLow    = "prev_low"
	FGapPct     = "gap_pct"
	FDayHigh    = "day_high"
	FDayLow     = "day_low"
	FVolume     = "volume"
	FRangePct   = "bar_range_pct"
	FDistVWAPct = "vwap_dist_pct"
)

// featureInfo describes one whitelisted feature.
type featureInfo struct {
	period   int     // 0 = takes no period, 1 = needs 2..200, 2 = rvol lookback sessions
	price    bool    // a price level (comparable with other price levels)
	min, max float64 // bounds for a constant compared with it
	doc      string
}

var features = map[string]featureInfo{
	FClose:      {price: true, min: 0, max: 1e6, doc: "close of the bar"},
	FOpen:       {price: true, min: 0, max: 1e6, doc: "open of the bar"},
	FHigh:       {price: true, min: 0, max: 1e6, doc: "high of the bar"},
	FLow:        {price: true, min: 0, max: 1e6, doc: "low of the bar"},
	FEMA:        {period: 1, price: true, min: 0, max: 1e6, doc: "exponential moving average of closes, period 2..200 bars"},
	FSMA:        {period: 1, price: true, min: 0, max: 1e6, doc: "simple moving average of closes, period 2..200 bars"},
	FRSI:        {period: 1, min: 0, max: 100, doc: "Wilder RSI 0..100, period 2..200 bars"},
	FATR:        {period: 1, price: true, min: 0, max: 1e6, doc: "average true range in dollars, period 2..200 bars"},
	FVWAP:       {price: true, min: 0, max: 1e6, doc: "session VWAP"},
	FRVol:       {period: 2, min: 0, max: 100, doc: "bar volume ÷ average volume at the same time of day over the previous N sessions (period = sessions 2..30, default 10)"},
	FROC:        {period: 1, min: -100, max: 100, doc: "percent change of the close over N bars, period 2..200"},
	FORHigh:     {price: true, min: 0, max: 1e6, doc: "opening-range high (defined once the range has ended)"},
	FORLow:      {price: true, min: 0, max: 1e6, doc: "opening-range low (defined once the range has ended)"},
	FMinutes:    {min: 0, max: SessionMinutes, doc: "minutes from the open to the end of the bar"},
	FPrevClose:  {price: true, min: 0, max: 1e6, doc: "prior session's last regular-hours close"},
	FPrevHigh:   {price: true, min: 0, max: 1e6, doc: "prior session's regular-hours high"},
	FPrevLow:    {price: true, min: 0, max: 1e6, doc: "prior session's regular-hours low"},
	FGapPct:     {min: -100, max: 100, doc: "today's open vs prior close, percent"},
	FDayHigh:    {price: true, min: 0, max: 1e6, doc: "today's high so far, before this bar"},
	FDayLow:     {price: true, min: 0, max: 1e6, doc: "today's low so far, before this bar"},
	FVolume:     {min: 0, max: 1e12, doc: "bar volume in shares"},
	FRangePct:   {min: 0, max: 100, doc: "(high − low) ÷ close of the bar, percent"},
	FDistVWAPct: {min: -100, max: 100, doc: "close vs session VWAP, percent"},
}

// FeatureNames returns the whitelist in a stable order (for prompts and docs).
func FeatureNames() []string {
	return []string{FClose, FOpen, FHigh, FLow, FEMA, FSMA, FRSI, FATR, FVWAP, FRVol, FROC, FORHigh, FORLow,
		FMinutes, FPrevClose, FPrevHigh, FPrevLow, FGapPct, FDayHigh, FDayLow, FVolume, FRangePct, FDistVWAPct}
}

// Comparison operators.
const (
	OpGT          = ">"
	OpGE          = ">="
	OpLT          = "<"
	OpLE          = "<="
	OpCrossAbove  = "crosses_above"
	OpCrossBelow  = "crosses_below"
	StopATR       = "atr"
	StopPercent   = "percent"
	StopRangeLow  = "range_low"
	TargetR       = "r_multiple"
	TargetATR     = "atr"
	TargetPercent = "percent"
)

var ops = map[string]bool{OpGT: true, OpGE: true, OpLT: true, OpLE: true, OpCrossAbove: true, OpCrossBelow: true}

// Operand is either a feature (with an optional period and a positive
// multiplier) or a numeric constant.
type Operand struct {
	Feature string   `json:"feature,omitempty"`
	Period  int      `json:"period,omitempty"`
	Mult    float64  `json:"mult,omitempty"` // 0 = 1; only for features
	Value   *float64 `json:"value,omitempty"`
}

// Condition compares two operands on the current (and, for crosses, the
// previous) bar.
type Condition struct {
	Left  Operand `json:"left"`
	Op    string  `json:"op"`
	Right Operand `json:"right"`
}

// Entry holds the entry rule: every All condition and, if Any is not empty,
// at least one Any condition.
type Entry struct {
	All []Condition `json:"all,omitempty"`
	Any []Condition `json:"any,omitempty"`
}

// Exit holds early-exit conditions; any one closes the position.
type Exit struct {
	Any []Condition `json:"any,omitempty"`
}

// Window restricts entries to minutes since the open (bar end).
type Window struct {
	StartMinute int `json:"start_minute"`
	EndMinute   int `json:"end_minute"`
}

// Stop places the protective stop.
type Stop struct {
	Type   string  `json:"type"`             // atr | percent | range_low
	Value  float64 `json:"value,omitempty"`  // ATR multiple or percent
	Period int     `json:"period,omitempty"` // ATR period (default 14)
}

// Target places the profit target.
type Target struct {
	Type   string  `json:"type"`             // r_multiple | atr | percent
	Value  float64 `json:"value"`            // R multiple, ATR multiple or percent
	Period int     `json:"period,omitempty"` // ATR period (default 14)
}

// Spec is a complete rule strategy.
type Spec struct {
	Version             int     `json:"version"`
	Name                string  `json:"name"`
	Description         string  `json:"description,omitempty"`
	Entry               Entry   `json:"entry"`
	Window              *Window `json:"window,omitempty"`
	Stop                Stop    `json:"stop"`
	Target              Target  `json:"target"`
	MaxHoldMinutes      int     `json:"max_hold_minutes,omitempty"` // 0 = until the session-end exit
	Exit                Exit    `json:"exit,omitzero"`
	OpeningRangeMinutes int     `json:"opening_range_minutes,omitempty"`
	MaxEntriesPerDay    int     `json:"max_entries_per_day,omitempty"` // default 1
	MinPrice            float64 `json:"min_price,omitempty"`
}

// Parse decodes, validates and canonicalises a spec. Unknown fields,
// trailing data and oversized input are rejected.
func Parse(raw []byte) (Spec, error) {
	if len(raw) == 0 {
		return Spec{}, errors.New("empty spec")
	}
	if len(raw) > MaxSpecBytes {
		return Spec{}, fmt.Errorf("spec is larger than %d bytes", MaxSpecBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s Spec
	if err := dec.Decode(&s); err != nil {
		return Spec{}, fmt.Errorf("decode spec: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Spec{}, errors.New("decode spec: trailing data after the JSON object")
	}
	s.canonicalize()
	if err := s.Validate(); err != nil {
		return Spec{}, err
	}
	return s, nil
}

// canonicalize fills defaults so equal logic hashes equally.
func (s *Spec) canonicalize() {
	s.Name = strings.TrimSpace(s.Name)
	s.Description = strings.TrimSpace(s.Description)
	if s.OpeningRangeMinutes == 0 {
		s.OpeningRangeMinutes = DefaultORMinutes
	}
	if s.MaxEntriesPerDay == 0 {
		s.MaxEntriesPerDay = 1
	}
	if s.Stop.Type == StopATR && s.Stop.Period == 0 {
		s.Stop.Period = DefaultATRPeriod
	}
	if s.Target.Type == TargetATR && s.Target.Period == 0 {
		s.Target.Period = DefaultATRPeriod
	}
	fix := func(cs []Condition) {
		for i := range cs {
			for _, o := range []*Operand{&cs[i].Left, &cs[i].Right} {
				if o.Feature != "" && o.Mult == 1 {
					o.Mult = 0
				}
				if o.Feature == FRVol && o.Period == 0 {
					o.Period = DefaultRVolPeriod
				}
			}
		}
	}
	fix(s.Entry.All)
	fix(s.Entry.Any)
	fix(s.Exit.Any)
}

// Validate checks every bound. It is safe to call on untrusted input.
func (s Spec) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if s.Version != SpecVersion {
		bad("version must be %d", SpecVersion)
	}
	if n := len([]rune(s.Name)); n < 3 || n > maxNameLen {
		bad("name must be 3..%d characters", maxNameLen)
	} else if !printable(s.Name) {
		bad("name must be printable text")
	}
	if len([]rune(s.Description)) > maxDescLen || !printable(s.Description) {
		bad("description must be printable text of at most %d characters", maxDescLen)
	}
	if len(s.Entry.All) == 0 {
		bad("entry.all needs at least one condition")
	}
	if n := len(s.Entry.All) + len(s.Entry.Any); n > MaxEntryConds {
		bad("at most %d entry conditions (all + any), got %d", MaxEntryConds, n)
	}
	if len(s.Entry.Any) == 1 {
		bad("entry.any needs two or more conditions (put a single condition in entry.all)")
	}
	if len(s.Exit.Any) > MaxExitConds {
		bad("at most %d exit conditions", MaxExitConds)
	}
	for i, c := range s.Entry.All {
		if err := c.validate(); err != nil {
			bad("entry.all[%d]: %w", i, err)
		}
	}
	for i, c := range s.Entry.Any {
		if err := c.validate(); err != nil {
			bad("entry.any[%d]: %w", i, err)
		}
	}
	for i, c := range s.Exit.Any {
		if err := c.validate(); err != nil {
			bad("exit.any[%d]: %w", i, err)
		}
	}
	if w := s.Window; w != nil {
		if w.StartMinute < 0 || w.EndMinute > SessionMinutes || w.StartMinute >= w.EndMinute {
			bad("window must satisfy 0 <= start_minute < end_minute <= %d", SessionMinutes)
		}
	}
	switch s.Stop.Type {
	case StopATR:
		if !between(s.Stop.Value, 0.25, 10) {
			bad("stop.value (ATR multiple) must be 0.25..10")
		}
		if s.Stop.Period < MinPeriod || s.Stop.Period > MaxPeriod {
			bad("stop.period must be %d..%d", MinPeriod, MaxPeriod)
		}
	case StopPercent:
		if !between(s.Stop.Value, 0.1, 20) {
			bad("stop.value (percent) must be 0.1..20")
		}
		if s.Stop.Period != 0 {
			bad("stop.period is only for atr stops")
		}
	case StopRangeLow:
		if s.Stop.Value != 0 || s.Stop.Period != 0 {
			bad("a range_low stop takes no value or period")
		}
	default:
		bad(`stop.type must be "atr", "percent" or "range_low"`)
	}
	switch s.Target.Type {
	case TargetR:
		if !between(s.Target.Value, 0.5, 10) {
			bad("target.value (R multiple) must be 0.5..10")
		}
		if s.Target.Period != 0 {
			bad("target.period is only for atr targets")
		}
	case TargetATR:
		if !between(s.Target.Value, 0.25, 20) {
			bad("target.value (ATR multiple) must be 0.25..20")
		}
		if s.Target.Period < MinPeriod || s.Target.Period > MaxPeriod {
			bad("target.period must be %d..%d", MinPeriod, MaxPeriod)
		}
	case TargetPercent:
		if !between(s.Target.Value, 0.1, 50) {
			bad("target.value (percent) must be 0.1..50")
		}
		if s.Target.Period != 0 {
			bad("target.period is only for atr targets")
		}
	default:
		bad(`target.type must be "r_multiple", "atr" or "percent"`)
	}
	if s.MaxHoldMinutes != 0 && (s.MaxHoldMinutes < 5 || s.MaxHoldMinutes > SessionMinutes) {
		bad("max_hold_minutes must be 0 (hold until the close) or 5..%d", SessionMinutes)
	}
	if s.OpeningRangeMinutes < 5 || s.OpeningRangeMinutes > 120 {
		bad("opening_range_minutes must be 5..120")
	}
	if s.MaxEntriesPerDay < 1 || s.MaxEntriesPerDay > 5 {
		bad("max_entries_per_day must be 1..5")
	}
	if !between(s.MinPrice, 0, 10000) {
		bad("min_price must be 0..10000")
	}
	return errors.Join(errs...)
}

func (c Condition) validate() error {
	if !ops[c.Op] {
		return fmt.Errorf("op %q is not one of >, >=, <, <=, crosses_above, crosses_below", c.Op)
	}
	if c.Left.Feature == "" {
		return errors.New("left must be a feature")
	}
	if err := c.Left.validate(); err != nil {
		return fmt.Errorf("left: %w", err)
	}
	if err := c.Right.validate(); err != nil {
		return fmt.Errorf("right: %w", err)
	}
	if c.Left == c.Right {
		return errors.New("left and right are the same operand")
	}
	if c.Right.Value != nil {
		fi := features[c.Left.Feature]
		v := *c.Right.Value
		if v < fi.min || v > fi.max {
			return fmt.Errorf("constant %g is outside %g..%g for %s", v, fi.min, fi.max, c.Left.Feature)
		}
	} else {
		lp, rp := features[c.Left.Feature].price, features[c.Right.Feature].price
		if lp != rp && c.Left.Mult == 0 && c.Right.Mult == 0 {
			return fmt.Errorf("%s and %s are in different units", c.Left.Feature, c.Right.Feature)
		}
	}
	return nil
}

func (o Operand) validate() error {
	switch {
	case o.Feature != "" && o.Value != nil:
		return errors.New("an operand is either a feature or a value, not both")
	case o.Value != nil:
		if o.Period != 0 || o.Mult != 0 {
			return errors.New("a value operand takes no period or mult")
		}
		if math.IsNaN(*o.Value) || math.IsInf(*o.Value, 0) || math.Abs(*o.Value) > 1e12 {
			return errors.New("value must be a finite number")
		}
		return nil
	case o.Feature == "":
		return errors.New("operand needs a feature or a value")
	}
	fi, ok := features[o.Feature]
	if !ok {
		return fmt.Errorf("unknown feature %q", o.Feature)
	}
	switch fi.period {
	case 0:
		if o.Period != 0 {
			return fmt.Errorf("%s takes no period", o.Feature)
		}
	case 1:
		if o.Period < MinPeriod || o.Period > MaxPeriod {
			return fmt.Errorf("%s period must be %d..%d", o.Feature, MinPeriod, MaxPeriod)
		}
	case 2:
		if o.Period < MinPeriod || o.Period > MaxRVolSessions {
			return fmt.Errorf("%s period (sessions) must be %d..%d", o.Feature, MinPeriod, MaxRVolSessions)
		}
	}
	if o.Mult != 0 && !between(o.Mult, 0.05, 20) {
		return errors.New("mult must be 0.05..20")
	}
	return nil
}

func between(v, lo, hi float64) bool { return !math.IsNaN(v) && v >= lo && v <= hi }

func printable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Hash identifies the spec's trading logic (name and description excluded),
// so the same rules proposed twice under different names dedupe.
func (s Spec) Hash() string {
	logic := s
	logic.Name, logic.Description = "", ""
	b, _ := json.Marshal(logic)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// ID is the strategy ID: "rules-<slug>-<hash6>" (at most 34 characters).
func (s Spec) ID() string { return "rules-" + slug(s.Name, 20) + "-" + s.Hash()[:6] }

// IsRuleID reports whether id names a rule strategy.
func IsRuleID(id string) bool { return strings.HasPrefix(id, "rules-") }

func slug(name string, n int) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if b.Len() >= n {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "spec"
	}
	return out
}

// JSON returns the canonical JSON of the spec.
func (s Spec) JSON() json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// conditions returns every condition (entry all, entry any, exit any).
func (s Spec) conditions() []Condition {
	out := make([]Condition, 0, len(s.Entry.All)+len(s.Entry.Any)+len(s.Exit.Any))
	out = append(out, s.Entry.All...)
	out = append(out, s.Entry.Any...)
	return append(out, s.Exit.Any...)
}
