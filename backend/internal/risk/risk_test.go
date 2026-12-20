package risk

import (
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

var now = time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)

func okState() State {
	return State{Now: now, SessionRunning: true, MarketOpen: true, Cash: 100000}
}

func okReq() EntryRequest {
	// entry ~$100.05, stop $99.00 → $1.05 risk/share
	return EntryRequest{Symbol: "AAPL", SignalTime: now.Add(-time.Minute), Stop: 99.00, Ask: 100, QuoteUsable: true,
		EstPrice: 10005, AIAllowed: true, AIReason: "ok"}
}

func TestSizingByRisk(t *testing.T) {
	whole := DefaultLimits()
	whole.FractionalShares = false
	d := whole.CheckEntry(okState(), okReq())
	if !d.Allowed || d.Qty != money.WholeShares(2) { // $5 / $1.05 = 4 by risk, $250/$100.05 = 2 by position value
		t.Fatalf("%+v", d)
	}
	r := okReq()
	r.Stop = 97.00 // $3.05/share → 1 share by risk
	d = whole.CheckEntry(okState(), r)
	if !d.Allowed || d.Qty != money.WholeShares(1) || d.PlannedRisk != 305 {
		t.Fatalf("%+v", d)
	}
}

func TestBlocks(t *testing.T) {
	l := DefaultLimits()
	cases := map[string]func(*State, *EntryRequest){
		"session_running":    func(s *State, _ *EntryRequest) { s.SessionRunning = false },
		"not_halted":         func(s *State, _ *EntryRequest) { s.Halted = true },
		"market_open":        func(s *State, _ *EntryRequest) { s.MarketOpen = false },
		"ai_gate":            func(_ *State, r *EntryRequest) { r.AIAllowed = false },
		"fresh_quote":        func(_ *State, r *EntryRequest) { r.QuoteUsable = false },
		"fresh_signal":       func(_ *State, r *EntryRequest) { r.SignalTime = now.Add(-time.Hour) },
		"no_duplicate":       func(s *State, _ *EntryRequest) { s.HasPosition = true },
		"max_open_positions": func(s *State, _ *EntryRequest) { s.OpenPositions = 2 },
		"max_trades_per_day": func(s *State, _ *EntryRequest) { s.TradesToday = 3 },
		"daily_loss":         func(s *State, _ *EntryRequest) { s.DayPnL = -1000 },
		"min_price":          func(_ *State, r *EntryRequest) { r.Ask = 4 },
		"valid_stop":         func(_ *State, r *EntryRequest) { r.Stop = 101 },
		"position_size":      func(s *State, _ *EntryRequest) { s.Exposure = 49950 }, // $0.50 left: below the $1 minimum order
	}
	for name, mod := range cases {
		s, r := okState(), okReq()
		mod(&s, &r)
		d := l.CheckEntry(s, r)
		if d.Allowed || d.Qty != 0 || !strings.HasPrefix(d.Reason, name) {
			t.Errorf("%s: %+v", name, d.Reason)
		}
	}
}

func TestRiskTargetIsInformational(t *testing.T) {
	r := okReq()
	r.Stop = 99.95 // $0.10/share risk → planned risk well under $3
	d := DefaultLimits().CheckEntry(okState(), r)
	if !d.Allowed {
		t.Fatalf("informational check blocked: %s", d.Reason)
	}
	found := false
	for _, c := range d.Checks {
		if c.Name == "risk_per_trade_target" && !c.Passed && !c.Blocking {
			found = true
		}
	}
	if !found {
		t.Fatal("missing informational risk target check")
	}
}

func TestValidateAndDailyLoss(t *testing.T) {
	l := DefaultLimits()
	if err := l.Validate(); err != nil {
		t.Fatal(err)
	}
	if !l.DailyLossBreached(-1000) || l.DailyLossBreached(-999) {
		t.Fatal("daily loss threshold")
	}
	l.MaxPositionValue = 60000
	if l.Validate() == nil {
		t.Fatal("expected invalid")
	}
}

func TestFractionalSizing(t *testing.T) {
	// $286.02 stock, $250 cap: whole shares buy nothing, fractions buy 0.874064.
	r := okReq()
	r.Ask, r.EstPrice, r.Stop = 286.00, 28602, 284.00
	whole := DefaultLimits()
	whole.FractionalShares = false
	if d := whole.CheckEntry(okState(), r); d.Allowed || !strings.HasPrefix(d.Reason, "position_size") {
		t.Fatalf("whole shares should be rejected: %+v", d.Reason)
	}
	d := DefaultLimits().CheckEntry(okState(), r)
	if !d.Allowed || d.Qty != 874064 || d.EstCost != 25000 || d.EstCost > DefaultLimits().MaxPositionValue {
		t.Fatalf("fractional: allowed=%v qty=%s cost=%s reason=%s", d.Allowed, d.Qty, d.EstCost, d.Reason)
	}
	if d.PlannedRisk > DefaultLimits().RiskPerTradeMax {
		t.Fatalf("risk %s over cap", d.PlannedRisk)
	}
	// Below the $1 minimum order: rejected.
	s := okState()
	s.Cash = 50
	if d := DefaultLimits().CheckEntry(s, r); d.Allowed {
		t.Fatalf("tiny order allowed: %s", d.Reason)
	}
}

func TestGatesBlockAndShrink(t *testing.T) {
	l := DefaultLimits()
	r := okReq()
	r.Gates = []Gate{{Check: Check{Name: "market_regime", Passed: false, Blocking: true, Detail: "SPY risk-off"}}}
	d := l.CheckEntry(okState(), r)
	if d.Allowed || !strings.HasPrefix(d.Reason, "market_regime: SPY risk-off") {
		t.Fatalf("blocking gate: %+v", d)
	}

	full := l.CheckEntry(okState(), okReq())
	r = okReq()
	r.Gates = []Gate{
		{Check: Check{Name: "market_regime", Passed: true, Blocking: true, Detail: "neutral"}, Scale: 0.5},
		{Check: Check{Name: "major_news", Passed: false, Blocking: false, Detail: "5 headlines"}},
	}
	half := l.CheckEntry(okState(), r)
	if !half.Allowed || half.SizeScale != 0.5 || half.Qty >= full.Qty || half.Qty == 0 {
		t.Fatalf("shrink: full %s half %+v", full.Qty, half)
	}
	if half.EstCost > l.MaxPositionValue/2 || !strings.Contains(half.Reason, "size reduced to 50%") {
		t.Fatalf("shrink cost %s reason %q", half.EstCost, half.Reason)
	}
	// A scale above 1 never enlarges a position.
	r.Gates = []Gate{{Check: Check{Name: "x", Passed: true}, Scale: 3}}
	if d := l.CheckEntry(okState(), r); d.Qty != full.Qty || d.SizeScale != 1 {
		t.Fatalf("scale>1: %+v", d)
	}
}
