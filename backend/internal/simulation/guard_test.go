package simulation_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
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

// pendingBroker reports extra buys Alpaca accepted but has not filled yet.
type pendingBroker struct {
	*sim.Broker
	pending []broker.Order
}

func (b *pendingBroker) Orders(ctx context.Context, f broker.OrderFilter) ([]broker.Order, error) {
	os, err := b.Broker.Orders(ctx, f)
	for _, o := range b.pending {
		if f.Symbol == "" || f.Symbol == o.Symbol {
			os = append(os, o)
		}
	}
	return os, err
}

// Pending buys take a position slot and reserve their real value.
func TestPendingBuysCountTowardsLimits(t *testing.T) {
	ctx := context.Background()
	buy := func(sym string) broker.Order {
		return broker.Order{ID: sym, Symbol: sym, Side: broker.Buy, Type: broker.Limit, Qty: money.WholeShares(1), LimitPrice: 10000, Status: broker.StatusAccepted, Intent: broker.IntentEntry}
	}
	enter := func(pending ...broker.Order) simulation.SignalOutcome {
		pb := &pendingBroker{pending: pending}
		ev := newEnv(t, "", func(c *simulation.Config) {
			c.NewBroker = func(store sim.Store, prices sim.PriceSource, sc sim.Config) (simulation.ExecBroker, error) {
				b, err := sim.New(store, prices, sc)
				pb.Broker = b
				return pb, err
			}
		})
		mustStart(t, ev)
		ev.e.SetGuard(func(_ context.Context, r simulation.GuardRequest) []risk.Check {
			if len(r.OpenBuys) != len(pending) || r.OpenBuys[0].Cost != 10000 {
				t.Errorf("the guard must see the pending buys: %+v", r.OpenBuys)
			}
			return nil
		})
		ev.m.quote("AAPL", 99.98, 100.00)
		return ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok")
	}
	if out := enter(buy("MSFT")); out.Status != "order_submitted" {
		t.Errorf("one $100 buy pending must leave room for a second position: %+v", out)
	}
	if out := enter(buy("MSFT"), buy("NVDA")); out.Status != "rejected_risk" || !strings.HasPrefix(out.Reason, "max_open_positions") {
		t.Errorf("two pending buys fill both slots: %+v", out)
	}
}

// fillingBroker is a remote broker whose pending buys fill when polled.
type fillingBroker struct{ *pendingBroker }

func (b fillingBroker) Name() string { return "alpaca" }
func (b fillingBroker) Process(ctx context.Context) error {
	b.pending = nil
	return b.pendingBroker.Broker.Process(ctx)
}

// Buys the broker has filled meanwhile are booked before the guard runs.
func TestEntryBooksBrokerFillsFirst(t *testing.T) {
	ctx := context.Background()
	pb := &pendingBroker{}
	ev := newEnv(t, "", func(c *simulation.Config) {
		c.NewBroker = func(store sim.Store, prices sim.PriceSource, sc sim.Config) (simulation.ExecBroker, error) {
			b, err := sim.New(store, prices, sc)
			pb.Broker = b
			return fillingBroker{pb}, err
		}
	})
	mustStart(t, ev)
	open := -1
	ev.e.SetGuard(func(_ context.Context, r simulation.GuardRequest) []risk.Check { open = len(r.OpenBuys); return nil })
	pb.pending = []broker.Order{{ID: "m", Symbol: "MSFT", Side: broker.Buy, Type: broker.Limit, Qty: money.WholeShares(1), LimitPrice: 10000,
		Status: broker.StatusAccepted, Intent: broker.IntentEntry, CreatedAt: ev.m.Now()}}
	ev.m.quote("AAPL", 99.98, 100.00)
	if out := ev.e.HandleSignal(ctx, signal("u1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "ok"); out.Status != "order_submitted" || open != 0 {
		t.Fatalf("open buys seen by the guard: %d, %+v", open, out)
	}
}
