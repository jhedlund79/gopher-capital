package backtest

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/scanner"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// SymbolDiag explains what the scanner saw for one symbol during a run, so
// a run with few or no trades can be understood.
type SymbolDiag struct {
	BarsInRange  int            `json:"bars_in_range"`
	Scans        int            `json:"scans"`         // bar closes evaluated
	Evaluated    int            `json:"evaluated"`     // scans with usable data
	EntrySignals int            `json:"entry_signals"` // all entry conditions passed
	Skipped      map[string]int `json:"skipped"`       // scans not evaluated, by reason
	FailedChecks map[string]int `json:"failed_checks"` // entry conditions that failed, by name (a scan can fail several)
	RiskBlocked  map[string]int `json:"risk_blocked"`  // entry signals blocked by a risk rule, by rule
}

// BuyHold is how the stock itself moved over the range.
type BuyHold struct {
	FirstOpen float64 `json:"first_open"`
	LastClose float64 `json:"last_close"`
	ReturnPct float64 `json:"return_pct"`
}

type diagnostics map[string]*SymbolDiag

func (d diagnostics) get(sym string) *SymbolDiag {
	sd := d[sym]
	if sd == nil {
		sd = &SymbolDiag{Skipped: map[string]int{}, FailedChecks: map[string]int{}, RiskBlocked: map[string]int{}}
		d[sym] = sd
	}
	return sd
}

func (d diagnostics) record(r scanner.Result) {
	for _, s := range r.Symbols {
		sd := d.get(s.Symbol)
		sd.Scans++
		switch {
		case s.Skipped != "":
			sd.Skipped[skipReason(s.Skipped)]++
		case s.Evaluation == nil:
			sd.Skipped["not evaluated"]++
		case s.Evaluation.Note != "":
			sd.Skipped["not enough history"]++
		default:
			sd.Evaluated++
			if s.Evaluation.Action == strategy.ActionEnterLong {
				sd.EntrySignals++
			}
			for _, c := range s.Evaluation.Entry {
				if !c.Passed {
					sd.FailedChecks[c.Name]++
				}
			}
		}
	}
}

func skipReason(s string) string {
	s = strings.TrimPrefix(s, "data quality: ")
	switch {
	case strings.HasPrefix(s, "coverage"):
		return "low data coverage"
	case strings.HasPrefix(s, "newest complete bar"), s == "stale data":
		return "stale data (gap in bars)"
	case strings.HasPrefix(s, "no bars"):
		return "no bars"
	}
	if i := strings.IndexByte(s, ':'); i > 0 {
		return s[:i]
	}
	return s
}

func (d diagnostics) out() map[string]SymbolDiag {
	o := map[string]SymbolDiag{}
	for k, v := range d {
		o[k] = *v
	}
	return o
}

// explainNoTrades turns the diagnostics into plain-language warnings.
func explainNoTrades(d map[string]SymbolDiag, symbols []string) []string {
	var out []string
	for _, sym := range symbols {
		sd, ok := d[sym]
		if !ok || sd.BarsInRange == 0 {
			continue // already warned about missing bars
		}
		if sd.Evaluated == 0 {
			out = append(out, fmt.Sprintf("%s: the data was never usable (%s)", sym, topKeys(sd.Skipped, 2)))
			continue
		}
		if sd.EntrySignals == 0 {
			out = append(out, fmt.Sprintf("%s: no bar met every entry rule; most often failed: %s", sym, topKeys(sd.FailedChecks, 3)))
		}
	}
	return out
}

func topKeys(m map[string]int, n int) string {
	type kv struct {
		k string
		v int
	}
	var all []kv
	for k, v := range m {
		all = append(all, kv{k, v})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].v > all[j].v || all[i].v == all[j].v && all[i].k < all[j].k })
	var parts []string
	for i := 0; i < len(all) && i < n; i++ {
		parts = append(parts, fmt.Sprintf("%s ×%d", all[i].k, all[i].v))
	}
	if len(parts) == 0 {
		return "unknown"
	}
	return strings.Join(parts, ", ")
}

// buyAndHold computes each symbol's move and an equal-weight buy-and-hold
// equity curve (fractional shares, no costs) sampled at each session close.
func buyAndHold(bars map[string][]market.Bar, symbols []string, sessions []market.Session, capital money.Cents) (map[string]BuyHold, []EquityPoint) {
	bh := map[string]BuyHold{}
	first := map[string]float64{}
	start, end := sessions[0].Open, sessions[len(sessions)-1].Close
	for _, sym := range symbols {
		var f, l float64
		for _, b := range bars[sym] {
			if b.Start.Before(start) || !b.Start.Before(end) {
				continue
			}
			if f == 0 {
				f = b.Open
			}
			l = b.Close
		}
		if f > 0 {
			first[sym] = f
			bh[sym] = BuyHold{FirstOpen: f, LastClose: l, ReturnPct: round2((l/f - 1) * 100)}
		}
	}
	if len(first) == 0 {
		return bh, nil
	}
	alloc := float64(capital) / float64(len(first))
	var curve []EquityPoint
	for _, s := range sessions {
		total := 0.0
		for sym, f := range first {
			px := lastCloseBefore(bars[sym], s.Close)
			if px == 0 {
				px = f
			}
			total += alloc * px / f
		}
		curve = append(curve, EquityPoint{Time: s.Close, Equity: money.Cents(total + 0.5)})
	}
	return bh, curve
}

func lastCloseBefore(bars []market.Bar, t time.Time) float64 {
	i := sort.Search(len(bars), func(i int) bool { return !bars[i].Start.Before(t) })
	if i == 0 {
		return 0
	}
	return bars[i-1].Close
}
