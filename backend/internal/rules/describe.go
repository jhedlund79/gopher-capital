package rules

import (
	"fmt"
	"strconv"
	"strings"
)

// Describe renders a spec as plain-English sentences (for the dashboard
// and for prompts). It never fails: the spec is assumed valid.
func Describe(s Spec) []string {
	out := []string{}
	conds := func(cs []Condition) string {
		parts := make([]string, 0, len(cs))
		for _, c := range cs {
			parts = append(parts, ConditionText(c))
		}
		return strings.Join(parts, "; ")
	}
	if len(s.Entry.All) == 1 {
		out = append(out, "Buy when "+conds(s.Entry.All)+".")
	} else {
		out = append(out, "Buy when all of these hold: "+conds(s.Entry.All)+".")
	}
	if len(s.Entry.Any) > 0 {
		out = append(out, "…and at least one of: "+conds(s.Entry.Any)+".")
	}
	if w := s.Window; w != nil {
		out = append(out, fmt.Sprintf("Only enter between %d and %d minutes after the open.", w.StartMinute, w.EndMinute))
	}
	if s.MinPrice > 0 {
		out = append(out, fmt.Sprintf("Only stocks priced at least $%s.", num(s.MinPrice)))
	}
	switch s.Stop.Type {
	case StopATR:
		out = append(out, fmt.Sprintf("Stop: %s × ATR(%d) below the entry.", num(s.Stop.Value), s.Stop.Period))
	case StopPercent:
		out = append(out, fmt.Sprintf("Stop: %s%% below the entry.", num(s.Stop.Value)))
	case StopRangeLow:
		out = append(out, fmt.Sprintf("Stop: at the low of the first %d minutes.", s.OpeningRangeMinutes))
	}
	switch s.Target.Type {
	case TargetR:
		out = append(out, fmt.Sprintf("Target: %sR (%s × the risk above the entry).", num(s.Target.Value), num(s.Target.Value)))
	case TargetATR:
		out = append(out, fmt.Sprintf("Target: %s × ATR(%d) above the entry.", num(s.Target.Value), s.Target.Period))
	case TargetPercent:
		out = append(out, fmt.Sprintf("Target: %s%% above the entry.", num(s.Target.Value)))
	}
	if len(s.Exit.Any) > 0 {
		out = append(out, "Sell early if any of: "+conds(s.Exit.Any)+".")
	}
	if s.MaxHoldMinutes > 0 {
		out = append(out, fmt.Sprintf("Sell after at most %d minutes in the trade.", s.MaxHoldMinutes))
	}
	entries := "one entry"
	if s.MaxEntriesPerDay > 1 {
		entries = fmt.Sprintf("%d entries", s.MaxEntriesPerDay)
	}
	out = append(out, fmt.Sprintf("At most %s per stock per day; flat %d minutes before the close.", entries, exitBeforeClose))
	return out
}

// ConditionText renders one condition.
func ConditionText(c Condition) string {
	return operandLabel(c.Left) + " " + opWord(c.Op) + " " + operandLabel(c.Right)
}

func opWord(op string) string {
	switch op {
	case OpGT:
		return "is above"
	case OpGE:
		return "is at or above"
	case OpLT:
		return "is below"
	case OpLE:
		return "is at or below"
	case OpCrossAbove:
		return "crosses above"
	case OpCrossBelow:
		return "crosses below"
	}
	return op
}

func operandLabel(o Operand) string {
	if o.Value != nil {
		return num(*o.Value)
	}
	var l string
	switch o.Feature {
	case FClose:
		l = "the price"
	case FOpen:
		l = "the bar's open"
	case FHigh:
		l = "the bar's high"
	case FLow:
		l = "the bar's low"
	case FEMA:
		l = fmt.Sprintf("EMA(%d)", o.Period)
	case FSMA:
		l = fmt.Sprintf("SMA(%d)", o.Period)
	case FRSI:
		l = fmt.Sprintf("RSI(%d)", o.Period)
	case FATR:
		l = fmt.Sprintf("ATR(%d)", o.Period)
	case FVWAP:
		l = "VWAP"
	case FRVol:
		l = fmt.Sprintf("relative volume (vs %d sessions)", o.Period)
	case FROC:
		l = fmt.Sprintf("the %d-bar change %%", o.Period)
	case FORHigh:
		l = "the opening-range high"
	case FORLow:
		l = "the opening-range low"
	case FMinutes:
		l = "minutes since the open"
	case FPrevClose:
		l = "yesterday's close"
	case FPrevHigh:
		l = "yesterday's high"
	case FPrevLow:
		l = "yesterday's low"
	case FGapPct:
		l = "the opening gap %"
	case FDayHigh:
		l = "today's high so far"
	case FDayLow:
		l = "today's low so far"
	case FVolume:
		l = "bar volume"
	case FRangePct:
		l = "the bar's range %"
	case FDistVWAPct:
		l = "the distance from VWAP %"
	default:
		l = o.Feature
	}
	if o.Mult != 0 && o.Mult != 1 {
		return num(o.Mult) + " × " + l
	}
	return l
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
