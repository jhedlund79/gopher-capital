package backtest

import (
	"context"
	"fmt"
	"hash"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/regime"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

// dailyBars is an in-memory 1Day bar source for the regime filter.
type dailyBars map[string][]market.Bar

func (d dailyBars) StoredBars(_ context.Context, sym string, _ market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	var out []market.Bar
	for _, b := range d[sym] {
		if !b.Start.Before(from) && b.Start.Before(to) {
			out = append(out, b)
		}
	}
	return out, nil
}

// regimeHistoryDays is how far before a replay the daily index bars go back.
func regimeHistoryDays(rc regime.Config) int { return rc.SlowEMA*2 + 40 }

// setupRegime loads the index bars the regime filter needs and returns the
// entry filter (nil when the filter is off). Index intraday bars are added
// to the replay so they are only visible once complete; daily bars are
// filtered by regime.Evaluate to sessions before the simulated date.
func setupRegime(ctx context.Context, src Source, rp *replay, cfg Config, sessions []market.Session, splits []market.Split, h hash.Hash) (simulation.EntryFilter, []string, error) {
	if cfg.Regime == nil || !cfg.Regime.Enabled {
		return nil, nil, nil
	}
	rc := *cfg.Regime
	fmt.Fprintf(h, "regime%+v|", rc)
	first, last := sessions[0], sessions[len(sessions)-1]
	daily := dailyBars{}
	var warnings []string
	for _, sym := range rc.Symbols {
		db, err := src.StoredBars(ctx, sym, regime.DailyTimeframe, first.Open.AddDate(0, 0, -regimeHistoryDays(rc)), last.Close)
		if err != nil {
			return nil, nil, err
		}
		sort.Slice(db, func(i, j int) bool { return db[i].Start.Before(db[j].Start) })
		splitAdjust(sym, db, splits, last.Date)
		if d := suspectSplits(db); len(d) > 0 {
			warnings = append(warnings, fmt.Sprintf("market regime: %s roughly halved or doubled overnight on %s with no known split.", sym, strings.Join(d, ", ")))
		}
		daily[sym] = db
		before := 0
		for _, b := range db {
			if market.ExchangeDate(b.Start) < first.Date {
				before++
			}
			fmt.Fprintf(h, "%s%d%.4f", sym, b.Start.Unix(), b.Close)
		}
		if before < rc.SlowEMA {
			warnings = append(warnings, fmt.Sprintf("market regime: only %d %s daily bars before %s (need %d); early sessions are treated as neutral. Download missing history to fix.",
				before, sym, first.Date, rc.SlowEMA))
		}
		if _, ok := rp.bars[sym]; !ok {
			ib, err := src.StoredBars(ctx, sym, cfg.Timeframe, first.Open.AddDate(0, 0, -1), last.Close.Add(time.Hour))
			if err != nil {
				return nil, nil, err
			}
			sort.Slice(ib, func(i, j int) bool { return ib[i].Start.Before(ib[j].Start) })
			splitAdjust(sym, ib, splits, last.Date)
			rp.bars[sym] = ib
			for _, b := range ib {
				fmt.Fprintf(h, "%s%d%.4f%.4f", sym, b.Start.Unix(), b.High, b.Close)
			}
			if len(ib) == 0 {
				warnings = append(warnings, fmt.Sprintf("market regime: no %s %s bars stored for this range; the intraday drawdown rule cannot fire.", sym, cfg.Timeframe))
			}
		}
	}
	var cachedAt time.Time
	var cached *risk.Gate
	filter := func(ctx context.Context, _ string, now time.Time) []risk.Gate {
		if !now.Equal(cachedAt) {
			sess, _ := rp.cal.SessionAt(now)
			cached, cachedAt = regime.Evaluate(ctx, rc, daily, rp, cfg.Timeframe, sess, now).Gate(), now
		}
		if cached == nil {
			return nil
		}
		return []risk.Gate{*cached}
	}
	return filter, slices.Clip(warnings), nil
}
