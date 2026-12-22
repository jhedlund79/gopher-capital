package safeguards

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

type histRemote struct {
	fakeRemote
	history []alpacapaper.Order
}

func (h *histRemote) OrdersSince(context.Context, time.Time) ([]alpacapaper.Order, error) {
	return h.history, nil
}

func str(s string) *string { return &s }

func fillsFixture(t *testing.T) (*fixture, *histRemote, *[]broker.Order) {
	t.Helper()
	r := &histRemote{fakeRemote: fakeRemote{acct: alpacapaper.Account{Status: "ACTIVE", BuyingPower: 100000, Cash: 10000000, Multiplier: 1, NonMarginableBuyingPower: 100000}}}
	f := newFixture(t, r)
	local := &[]broker.Order{}
	f.m.d.LocalOrders = func(context.Context, string, time.Time) ([]broker.Order, error) { return *local, nil }
	return f, r, local
}

func TestFillReconciliation(t *testing.T) {
	ctx := context.Background()
	f, r, local := fillsFixture(t)
	done := now.Add(-10 * time.Minute)
	*local = []broker.Order{{ID: "o1", ClientOrderID: "entry|a", Symbol: "AAPL", Side: broker.Buy, Status: broker.StatusFilled,
		FilledQty: money.WholeShares(2), AvgFillPrice: 10001, UpdatedAt: done}}
	f.eng.positions = []broker.Position{{Symbol: "AAPL", Qty: money.WholeShares(2)}}
	r.positions = []alpacapaper.Position{{Symbol: "AAPL", Qty: "2", Side: "long"}}
	r.history = []alpacapaper.Order{{ClientOrderID: alpacapaper.ClientOrderID("acct1", "entry|a"), Symbol: "AAPL", Side: "buy",
		FilledQty: "2", FilledAvgPrice: str("100.01"), Status: "filled", UpdatedAt: done.Format(time.RFC3339Nano)}}
	if s, err := f.m.Reconcile(ctx); err != nil || len(s.Problems) != 0 {
		t.Fatalf("clean: %+v %v", s.Problems, err)
	}
	// Price differs by more than a cent.
	r.history[0].FilledAvgPrice = str("100.05")
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 1 || !strings.Contains(s.Problems[0], "average price") {
		t.Fatalf("price: %v", s.Problems)
	}
	// Quantity differs.
	r.history[0].FilledAvgPrice, r.history[0].FilledQty = str("100.01"), "1.5"
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 1 || !strings.Contains(s.Problems[0], "broker filled 1.5") {
		t.Fatalf("qty: %v", s.Problems)
	}
	// A manual trade in the broker account.
	r.history[0].FilledQty = "2"
	r.history = append(r.history, alpacapaper.Order{ClientOrderID: "web-123", Symbol: "TSLA", Side: "buy", FilledQty: "1",
		Status: "filled", UpdatedAt: done.Format(time.RFC3339Nano)})
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 1 || !strings.Contains(s.Problems[0], "did not place") {
		t.Fatalf("manual: %v", s.Problems)
	}
}

func TestProtectiveStopFillMapsToLocalExit(t *testing.T) {
	ctx := context.Background()
	f, r, local := fillsFixture(t)
	done := now.Add(-10 * time.Minute)
	*local = []broker.Order{{ID: "o2", ClientOrderID: "pstop|AAPL|1", Symbol: "AAPL", Side: broker.Sell, Status: broker.StatusFilled,
		FilledQty: money.WholeShares(2), AvgFillPrice: 9791, UpdatedAt: done}}
	r.history = []alpacapaper.Order{{ClientOrderID: alpacapaper.StopClientID("acct1", "AAPL", 1), Symbol: "AAPL", Side: "sell",
		FilledQty: "2", FilledAvgPrice: str("97.91"), Status: "filled", UpdatedAt: done.Format(time.RFC3339Nano)}}
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 0 {
		t.Fatalf("%v", s.Problems)
	}
}

func TestCashReconciliation(t *testing.T) {
	ctx := context.Background()
	f, r, _ := fillsFixture(t)
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 0 { // sets the baseline
		t.Fatalf("%v", s.Problems)
	}
	// A buy moves both by the same amount.
	f.cash -= 20000
	r.acct.Cash -= 20000
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 0 || s.CashDriftCents == nil || *s.CashDriftCents != 0 {
		t.Fatalf("%+v", s)
	}
	// A deposit at the broker shows up as drift.
	r.acct.Cash += 50000
	s, _ := f.m.Reconcile(ctx)
	if len(s.Problems) != 1 || !strings.Contains(s.Problems[0], "broker cash moved") {
		t.Fatalf("%v", s.Problems)
	}
	// Clearing after checking re-baselines.
	f.m.Reconcile(ctx)
	if st, err := f.m.ClearHalt(ctx); err != nil || st.Halted {
		t.Fatalf("%+v %v", st, err)
	}
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 0 {
		t.Fatalf("after rebase: %v", s.Problems)
	}
}
