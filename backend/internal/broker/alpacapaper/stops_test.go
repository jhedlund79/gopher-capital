package alpacapaper_test

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

func (f *fakeAlpaca) stopOrders() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, o := range f.orders {
		if o["type"] == "stop" {
			out = append(out, o)
		}
	}
	return out
}

func entryWithStop(e *env, t *testing.T) {
	t.Helper()
	r := buy("entry|s1", money.WholeShares(2))
	r.Stop, r.Target = 9800, 10400
	o, err := e.b.SubmitOrder(context.Background(), r)
	if err != nil || o.Status != broker.StatusFilled {
		t.Fatalf("entry %+v %v", o, err)
	}
}

func TestProtectiveStopPlacedOnceAndReleasedBeforeExit(t *testing.T) {
	ctx := context.Background()
	e := newEnvWith(t, true)
	entryWithStop(e, t)
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	stops := e.fake.stopOrders()
	if len(stops) != 1 {
		t.Fatalf("stops = %v", stops)
	}
	st := stops[0]
	if st["side"] != "sell" || st["qty"] != "2" || st["stop_price"] != "98.00" || st["time_in_force"] != "day" {
		t.Fatalf("stop = %v", st)
	}
	if cid, _ := st["client_order_id"].(string); len(cid) < 9 || cid[:8] != alpacapaper.StopClientPrefix {
		t.Fatalf("client id %v", st["client_order_id"])
	}
	posts := e.fake.posts
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	if e.fake.posts != posts {
		t.Fatal("stop placed twice")
	}
	// An exit cancels the resting stop first, then sells.
	out, err := e.b.SubmitOrder(ctx, broker.OrderRequest{ClientOrderID: "exit|1", Symbol: "AAPL", Side: broker.Sell,
		Type: broker.Market, Qty: money.WholeShares(2), Intent: broker.IntentExit, Reason: "target"})
	if err != nil || out.Status != broker.StatusFilled {
		t.Fatalf("exit %+v %v", out, err)
	}
	if e.fake.stopOrders()[0]["status"] != "canceled" {
		t.Fatalf("stop not canceled: %v", e.fake.stopOrders()[0])
	}
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(e.fake.stopOrders()); n != 1 {
		t.Fatalf("a stop was placed for a closed position (%d)", n)
	}
	active, _ := e.b.Stops(ctx)
	if len(active) != 0 {
		t.Fatalf("active stops %v", active)
	}
}

func TestProtectiveStopExecutionIsBooked(t *testing.T) {
	ctx := context.Background()
	e := newEnvWith(t, true)
	entryWithStop(e, t)
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	// The stop triggers at Alpaca while the app is not looking.
	e.fake.mu.Lock()
	for _, o := range e.fake.orders {
		if o["type"] == "stop" {
			o["status"], o["filled_qty"], o["filled_avg_price"] = "filled", "2", "97.91"
		}
	}
	e.fake.mu.Unlock()
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.b.Positions(ctx)
	if len(ps) != 0 {
		t.Fatalf("position still open: %+v", ps)
	}
	orders, _ := e.b.Orders(ctx, broker.OrderFilter{})
	var found bool
	for _, o := range orders {
		if o.Reason == "broker_stop" {
			found = true
			if o.Status != broker.StatusFilled || o.AvgFillPrice != 9791 || o.Side != broker.Sell {
				t.Fatalf("stop exit %+v", o)
			}
		}
	}
	if !found {
		t.Fatal("no broker_stop exit order booked")
	}
	// Booking again is a no-op.
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	acct, _ := e.b.Account(ctx)
	if acct.Cash <= 0 {
		t.Fatalf("cash %v", acct.Cash)
	}
}

func TestNoStopsWhenDisabled(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	entryWithStop(e, t)
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(e.fake.stopOrders()); n != 0 {
		t.Fatalf("stops placed while disabled: %d", n)
	}
}

func TestOrdersSinceListsAllStatuses(t *testing.T) {
	ctx := context.Background()
	e := newEnvWith(t, true)
	entryWithStop(e, t)
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	os, err := e.api.OrdersSince(ctx, e.now.Add(-time.Hour))
	if err != nil || len(os) != 2 {
		t.Fatalf("%d orders, %v", len(os), err)
	}
	if alpacapaper.RemoteClientID(e.acct, "pstop|AAPL|1") != alpacapaper.StopClientID(e.acct, "AAPL", 1) ||
		alpacapaper.RemoteClientID(e.acct, "entry|s1") != alpacapaper.ClientOrderID(e.acct, "entry|s1") {
		t.Fatal("RemoteClientID mapping")
	}
}
