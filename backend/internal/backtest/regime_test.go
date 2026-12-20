package backtest

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/regime"
)

// regimeSource adds SPY daily bars (and no SPY intraday bars) to fakeSource.
type regimeSource struct {
	*fakeSource
	daily []market.Bar
}

func (r regimeSource) StoredBars(ctx context.Context, sym string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	if tf == regime.DailyTimeframe {
		var out []market.Bar
		for _, b := range r.daily {
			if b.Symbol == sym && !b.Start.Before(from) && b.Start.Before(to) {
				out = append(out, b)
			}
		}
		return out, nil
	}
	return r.fakeSource.StoredBars(ctx, sym, tf, from, to)
}

func spyDaily(f func(i int) float64) []market.Bar {
	var out []market.Bar
	start := time.Date(2026, 7, 1, 5, 0, 0, 0, time.UTC)
	for i := range 180 {
		c := f(i)
		out = append(out, market.Bar{Symbol: "SPY", Timeframe: regime.DailyTimeframe, Start: start.AddDate(0, 0, i), Open: c, High: c, Low: c, Close: c})
	}
	return out
}

func TestRunRegimeFilter(t *testing.T) {
	ctx := context.Background()
	req := Request{Name: "t", Symbols: []string{"AAA", "BBB"}, From: "2026-11-16", To: "2026-12-11"}
	base, err := Run(ctx, newFakeSource("AAA", "BBB"), scratch, testConfig(t), req)
	if err != nil || base.Metrics.Trades == 0 {
		t.Fatalf("baseline: %v %+v", err, base.Metrics)
	}
	rc := regime.DefaultConfig()

	// Uptrend: risk_on every day, so the same trades as without the filter.
	up := regimeSource{newFakeSource("AAA", "BBB"), spyDaily(func(i int) float64 { return 300 + float64(i) })}
	cfg := testConfig(t)
	cfg.Regime = &rc
	res, err := Run(ctx, up, scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Metrics.Trades != base.Metrics.Trades || res.Metrics.RejectionReasons["market_regime"] != 0 || res.Assumptions["market_regime"] == "off" {
		t.Fatalf("risk-on changed results: %+v vs %+v", res.Metrics, base.Metrics)
	}
	if res.Fingerprint == base.Fingerprint {
		t.Fatal("regime config must change the fingerprint")
	}

	// Downtrend: risk_off every day blocks every entry.
	down := regimeSource{newFakeSource("AAA", "BBB"), spyDaily(func(i int) float64 { return 500 - float64(i) })}
	res, err = Run(ctx, down, scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Metrics.Trades != 0 || res.Metrics.RejectionReasons["market_regime"] == 0 {
		t.Fatalf("risk-off should block entries: %+v", res.Metrics)
	}

	// Shrink instead of block: trades happen, but smaller.
	shrink := rc
	shrink.RiskOffAction, shrink.RiskOffSizePct = regime.ActionShrink, 50
	cfg.Regime = &shrink
	res, err = Run(ctx, down, scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Metrics.Trades == 0 || res.Metrics.RejectionReasons["market_regime"] != 0 {
		t.Fatalf("shrink should still trade: %+v", res.Metrics)
	}
	if res.Trades[0].Qty >= base.Trades[0].Qty && res.Trades[0].Symbol == base.Trades[0].Symbol {
		t.Fatalf("shrink should reduce size: %s vs %s", res.Trades[0].Qty, base.Trades[0].Qty)
	}

	// No daily history: warned and treated as neutral (full size by default).
	cfg.Regime = &rc
	res, err = Run(ctx, newFakeSource("AAA", "BBB"), scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Metrics.Trades != base.Metrics.Trades || len(res.Warnings) == 0 {
		t.Fatalf("unknown regime: %+v %v", res.Metrics, res.Warnings)
	}
}
