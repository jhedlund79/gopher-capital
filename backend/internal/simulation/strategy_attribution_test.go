package simulation_test

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// With several strategies, one strategy's exit signal must not close a
// position another strategy opened, and closed trades carry the strategy
// that opened them.
func TestExitOnlyByOwningStrategy(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", nil)
	mustStart(t, ev)
	ev.m.quote("AAPL", 99.98, 100.00)
	entry := signal("orb|v1|h|AAPL|5Min|2026-12-21T15:00:00Z|ENTER_LONG", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103)
	entry.StrategyID = strategy.ORBID
	if out := ev.e.HandleSignal(ctx, entry, true, "ok"); out.Status != "order_submitted" {
		t.Fatalf("entry %+v", out)
	}
	// A second strategy's entry in the same symbol is blocked by the risk engine.
	other := signal("momentum|v1|h|AAPL|5Min|2026-12-21T15:00:00Z|ENTER_LONG", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103)
	other.StrategyID = strategy.MomentumID
	if out := ev.e.HandleSignal(ctx, other, true, "ok"); out.Status != "rejected_risk" {
		t.Fatalf("second strategy entry: %+v", out)
	}

	ev.m.set(ev.m.Now().Add(5 * time.Minute))
	ev.m.quote("AAPL", 100.50, 100.52)
	exitM := signal("momentum|v1|h|AAPL|5Min|2026-12-21T15:05:00Z|EXIT_LONG", "AAPL", strategy.ActionExitLong, ev.m.Now(), 0, 0)
	exitM.StrategyID = strategy.MomentumID
	if out := ev.e.HandleSignal(ctx, exitM, true, ""); out.Status != "ignored" {
		t.Fatalf("momentum exit closed an ORB position: %+v", out)
	}
	exitO := signal("orb|v1|h|AAPL|5Min|2026-12-21T15:05:00Z|EXIT_LONG", "AAPL", strategy.ActionExitLong, ev.m.Now(), 0, 0)
	exitO.StrategyID = strategy.ORBID
	if out := ev.e.HandleSignal(ctx, exitO, true, ""); out.Status != "order_submitted" {
		t.Fatalf("own exit: %+v", out)
	}
	acct := ev.e.AccountID(ctx)
	trades, err := ev.db.Simulation().Trades(ctx, acct, 10)
	if err != nil || len(trades) != 1 || trades[0].Strategy != strategy.ORBID {
		t.Fatalf("trades %+v %v", trades, err)
	}
}
