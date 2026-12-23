package backtest

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

// Without costs every fill is at a bar's close or at the stop, to the
// nearest cent, and nothing is charged.
func TestRunWithoutCosts(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("AAA", "BBB")
	req := Request{Symbols: []string{"AAA", "BBB"}, From: "2026-11-16", To: "2026-12-11"}
	with, err := Run(ctx, src, scratch, testConfig(t), req)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	cfg.Execution.CommissionCents, cfg.Execution.MinSlippageCents = 100, 5 // ignored
	cfg.NoCosts = true
	free, err := Run(ctx, src, scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if with.Metrics.Trades == 0 || free.Metrics.Trades == 0 || free.Metrics.Fees != 0 || with.Metrics.Fees == 0 {
		t.Fatalf("with %+v\nfree %+v", with.Metrics, free.Metrics)
	}
	closes := map[money.Cents]bool{}
	for _, sym := range req.Symbols {
		for _, b := range src.bars[sym] {
			closes[money.Nearest(b.Close)] = true
		}
	}
	for _, tr := range free.Trades {
		if tr.Fees != 0 || !closes[money.Nearest(tr.EntryPrice)] || (tr.ExitReason != "stop" && !closes[money.Nearest(tr.ExitPrice)]) {
			t.Errorf("fill away from the bar close: %+v", tr)
		}
	}
	if with.Trades[0].EntryPrice <= free.Trades[0].EntryPrice {
		t.Errorf("first entry with costs %.2f, without %.2f", with.Trades[0].EntryPrice, free.Trades[0].EntryPrice)
	}
	if free.Metrics.NetPnL <= with.Metrics.NetPnL {
		t.Errorf("net without costs %v, with costs %v", free.Metrics.NetPnL, with.Metrics.NetPnL)
	}
	// Labelled, and not usable as a normal run.
	if !slices.Contains(free.Warnings, NoCostsWarning) || free.Assumptions["no_costs"] != true || free.Assumptions["slippage_bps"] != 0.0 {
		t.Errorf("not labelled: %v %v", free.Warnings, free.Assumptions)
	}
	if _, ok := free.Assumptions["spread_bps_average"]; ok || free.Fingerprint == with.Fingerprint {
		t.Error("looks like a run with costs")
	}
	if _, ok := with.Assumptions["no_costs"]; ok || slices.Contains(with.Warnings, NoCostsWarning) {
		t.Error("the run with costs is labelled as free")
	}
}

func TestOldPriceHasNoSpreadWithoutCosts(t *testing.T) {
	last := market.Bar{Symbol: "X", Timeframe: "5Min", Start: time.Date(2026, 11, 16, 15, 0, 0, 0, time.UTC), Close: 50}
	r := &replay{bars: map[string][]market.Bar{"X": {last}}, tf: "5Min", tfDur: 5 * time.Minute, spreadBps: 10, noCosts: true, now: last.Start.Add(30 * time.Minute)}
	p, err := (&simulation.Pricer{M: r, Timeframe: "5Min", FallbackSpreadBps: 20}).Price(context.Background(), "X")
	if err != nil || p.Source != "bar_fallback" || p.Bid != 50 || p.Ask != 50 {
		t.Errorf("%+v %v", p, err)
	}
}

func TestEdgeAndVerdict(t *testing.T) {
	run := func(net money.Cents, pnl ...money.Cents) Result {
		r := Result{Metrics: Metrics{NetPnL: net}}
		for i := range 40 {
			r.Trades = append(r.Trades, broker.Trade{EntryPrice: 100, Qty: money.WholeShares(1), NetPnL: pnl[i%len(pnl)]})
		}
		return r
	}
	e := EdgeOf(run(0, 30, -10).Trades) // +30 and -10 bps: mean 10, sd 20
	if e.Trades != 40 || math.Abs(e.MeanBps-10) > 1e-9 || math.Abs(e.StdErrBps-20/math.Sqrt(39)) > 1e-9 {
		t.Errorf("%+v", e)
	}
	few := run(100, 30)
	few.Trades = few.Trades[:10]
	for want, r := range map[string]Result{
		"Too few":    few,
		"No edge":    run(-100, -30, 10),
		"Not proven": run(20, 101, -100),
		"An edge":    run(400, 30, -10),
	} {
		if got := NoCostsVerdict(r); !strings.HasPrefix(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
	}
	if EdgeOf(nil) != (Edge{}) {
		t.Error("no trades")
	}
}
