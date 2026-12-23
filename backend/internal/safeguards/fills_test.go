package safeguards

import (
	"context"
	"errors"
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
	since   *time.Time // records the requested start, if set
}

func (h *histRemote) OrdersSince(_ context.Context, after time.Time) ([]alpacapaper.Order, error) {
	if h.since != nil {
		*h.since = after
	}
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
	*local = []broker.Order{{ID: "o1", ClientOrderID: "entry|a", Symbol: "AAPL", Side: broker.Buy, Status: broker.StatusFilled, CreatedAt: done,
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
	*local = []broker.Order{{ID: "o2", ClientOrderID: "pstop|AAPL|1", Symbol: "AAPL", Side: broker.Sell, Status: broker.StatusFilled, CreatedAt: done,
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

// endedFixture has one buy that an ended session (acct0) booked, as the
// broker still lists it.
func endedFixture(t *testing.T) (*fixture, *histRemote, *[]broker.Order) {
	t.Helper()
	f, r, _ := fillsFixture(t)
	done := now.Add(-10 * time.Minute)
	ended := &[]broker.Order{{ID: "o0", AccountID: "acct0", ClientOrderID: "entry|old", Symbol: "MSFT", Side: broker.Buy,
		Status: broker.StatusFilled, CreatedAt: done, FilledQty: money.WholeShares(1), AvgFillPrice: 50000, UpdatedAt: done}}
	f.m.d.EndedOrders = func(context.Context, time.Time) ([]broker.Order, error) { return *ended, nil }
	r.history = []alpacapaper.Order{{ClientOrderID: alpacapaper.ClientOrderID("acct0", "entry|old"), Symbol: "MSFT", Side: "buy",
		FilledQty: "1", FilledAvgPrice: str("500.00"), Status: "filled", UpdatedAt: done.Format(time.RFC3339Nano)}}
	return f, r, ended
}

func TestEndedSessionFillsAreKnown(t *testing.T) {
	ctx := context.Background()
	f, r, ended := endedFixture(t)
	if s, err := f.m.Reconcile(ctx); err != nil || len(s.Problems) != 0 {
		t.Fatalf("recorded fill of an ended session: %+v %v", s.Problems, err)
	}
	// An ended session's protective stop is known by its own id.
	stop := (*ended)[0]
	stop.ID, stop.ClientOrderID, stop.Side = "o1", "pstop|MSFT|1", broker.Sell
	*ended = append(*ended, stop)
	sr := r.history[0]
	sr.ClientOrderID, sr.Side = alpacapaper.StopClientID("acct0", "MSFT", 1), "sell"
	r.history = append(r.history, sr)
	if s, err := f.m.Reconcile(ctx); err != nil || len(s.Problems) != 0 {
		t.Fatalf("recorded stop of an ended session: %+v %v", s.Problems, err)
	}
}

func TestEndedSessionsDoNotHideUnknownFills(t *testing.T) {
	cases := []struct {
		name, want string
		change     func(r *histRemote, ended *[]broker.Order)
	}{
		{"trade made outside the app", "did not place", func(r *histRemote, _ *[]broker.Order) { r.history[0].ClientOrderID = "web-123" }},
		{"same key on an account that is not ours", "did not place", func(r *histRemote, _ *[]broker.Order) {
			r.history[0].ClientOrderID = alpacapaper.ClientOrderID("other", "entry|old")
		}},
		{"stop the ended session never booked", "no exit is booked", func(r *histRemote, _ *[]broker.Order) {
			r.history[0].ClientOrderID = alpacapaper.StopClientID("acct0", "MSFT", 1)
		}},
		{"different quantity", "broker filled 3", func(r *histRemote, _ *[]broker.Order) { r.history[0].FilledQty = "3" }},
		{"filled at the broker, canceled in the book", "local book 0", func(_ *histRemote, e *[]broker.Order) {
			(*e)[0].FilledQty, (*e)[0].Status = 0, broker.StatusCanceled
		}},
		{"different price", "average price", func(r *histRemote, _ *[]broker.Order) { r.history[0].FilledAvgPrice = str("501.00") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			f, r, ended := endedFixture(t)
			c.change(r, ended)
			f.m.Reconcile(ctx)
			s, err := f.m.Reconcile(ctx)
			if err != nil || len(s.Problems) != 1 || !strings.Contains(s.Problems[0], c.want) || !s.Halted {
				t.Fatalf("want a halt with %q: %+v %v", c.want, s, err)
			}
		})
	}
}

func TestUnknownPositionStillHaltsAfterARestart(t *testing.T) {
	ctx := context.Background()
	f, r, _ := endedFixture(t)
	r.positions = []alpacapaper.Position{{Symbol: "MSFT", Qty: "1", Side: "long"}}
	f.m.Reconcile(ctx)
	if s, _ := f.m.Reconcile(ctx); !s.Halted || len(s.Problems) != 1 {
		t.Fatalf("position left by an ended session must halt: %+v", s)
	}
}

func TestEndedOrdersErrorIsNotClean(t *testing.T) {
	f, _, _ := endedFixture(t)
	f.m.d.EndedOrders = func(context.Context, time.Time) ([]broker.Order, error) { return nil, errors.New("db") }
	if s, err := f.m.Reconcile(context.Background()); err == nil || s.CleanSince != nil {
		t.Fatalf("a failed read must not count as clean: %+v %v", s, err)
	}
}

// A stop waits at the broker before it fills, and orders age past the
// window: neither may turn a known order into an unknown one.
func TestFillWindowEdges(t *testing.T) {
	ctx := context.Background()
	f, r, _ := fillsFixture(t)
	var localSince, remoteSince time.Time
	old := now.Add(-fillWindow - 30*time.Minute)
	o := broker.Order{ID: "o1", ClientOrderID: "entry|a", Symbol: "AAPL", Side: broker.Buy, Status: broker.StatusFilled,
		CreatedAt: old, UpdatedAt: old, FilledQty: money.WholeShares(1), AvgFillPrice: 10000}
	f.m.d.LocalOrders = func(_ context.Context, _ string, since time.Time) ([]broker.Order, error) {
		localSince = since
		if o.CreatedAt.Before(since) {
			return nil, nil
		}
		return []broker.Order{o}, nil
	}
	r.since = &remoteSince
	r.history = []alpacapaper.Order{{ClientOrderID: alpacapaper.ClientOrderID("acct1", "entry|a"), Symbol: "AAPL", Side: "buy",
		FilledQty: "1", FilledAvgPrice: str("100.00"), Status: "filled", UpdatedAt: old.Format(time.RFC3339Nano)}}
	if s, err := f.m.Reconcile(ctx); err != nil || len(s.Problems) != 0 {
		t.Fatalf("order just past the window: %+v %v", s.Problems, err)
	}
	if !localSince.Before(remoteSince) {
		t.Fatalf("local orders from %s must reach further back than the broker's from %s", localSince, remoteSince)
	}
}

// Whole-cent rounding moves the average price of a fraction of a share by
// several cents. That is not a mismatch, but a wrong price still is (D-081).
func TestAveragePriceRounding(t *testing.T) {
	for _, c := range []struct {
		name   string
		side   broker.Side
		qty    string
		local  money.Cents
		remote string
		ok     bool
	}{
		{"real META buy of 2026-12-23", broker.Buy, "0.34239", 72978, "729.758", true},
		{"real META sell of 2026-12-23", broker.Sell, "0.34239", 72946, "729.474", true},
		{"fraction, 10 cents off", broker.Buy, "0.34239", 72986, "729.758", false},
		{"fraction, 10 cents under", broker.Sell, "0.34239", 72937, "729.474", false},
		{"one share, 4 cents off", broker.Buy, "1", 10004, "100.00", true},
		{"one share, 5 cents off", broker.Buy, "1", 10005, "100.00", false},
		{"100 shares, 2 cents off", broker.Buy, "100", 10002, "100.00", true},
		{"100 shares, 3 cents off", broker.Buy, "100", 10003, "100.00", false},
		{"100 shares, 3 cents under", broker.Sell, "100", 9997, "100.00", false},
	} {
		q, err := parseQty(c.qty)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fillMismatch(broker.Order{ID: "o", Symbol: "X", Side: c.side, FilledQty: q, AvgFillPrice: c.local},
			alpacapaper.Order{FilledQty: c.qty, FilledAvgPrice: &c.remote})
		if err != nil || (got == "") != c.ok {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
	}
	// An unreadable price is a mismatch. As an error it would silently stop the
	// whole comparison, positions and cash included.
	bad := "abc"
	if got, err := fillMismatch(broker.Order{FilledQty: money.WholeShares(1)}, alpacapaper.Order{FilledQty: "1", FilledAvgPrice: &bad}); err != nil || got == "" {
		t.Errorf("unreadable broker price: %q, %v", got, err)
	}
}
