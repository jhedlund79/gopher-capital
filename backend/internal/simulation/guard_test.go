package simulation_test

import (
	"context"
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
	"github.com/jhedlund79/microtrader-ai/backend/internal/simulation"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

func TestGuardBlocksEntryButNotExit(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", nil)
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	if out := ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok"); out.Status != "order_submitted" {
		t.Fatalf("entry: %+v", out)
	}
	var seen simulation.GuardRequest
	ev.e.SetGuard(func(_ context.Context, r simulation.GuardRequest) []risk.Check {
		seen = r
		return []risk.Check{{Name: "kill_switch", Passed: false, Blocking: true, Detail: "engaged"}}
	})
	ev.m.quote("MSFT", 99.98, 100.00)
	out := ev.e.HandleSignal(ctx, signal("u2", "MSFT", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	if out.Status != "rejected_risk" || out.Decision == nil || out.Decision.Qty != 0 {
		t.Fatalf("guard did not block: %+v", out)
	}
	if seen.Symbol != "MSFT" || seen.Qty <= 0 || seen.EstPrice <= 0 || !seen.QuoteOK {
		t.Fatalf("guard request %+v", seen)
	}
	// Exits are never guarded.
	if out := ev.e.HandleSignal(ctx, signal("u3", "AAPL", strategy.ActionExitLong, ev.m.Now(), 0, 0), true, ""); out.Status != "order_submitted" {
		t.Fatalf("exit blocked: %+v", out)
	}
}

type countingBroker struct {
	*sim.Broker
}

func TestBrokerFactoryIsUsed(t *testing.T) {
	ctx := context.Background()
	var cb *countingBroker
	ev := newEnv(t, "", func(c *simulation.Config) {
		c.NewBroker = func(store sim.Store, prices sim.PriceSource, sc sim.Config) (simulation.ExecBroker, error) {
			b, err := sim.New(store, prices, sc)
			cb = &countingBroker{Broker: b}
			return cb, err
		}
	})
	mustStart(t, ev)
	if cb == nil || ev.e.BrokerName() != "simulator" {
		t.Fatal("factory not called")
	}
	ev.m.quote("AAPL", 99.98, 100.00)
	ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	ps, os, err := ev.e.Book(ctx)
	if err != nil || len(ps) != 1 || len(os) != 0 {
		t.Fatalf("book %v %v %v", ps, os, err)
	}
	if probs, err := ev.e.Reconcile(ctx); err != nil || len(probs) != 0 {
		t.Fatalf("reconcile %v %v", probs, err)
	}
}
