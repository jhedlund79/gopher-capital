package simulation_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/live"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

func byHand(c *simulation.Config) { c.ManualOrders, c.Limits.FractionalShares = true, true }

func held(t *testing.T, ev *env) []simulation.PositionView {
	t.Helper()
	v, err := ev.e.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v.Valuation.Positions
}

func TestManualBuyIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", byHand)
	if out := ev.e.ManualBuy(ctx, "request-1", "ARKK", 10000); out.Status != "ignored" {
		t.Fatalf("without a session: %+v", out)
	}
	mustStart(t, ev)
	ev.m.quote("ARKK", 79.98, 80.00)
	out := ev.e.ManualBuy(ctx, "request-1", "ARKK", 10000)
	if out.Status != "order_submitted" || out.Order.Stop != 0 || out.Order.FilledValue > 10000 || out.Order.FilledValue < 9950 {
		t.Fatalf("%+v %+v", out, out.Order)
	}
	// The same request again sends nothing.
	if again := ev.e.ManualBuy(ctx, "request-1", "ARKK", 10000); again.Order == nil || again.Order.ID != out.Order.ID {
		t.Fatalf("again: %+v", again)
	}
	if other := ev.e.ManualBuy(ctx, "request-2", "ARKK", 10000); other.Status != "rejected_risk" || !strings.Contains(other.Reason, "already held") {
		t.Fatalf("twice: %+v", other)
	}
	// A strategy's position next to it.
	ev.m.quote("AAPL", 99.98, 100)
	if out := ev.e.HandleSignal(ctx, signal("momentum|1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, ""); out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	if out := ev.e.HandleSignal(ctx, signal("x", "ARKK", strategy.ActionExitLong, ev.m.Now(), 0, 0), true, ""); out.Status != "ignored" {
		t.Fatalf("a strategy sold it: %+v", out)
	}
	// End of day closes the strategy's position only.
	ev.m.set(close1.Add(-2 * time.Minute))
	ev.m.quote("ARKK", 79.98, 80)
	ev.m.quote("AAPL", 99.98, 100)
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if ps := held(t, ev); len(ps) != 1 || ps[0].Symbol != "ARKK" || !ps[0].Manual {
		t.Fatalf("after the close: %+v", ps)
	}
	// The next day it falls by more than the daily loss limit: still held, and
	// the strategy may go on.
	ev.m.set(open1.AddDate(0, 0, 1).Add(time.Hour))
	ev.m.quote("ARKK", 79.98, 80)
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	ev.m.quote("ARKK", 60, 60.02)
	for range 2 {
		if err := ev.e.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if ps := held(t, ev); len(ps) != 1 {
		t.Fatal("the daily loss rule sold a stock bought by hand")
	}
	strategyDay := func(want money.Cents) {
		t.Helper()
		if v, err := ev.e.Status(ctx); err != nil || v.Day.Halted || v.DayPnL != want {
			t.Fatalf("the strategy's day: %s, want %s, %+v (%v)", v.DayPnL, want, v.Day, err)
		}
	}
	strategyDay(0)
	if out := ev.e.ManualSell(ctx, "ARKK"); out.Status != "order_submitted" || len(held(t, ev)) != 0 {
		t.Fatalf("sell: %+v", out)
	}
	strategyDay(0) // also once the loss is taken
	if out := ev.e.ManualSell(ctx, "ARKK"); out.Status != "ignored" {
		t.Fatalf("sold twice: %+v", out)
	}
}

func TestManualBuyLimits(t *testing.T) {
	ctx := context.Background()
	off := newEnv(t, "", nil)
	mustStart(t, off)
	off.m.quote("KO", 69.99, 70)
	if out := off.e.ManualBuy(ctx, "request-1", "KO", 1000); out.Status != "ignored" {
		t.Fatalf("a paper run accepted a purchase by hand: %+v", out)
	}
	ev := newEnv(t, "", byHand)
	mustStart(t, ev)
	ev.m.quote("KO", 69.99, 70)
	for i, c := range []struct {
		sym  string
		amt  money.Cents
		want string
	}{{"KO", 50, "position_size"}, {"ZZZ", 1000, "no usable current price"}} {
		if out := ev.e.ManualBuy(ctx, fmt.Sprintf("request-%d", i), c.sym, c.amt); out.Status != "rejected_risk" || !strings.Contains(out.Reason, c.want) {
			t.Errorf("%s %s: %+v", c.sym, c.amt, out)
		}
	}
	ev.e.SetGuard(func(context.Context, simulation.GuardRequest) []risk.Check {
		return []risk.Check{{Name: "kill_switch", Blocking: true, Detail: "ENGAGED"}}
	})
	if out := ev.e.ManualBuy(ctx, "request-9", "KO", 1000); out.Status != "rejected_risk" || !strings.Contains(out.Reason, "kill_switch") {
		t.Fatalf("safeguards skipped: %+v", out)
	}
}

// An emergency stop pressed at night also sells what was bought by hand, at
// the next open and after a restart.
func TestEmergencyStopSellsManualHoldings(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sim.db")
	ev := newEnv(t, path, byHand)
	mustStart(t, ev)
	ev.m.quote("KO", 69.99, 70)
	if out := ev.e.ManualBuy(ctx, "request-1", "KO", 7000); out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	ev.m.set(close1.Add(time.Hour))
	_ = ev.e.EmergencyStop(ctx, "test")
	if len(held(t, ev)) != 1 {
		t.Fatal("sold while the market is closed")
	}
	ev.db.Close()
	ev = newEnv(t, path, byHand)
	ev.m.set(open1.AddDate(0, 0, 1).Add(time.Minute))
	ev.m.quote("KO", 69.99, 70)
	if err := ev.e.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if ps := held(t, ev); len(ps) != 0 {
		t.Fatalf("still held: %+v", ps)
	}
}

// liveAPI is a fake Alpaca live account that fills every order at once.
type liveAPI struct {
	sent []alpacapaper.OrderRequest
}

func (a *liveAPI) Account(context.Context) (alpacapaper.Account, error) {
	return alpacapaper.Account{}, nil
}
func (a *liveAPI) Positions(context.Context) ([]alpacapaper.Position, error) { return nil, nil }
func (a *liveAPI) OpenOrders(context.Context) ([]alpacapaper.Order, error)   { return nil, nil }
func (a *liveAPI) OrderByClientID(context.Context, string) (alpacapaper.Order, error) {
	return alpacapaper.Order{}, alpacapaper.ErrNotFound
}
func (a *liveAPI) CancelOrder(context.Context, string) error { return nil }
func (a *liveAPI) PlaceOrder(_ context.Context, r alpacapaper.OrderRequest) (alpacapaper.Order, error) {
	a.sent = append(a.sent, r)
	px := "70.00"
	return alpacapaper.Order{ID: "o", ClientOrderID: r.ClientOrderID, Side: r.Side, Qty: r.Qty, FilledQty: r.Qty, FilledAvgPrice: &px, Status: "filled"}, nil
}

// Through the real-money lock: nothing is sent in dry run or while disarmed,
// and a sale always goes through.
func TestManualOrdersPassTheLiveLock(t *testing.T) {
	ctx := context.Background()
	for _, dry := range []bool{true, false} {
		api := &liveAPI{}
		var m *live.Manager
		ev := newEnv(t, "", func(c *simulation.Config) {
			byHand(c)
			c.NewBroker = func(store sim.Store, prices sim.PriceSource, ec sim.Config) (simulation.ExecBroker, error) {
				return alpacapaper.New(live.NewGate(api, m, nil), store, prices, alpacapaper.Config{Execution: ec, Name: "alpaca_live"})
			}
		})
		var err error
		m, err = live.New(ctx, live.Deps{Store: ev.db.Insights(), Remote: api, Config: live.Config{Active: true, DryRun: dry, Limits: live.Limits{Strategy: 100, Manual: 10000}},
			ManualSymbols: func(ctx context.Context) (map[string]bool, error) { return ev.db.Simulation().ManualSymbols(ctx) },
			Blockers:      func(context.Context) ([]string, error) { return nil, nil }, MarkerPath: filepath.Join(t.TempDir(), "armed"),
			Price: func(context.Context, string) (money.Cents, error) { return 7000, nil }})
		if err != nil {
			t.Fatal(err)
		}
		ev.e.SetGuard(func(ctx context.Context, r simulation.GuardRequest) []risk.Check {
			return m.GuardChecks(ctx, r.EstCost, r.Manual)
		})
		mustStart(t, ev)
		ev.m.quote("KO", 69.99, 70)
		out := ev.e.ManualBuy(ctx, "request-1", "KO", 5000)
		if dry {
			if out.Status != "order_rejected" || !strings.Contains(out.Reason, live.DryRunMessage) || len(m.DryRunOrders()) != 1 || len(api.sent) != 0 {
				t.Fatalf("dry run: %+v, sent %v", out, api.sent)
			}
			continue
		}
		if out.Status != "rejected_risk" || !strings.Contains(out.Reason, "not armed") || len(api.sent) != 0 {
			t.Fatalf("disarmed: %+v, sent %v", out, api.sent)
		}
		if _, err := m.Arm(ctx, live.Phrase(live.Limits{Strategy: 100, Manual: 10000}), "api"); err != nil {
			t.Fatal(err)
		}
		if out := ev.e.ManualBuy(ctx, "request-2", "KO", 10100); !strings.Contains(out.Reason, "live_capital_cap") || len(api.sent) != 0 {
			t.Fatalf("over the cap: %+v", out)
		}
		if out := ev.e.ManualBuy(ctx, "request-3", "KO", 5000); out.Status != "order_submitted" || out.Order.Status != broker.StatusFilled || len(api.sent) != 1 {
			t.Fatalf("armed: %+v", out)
		}
		if _, err := m.Disarm(ctx, "", "api"); err != nil {
			t.Fatal(err)
		}
		if out := ev.e.ManualSell(ctx, "KO"); out.Status != "order_submitted" || len(api.sent) != 2 || api.sent[1].Side != "sell" {
			t.Fatalf("sale while disarmed: %+v", out)
		}
	}
}

// Stocks bought by hand take no position slot, no trade of the day, no money
// and no similar-stock place from the strategy.
func TestManualBuysDoNotLimitTheStrategy(t *testing.T) {
	ctx := context.Background()
	entries := func(manual bool) (qty []money.Shares) {
		ev := newEnv(t, "", func(c *simulation.Config) {
			byHand(c)
			c.Limits.LimitSimilar = manual // no shared price history: it would refuse
			c.Limits.RiskPerTradeMax = 5000
			c.Limits.MaxTradesPerDay = 2
			c.Limits.MaxOpenPositions = 1
		})
		mustStart(t, ev)
		if manual {
			for i, sym := range []string{"KO", "ARKK", "VTI"} {
				ev.m.quote(sym, 49.99, 50)
				if out := ev.e.ManualBuy(ctx, fmt.Sprintf("request-%d", i), sym, 16000); out.Status != "order_submitted" {
					t.Fatalf("%s: %+v", sym, out)
				}
			}
			ev.m.quote("KO", 60, 60.02)
			if v, err := ev.e.Status(ctx); err != nil || v.Valuation.Equity != 100000 || v.Valuation.Cash != 100000 || v.Valuation.PositionsValue != 0 || len(v.Valuation.Positions) != 3 {
				t.Fatalf("the strategy's book %+v (%v)", v.Valuation, err)
			}
		}
		for i, sym := range []string{"AAPL", "MSFT"} {
			ev.m.quote(sym, 99.98, 100)
			out := ev.e.HandleSignal(ctx, signal("momentum|"+sym, sym, strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, "")
			if out.Status != "order_submitted" {
				t.Fatalf("by hand %v, entry %d: %+v", manual, i+1, out)
			}
			qty = append(qty, out.Order.Qty)
			if v, err := ev.e.Status(ctx); err != nil || v.TradesToday != i+1 {
				t.Fatalf("trades today %d, want %d (%v)", v.TradesToday, i+1, err)
			}
			ev.m.quote("GOOG", 99.98, 100)
			if out := ev.e.HandleSignal(ctx, signal("momentum|x"+sym, "GOOG", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, ""); !strings.HasPrefix(out.Reason, "max_open_positions") {
				t.Fatalf("the strategy's own limit is gone: %+v", out)
			}
			ev.e.HandleSignal(ctx, signal("momentum|"+sym, sym, strategy.ActionExitLong, ev.m.Now(), 0, 0), true, "")
		}
		return qty
	}
	if with, without := entries(true), entries(false); fmt.Sprint(with) != fmt.Sprint(without) {
		t.Fatalf("sizes with stocks bought by hand %v, without %v", with, without)
	}
}

// A gain on a stock bought by hand does not hide the strategy's own losses.
func TestManualGainDoesNotHideStrategyLoss(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", func(c *simulation.Config) {
		byHand(c)
		c.Limits.RiskPerTradeMax = 5000
	})
	mustStart(t, ev)
	ev.m.quote("KO", 49.99, 50)
	if out := ev.e.ManualBuy(ctx, "request-1", "KO", 20000); out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	ev.m.quote("AAPL", 99.98, 100)
	if out := ev.e.HandleSignal(ctx, signal("momentum|1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 90, 120), true, ""); out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	ev.m.quote("KO", 70, 70.02)   // about +$80
	ev.m.quote("AAPL", 94.98, 95) // about -$12.50, above its stop
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := ev.e.Status(ctx)
	if err != nil || !v.Day.Halted || v.DayPnL > -1000 {
		t.Fatalf("day %+v, P&L %s (%v)", v.Day, v.DayPnL, err)
	}
	if ps := held(t, ev); len(ps) != 1 || ps[0].Symbol != "KO" {
		t.Fatalf("held: %+v", ps)
	}
	ev.m.quote("PEP", 49.99, 50)
	if out := ev.e.ManualBuy(ctx, "request-2", "PEP", 1000); out.Status != "order_submitted" {
		t.Fatalf("the strategy's bad day stopped a purchase by hand: %+v", out)
	}
}

// A loss limit judges and sells the strategy only; the emergency stop sells all.
func TestStopStrategyKeepsManualHoldings(t *testing.T) {
	ctx := context.Background()
	ev := newEnv(t, "", byHand)
	mustStart(t, ev)
	ev.m.quote("KO", 49.99, 50)
	ev.m.quote("AAPL", 99.98, 100)
	if out := ev.e.ManualBuy(ctx, "request-1", "KO", 20000); out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	if out := ev.e.HandleSignal(ctx, signal("momentum|1", "AAPL", strategy.ActionEnterLong, ev.m.Now(), 99, 103), true, ""); out.Status != "order_submitted" {
		t.Fatalf("%+v", out)
	}
	ev.m.quote("KO", 30, 30.02)
	if _, eq, _, err := ev.e.Equity(ctx); err != nil || eq < 99900 {
		t.Fatalf("a fall in a stock bought by hand is in the equity the loss limits use: %s (%v)", eq, err)
	}
	if err := ev.e.StopStrategy(ctx, "weekly loss"); err != nil {
		t.Fatal(err)
	}
	if err := ev.e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if ps := held(t, ev); len(ps) != 1 || ps[0].Symbol != "KO" {
		t.Fatalf("held: %+v", ps)
	}
	if err := ev.e.EmergencyStop(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if ps := held(t, ev); len(ps) != 0 {
		t.Fatalf("held after an emergency stop: %+v", ps)
	}
	st := ev.db.Simulation()
	ids, err := st.ManualOrders(ctx, ev.e.AccountID(ctx))
	if err != nil || len(ids) != 2 {
		t.Fatalf("orders by hand: %v (%v)", ids, err)
	}
	if syms, err := st.ManualSymbols(ctx); err != nil || len(syms) != 0 {
		t.Fatalf("symbols by hand: %v (%v)", syms, err)
	}
}
