package backtest

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/regime"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

// bouncyBars is a random walk traded at bid or ask: many small trades per
// bar, each on one side of a spread of spreadBps.
func bouncyBars(seed uint64, sessions int, spreadBps, stepBps float64) []market.Bar {
	rng := rand.New(rand.NewPCG(seed, 7))
	mid, half := 50.0, spreadBps/2/1e4
	var out []market.Bar
	open := time.Date(2026, 11, 2, 14, 30, 0, 0, time.UTC)
	for d := range sessions {
		for k := range 78 {
			b := market.Bar{Symbol: "X", Start: open.AddDate(0, 0, d).Add(time.Duration(k) * 5 * time.Minute), Low: math.Inf(1)}
			for i := range 60 {
				mid *= 1 + rng.NormFloat64()*stepBps/1e4
				p := mid * (1 + half)
				if rng.IntN(2) == 0 {
					p = mid * (1 - half)
				}
				if i == 0 {
					b.Open = p
				}
				b.High, b.Low, b.Close = math.Max(b.High, p), math.Min(b.Low, p), p
			}
			out = append(out, b)
		}
	}
	return out
}

func TestEstimateSpread(t *testing.T) {
	tf := 5 * time.Minute
	for _, want := range []float64{30, 60, 120} {
		var sum float64
		for seed := range uint64(10) {
			sum += estimateSpreadBps(bouncyBars(seed, 10, want, 2), tf)
		}
		if got := sum / 10; math.Abs(got-want) > want*0.2 {
			t.Errorf("spread %.0f bps estimated as %.1f", want, got)
		}
	}
	// No spread: price noise alone must not invent a wide one.
	for seed := range uint64(20) {
		if got := estimateSpreadBps(bouncyBars(seed, 10, 0, 2), tf); got > 10 {
			t.Errorf("seed %d: no spread estimated as %.1f bps", seed, got)
		}
	}
	if got := estimateSpreadBps(bouncyBars(1, 2, 60, 2), tf); got != 0 {
		t.Errorf("too little data gave %.1f", got)
	}
}

func TestSpreadUsesEarlierDaysOnlyAndNeverNarrows(t *testing.T) {
	calm, wide := bouncyBars(3, 10, 0, 0.5), bouncyBars(4, 20, 80, 2)
	var sessions []market.Session
	for d := range 20 {
		open := wide[d*78].Start
		sessions = append(sessions, market.Session{Date: open.Format(time.DateOnly), Open: open, Close: open.Add(390 * time.Minute)})
	}
	r := &replay{cal: market.NewCalendar(sessions, sessions[0].Date, sessions[19].Date), bars: map[string][]market.Bar{"CALM": calm, "WIDE": wide}, tfDur: 5 * time.Minute, spreadBps: 10}
	r.now = wide[0].Start
	if got := r.spreadFor("WIDE"); got != 10 {
		t.Errorf("first day has no history, spread %.1f, want the flat 10", got)
	}
	r.now = wide[10*78].Start
	before := r.spreadFor("WIDE")
	if before < 60 || r.spreadFor("CALM") != 10 {
		t.Errorf("wide %.1f calm %.1f", before, r.spreadFor("CALM"))
	}
	for i := 10 * 78; i < len(wide); i++ { // changing the future changes nothing
		wide[i].High *= 1.5
	}
	r.spreads = nil
	if got := r.spreadFor("WIDE"); got != before {
		t.Errorf("look-ahead: %.2f became %.2f", before, got)
	}
	// Thin after-hours bars with a wide bounce do not count.
	var withLate []market.Bar
	for d := range 10 {
		withLate = append(withLate, calm[d*78:(d+1)*78]...)
		for k, b := range bouncyBars(uint64(d), 1, 150, 2) {
			b.Start = sessions[d].Close.Add(time.Duration(k) * 5 * time.Minute)
			withLate = append(withLate, b)
		}
	}
	r.bars["CALM"], r.spreads = withLate, nil
	if got := r.spreadFor("CALM"); got != 10 {
		t.Errorf("after-hours bars raised the spread to %.1f", got)
	}
	if got := r.HalfSpread("CALM", 4); got != 0.005 {
		t.Errorf("half spread of a $4 stock %.4f, want half a cent", got)
	}
}

