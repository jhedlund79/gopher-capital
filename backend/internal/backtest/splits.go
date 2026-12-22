package backtest

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// Bars are stored unadjusted, so a split shows up as a price jump that never
// happened. A replay restates every bar before a split's ex-date in the
// shares of the end of the range: price ÷ ratio, volume × ratio (D-065).

// splitAdjust restates bars (sorted by start) in place for sym's splits with
// an ex-date up to last (an exchange date), and returns the splits applied.
func splitAdjust(sym string, bars []market.Bar, splits []market.Split, last string) []market.Split {
	var applied []market.Split
	if len(bars) == 0 {
		return nil
	}
	first := market.ExchangeDate(bars[0].Start)
	for _, s := range splits {
		k := s.Ratio()
		if s.Symbol != sym || k <= 0 || k == 1 || math.IsInf(k, 0) || s.ExDate <= first || s.ExDate > last {
			continue
		}
		for i := range bars {
			b := &bars[i]
			if market.ExchangeDate(b.Start) >= s.ExDate {
				break
			}
			b.Open, b.High, b.Low, b.Close, b.VWAP = b.Open/k, b.High/k, b.Low/k, b.Close/k, b.VWAP/k
			b.Volume = int64(math.Round(float64(b.Volume) * k))
		}
		applied = append(applied, s)
	}
	return applied
}

// suspectSplits finds overnight moves that look like an unknown split: the
// price roughly halves (or more) or doubles between two sessions.
func suspectSplits(bars []market.Bar) []string {
	var out []string
	for i := 1; i < len(bars); i++ {
		a, b := bars[i-1], bars[i]
		if a.Close <= 0 || b.Open <= 0 || market.ExchangeDate(a.Start) == market.ExchangeDate(b.Start) {
			continue
		}
		if r := a.Close / b.Open; r > 1.8 || r < 1/1.8 {
			out = append(out, market.ExchangeDate(b.Start))
		}
	}
	return out
}

// SplitScope is what a split lookup for a replay from an exchange date must
// cover: the symbols, with the regime filter's index symbols, and the first
// day of any bar loaded, with its longer daily history.
func SplitScope(cfg Config, symbols []string, from string) ([]string, string, error) {
	day, err := time.ParseInLocation(time.DateOnly, from, market.Exchange)
	if err != nil {
		return nil, "", err
	}
	syms, start := slices.Clone(symbols), day.AddDate(0, 0, -31)
	if rc := cfg.Regime; rc != nil && rc.Enabled {
		for _, s := range rc.Symbols {
			if !slices.Contains(syms, s) {
				syms = append(syms, s)
			}
		}
		if d := day.AddDate(0, 0, -regimeHistoryDays(*rc)-1); d.Before(start) {
			start = d
		}
	}
	return syms, start.Format(time.DateOnly), nil
}

// loadSplits asks for the splits in the replayed history. Not knowing them is
// a warning, not a failure: the replay still runs on the prices as stored.
func loadSplits(ctx context.Context, cfg Config, symbols []string, from, to string) ([]market.Split, string) {
	if cfg.Splits == nil {
		return nil, "Stock splits were not checked (no Alpaca connection), so a split in this range would look like a real price jump."
	}
	list, err := cfg.Splits(ctx, symbols, from, to)
	if err != nil {
		return nil, "Stock splits could not be checked (" + err.Error() + "), so a split in this range would look like a real price jump."
	}
	return list, ""
}

// splitsOnce looks the splits of a whole comparison up once, so every variant
// is replayed on the same prices even if a later lookup would fail (or work).
func splitsOnce(lookup func(context.Context, []string, string, string) ([]market.Split, error), from, to string) func(context.Context, []string, string, string) ([]market.Split, error) {
	if lookup == nil {
		return nil
	}
	var done bool
	var list []market.Split
	var err error
	return func(ctx context.Context, symbols []string, _, _ string) ([]market.Split, error) {
		if !done {
			list, err = lookup(ctx, symbols, from, to)
			done = true
		}
		return list, err
	}
}

func describeSplits(list []market.Split) string {
	if len(list) == 0 {
		return "none in range"
	}
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = fmt.Sprintf("%s %g-for-%g on %s", s.Symbol, s.NewRate, s.OldRate, s.ExDate)
	}
	return strings.Join(out, ", ") + ": earlier prices restated in new shares"
}
