package app

import (
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

func TestSplitGate(t *testing.T) {
	a := &App{}
	a.corp.splits = []market.Split{
		{Symbol: "NVDA", ExDate: "2026-12-18", OldRate: 1, NewRate: 10},
		{Symbol: "XYZ", ExDate: "2026-12-28", OldRate: 20, NewRate: 1, Reverse: true},
	}
	at := func(d string) time.Time { t, _ := time.Parse(time.RFC3339, d+"T16:00:00Z"); return t }
	if g := a.splitGate("NVDA", at("2026-12-17")); g != nil {
		t.Fatal("before ex-date must not block")
	}
	g := a.splitGate("NVDA", at("2026-12-18"))
	if g == nil || g.Passed || !g.Blocking || g.Name != "stock_split" {
		t.Fatalf("ex-date: %+v", g)
	}
	if a.splitGate("NVDA", at("2026-12-23")) == nil {
		t.Fatal("5 days after must still block")
	}
	if a.splitGate("NVDA", at("2026-12-24")) != nil {
		t.Fatal("6 days after must not block")
	}
	if a.splitGate("AAPL", at("2026-12-18")) != nil || a.splitGate("XYZ", at("2026-12-20")) != nil {
		t.Fatal("other symbols / future splits must not block")
	}
}

func TestHaltSuspect(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	exit := broker.Order{Side: broker.Sell, Status: broker.StatusAccepted, CreatedAt: now.Add(-4 * time.Minute)}
	if !haltSuspect(exit, now, now.Add(-3*time.Minute)) || !haltSuspect(exit, now, time.Time{}) {
		t.Fatal("stale quote on a stuck exit must be suspect")
	}
	if haltSuspect(exit, now, now.Add(-10*time.Second)) {
		t.Fatal("fresh quote: just not filled yet")
	}
	young := exit
	young.CreatedAt = now.Add(-time.Minute)
	buy := exit
	buy.Side = broker.Buy
	done := exit
	done.Status = broker.StatusFilled
	for _, o := range []broker.Order{young, buy, done} {
		if haltSuspect(o, now, time.Time{}) {
			t.Fatalf("not suspect: %+v", o)
		}
	}
}

func TestTradeUpdateKicksOnce(t *testing.T) {
	a := &App{}
	a.onTradeUpdate(alpacapaper.TradeUpdate{Event: "new"})
	if len(a.kickCh()) != 0 {
		t.Fatal("new orders need no refresh")
	}
	for range 3 {
		a.onTradeUpdate(alpacapaper.TradeUpdate{Event: "fill"})
	}
	if len(a.kickCh()) != 1 {
		t.Fatal("bursts collapse to one refresh")
	}
}

// One list answers every lookup inside its symbols and dates.
func TestSplitCacheCovers(t *testing.T) {
	c := splitCache{list: []splitEntry{{symbols: map[string]bool{"AAPL": true, "SPY": true}, from: "2026-01-01", to: "2026-06-30"}}}
	for _, tc := range []struct {
		syms     []string
		from, to string
		want     bool
	}{
		{[]string{"AAPL"}, "2026-02-01", "2026-03-01", true},
		{[]string{"SPY", "AAPL"}, "2026-01-01", "2026-06-30", true},
		{[]string{"MSFT"}, "2026-02-01", "2026-03-01", false},
		{[]string{"AAPL"}, "2025-12-31", "2026-03-01", false},
		{[]string{"AAPL"}, "2026-02-01", "2026-07-01", false},
	} {
		if _, ok := c.find(tc.syms, tc.from, tc.to); ok != tc.want {
			t.Errorf("%v %s..%s covered = %v", tc.syms, tc.from, tc.to, ok)
		}
	}
}