// A 4-for-1 split in the middle of a run must give the same trades as the
// same history without one.
func TestSplitIsNotAPriceMove(t *testing.T) {
	ctx := context.Background()
	req := Request{Symbols: []string{"AAA"}, From: "2026-11-16", To: "2026-12-04"}
	split := market.Split{Symbol: "AAA", ExDate: "2026-11-24", OldRate: 1, NewRate: 4}
	cfg := testConfig(t)
	cfg.Splits = func(_ context.Context, syms []string, from, to string) ([]market.Split, error) {
		if !reflect.DeepEqual(syms, req.Symbols) || from >= req.From || to != req.To {
			t.Errorf("asked for %v %s..%s", syms, from, to)
		}
		return []market.Split{split}, nil
	}
	plain := testConfig(t)
	plain.Splits = func(context.Context, []string, string, string) ([]market.Split, error) { return nil, nil }

	want, err := Run(ctx, newFakeSource("AAA"), scratch, plain, req)
	if err != nil {
		t.Fatal(err)
	}
	raw := newFakeSource("AAA") // as stored: four times the price before the split
	for i := range raw.bars["AAA"] {
		if b := &raw.bars["AAA"][i]; market.ExchangeDate(b.Start) < split.ExDate {
			b.Open, b.High, b.Low, b.Close, b.VWAP, b.Volume = b.Open*4, b.High*4, b.Low*4, b.Close*4, b.VWAP*4, b.Volume/4
		}
	}
	got, err := Run(ctx, raw, scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if want.Metrics.Trades == 0 || got.Metrics.Trades != want.Metrics.Trades || got.Metrics.NetPnL != want.Metrics.NetPnL {
		t.Errorf("with split: %d trades %v; without: %d trades %v", got.Metrics.Trades, got.Metrics.NetPnL, want.Metrics.Trades, want.Metrics.NetPnL)
	}
	if s := got.Assumptions["splits"].(string); !strings.Contains(s, "AAA 4-for-1 on 2026-11-24") || len(got.Warnings) != 0 {
		t.Errorf("splits %q warnings %v", s, got.Warnings)
	}
	if math.Abs(got.Metrics.BuyHoldReturnPct-want.Metrics.BuyHoldReturnPct) > 0.02 {
		t.Errorf("buy and hold %.2f%% vs %.2f%%", got.Metrics.BuyHoldReturnPct, want.Metrics.BuyHoldReturnPct)
	}

	// Splits unknown: still runs, but says so and points at the jump.
	cfg.Splits = func(context.Context, []string, string, string) ([]market.Split, error) {
		return nil, errors.New("offline")
	}
	got, err = Run(ctx, raw, scratch, cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(got.Warnings, "\n"); !strings.Contains(w, "could not be checked (offline)") || !strings.Contains(w, "overnight on 2026-11-24") {
		t.Errorf("warnings: %v", got.Warnings)
	}
}

// The regime filter's index symbols and its longer daily history are covered.
func TestSplitScopeIncludesRegimeHistory(t *testing.T) {
	rc := regime.DefaultConfig()
	rc.Enabled = true
	syms, from, err := SplitScope(Config{Regime: &rc}, []string{"AAA"}, "2026-11-16")
	if err != nil || len(syms) != 1+len(rc.Symbols) || from > "2026-07-01" {
		t.Errorf("%v from %s, %v", syms, from, err)
	}
	if syms, from, _ = SplitScope(Config{}, []string{"AAA"}, "2026-11-16"); len(syms) != 1 || from != "2026-10-16" {
		t.Errorf("without regime: %v from %s", syms, from)
	}
}

// When the last bar is old, exits still pay the stock's own spread.
func TestStalePriceKeepsTheEstimatedSpread(t *testing.T) {
	last := market.Bar{Symbol: "X", Timeframe: "5Min", Start: time.Date(2026, 11, 16, 15, 0, 0, 0, time.UTC), Close: 50}
	r := &replay{bars: map[string][]market.Bar{"X": {last}}, tf: "5Min", tfDur: 5 * time.Minute, spreadBps: 10, now: last.Start.Add(30 * time.Minute),
		spreads: map[string]daySpread{"X": {day: "2026-11-16", bps: 120}}}
	p, err := (&simulation.Pricer{M: r, Timeframe: "5Min", FallbackSpreadBps: 20}).Price(context.Background(), "X")
	if err != nil || p.Source != "bar_fallback" || math.Abs(p.Bid-49.70) > 1e-9 || math.Abs(p.Ask-50.30) > 1e-9 {
		t.Errorf("%+v %v", p, err)
	}
}
