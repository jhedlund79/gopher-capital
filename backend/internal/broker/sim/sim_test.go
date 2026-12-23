package sim_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

var t0 = time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)

type prices struct {
	mu sync.Mutex
	m  map[string]sim.Price
}

func (p *prices) set(sym string, bid, ask float64, bs, as int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.m[sym] = sim.Price{Bid: bid, Ask: ask, BidSize: bs, AskSize: as, Time: t0, Source: "quote"}
}

func (p *prices) Price(_ context.Context, sym string) (sim.Price, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	q, ok := p.m[sym]
	if !ok {
		return sim.Price{}, broker.ErrNotFound
	}
	return q, nil
}

type env struct {
	b     *sim.Broker
	p     *prices
	open  bool
	store *storage.SimStore
}

func newEnv(t *testing.T, mod func(*sim.Config)) *env {
	t.Helper()
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st := db.Simulation()
	if err := st.CreateSession(ctx, simulation.Session{ID: "s1", Status: simulation.StatusRunning,
		StartingCapital: 100000, DurationDays: 30, Feed: "iex", StartedAt: t0, EndsAt: t0.AddDate(0, 0, 30), CreatedAt: t0},
		broker.Account{ID: "a1", StartingCash: 100000, Cash: 100000}); err != nil {
		t.Fatal(err)
	}
	e := &env{p: &prices{m: map[string]sim.Price{}}, open: true, store: st}
	n := 0
	cfg := sim.Config{AccountID: "a1", Now: func() time.Time { return t0 },
		IsOpen: func(context.Context) (bool, error) { return e.open, nil },
		NewID:  func() string { n++; return "o" + string(rune('0'+n)) }}
	if mod != nil {
		mod(&cfg)
	}
	if e.b, err = sim.New(st, e.p, cfg); err != nil {
		t.Fatal(err)
	}
	return e
}

func buy(cid string, qty int64) broker.OrderRequest {
	return broker.OrderRequest{ClientOrderID: cid, Symbol: "AAPL", Side: broker.Buy, Type: broker.Market, Qty: money.WholeShares(qty),
		Intent: broker.IntentEntry, Reason: "signal", Stop: 9900, Target: 10300}
}

func sell(cid string, qty int64) broker.OrderRequest {
	return broker.OrderRequest{ClientOrderID: cid, Symbol: "AAPL", Side: broker.Sell, Type: broker.Market, Qty: money.WholeShares(qty),
		Intent: broker.IntentExit, Reason: "target"}
}

func TestRoundTripAccounting(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil)
	e.p.set("AAPL", 99.98, 100.00, 0, 0)

	o, err := e.b.SubmitOrder(ctx, buy("c1", 2))
	if err != nil || o.Status != broker.StatusFilled {
		t.Fatalf("buy: %+v %v", o, err)
	}
	if o.AvgFillPrice != 10005 { // ask 100.00 + 5 bps slippage
		t.Fatalf("fill price %v", o.AvgFillPrice)
	}
	// Idempotent resubmission.
	again, err := e.b.SubmitOrder(ctx, buy("c1", 2))
	if err != nil || again.ID != o.ID {
		t.Fatalf("resubmit created a new order: %+v %v", again, err)
	}
	acct, _ := e.b.Account(ctx)
	if acct.Cash != 100000-20010 {
		t.Fatalf("cash after buy %v", acct.Cash)
	}
	ps, _ := e.b.Positions(ctx)
	if len(ps) != 1 || ps[0].Qty != money.WholeShares(2) || ps[0].CostBasis != 20010 || ps[0].Stop != 9900 {
		t.Fatalf("position %+v", ps)
	}

	e.p.set("AAPL", 101.00, 101.02, 0, 0)
	s, err := e.b.SubmitOrder(ctx, sell("c2", 2))
	if err != nil || s.Status != broker.StatusFilled || s.AvgFillPrice != 10094 {
		t.Fatalf("sell %+v %v", s, err)
	}
	acct, _ = e.b.Account(ctx)
	// proceeds 2*100.94 = 201.88, fee 1c, cost 200.10 → +1.77
	if acct.Cash != 100177 || acct.Realized != 177 || acct.Fees != 1 {
		t.Fatalf("account %+v", acct)
	}
	if ps, _ := e.b.Positions(ctx); len(ps) != 0 {
		t.Fatalf("position not closed: %+v", ps)
	}
	trades, _ := e.store.Trades(ctx, "a1", 10)
	if len(trades) != 1 || trades[0].NetPnL != 177 || trades[0].GrossPnL != 178 || trades[0].ExitReason != "target" {
		t.Fatalf("trades %+v", trades)
	}
}

func TestRejections(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil)
	e.p.set("AAPL", 99.98, 100.00, 0, 0)

	if o, _ := e.b.SubmitOrder(ctx, sell("s", 1)); o.Status != broker.StatusRejected {
		t.Fatalf("short sell not rejected: %+v", o)
	}
	if o, _ := e.b.SubmitOrder(ctx, buy("big", 20)); o.Status != broker.StatusRejected {
		t.Fatalf("over buying power not rejected: %+v", o)
	}
	bad := buy("dir", 1)
	bad.Intent = broker.IntentExit
	if o, _ := e.b.SubmitOrder(ctx, bad); o.Status != broker.StatusRejected {
		t.Fatalf("buy with exit intent not rejected: %+v", o)
	}
	e.open = false
	if o, _ := e.b.SubmitOrder(ctx, buy("closed", 1)); o.Status != broker.StatusRejected || o.RejectReason != "market is closed" {
		t.Fatalf("closed market: %+v", o)
	}
	e.open = true
	e.p.mu.Lock()
	q := e.p.m["AAPL"]
	q.Time = t0.Add(-10 * time.Minute)
	e.p.m["AAPL"] = q
	e.p.mu.Unlock()
	if o, _ := e.b.SubmitOrder(ctx, buy("stale", 1)); o.Status != broker.StatusRejected {
		t.Fatalf("stale quote: %+v", o)
	}
	acct, _ := e.b.Account(ctx)
	if acct.Cash != 100000 {
		t.Fatalf("rejections moved cash: %v", acct.Cash)
	}
}

func TestPartialFillsAndProcess(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sim.Config) { c.PartialFills = true })
	e.p.set("AAPL", 99.98, 100.00, 1, 1)
	o, err := e.b.SubmitOrder(ctx, buy("p", 3))
	if err != nil || o.Status != broker.StatusPartiallyFilled || o.FilledQty != money.WholeShares(1) {
		t.Fatalf("partial: %+v %v", o, err)
	}
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	e.p.set("AAPL", 99.98, 100.00, 5, 5)
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	os, _ := e.b.Orders(ctx, broker.OrderFilter{})
	if os[0].Status != broker.StatusFilled || os[0].FilledQty != money.WholeShares(3) {
		t.Fatalf("after process: %+v", os[0])
	}
	ps, _ := e.b.Positions(ctx)
	if ps[0].Qty != money.WholeShares(3) {
		t.Fatalf("position %+v", ps)
	}
	fills, _ := e.store.AllFills(ctx, "a1")
	if len(fills) != 3 {
		t.Fatalf("fills %d", len(fills))
	}
}

func TestLimitAndWorstPrice(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil)
	e.p.set("AAPL", 100.48, 100.50, 0, 0)
	r := buy("l", 1)
	r.Type, r.LimitPrice = broker.Limit, 10000
	o, _ := e.b.SubmitOrder(ctx, r)
	if o.Status != broker.StatusAccepted || o.FilledQty != money.WholeShares(0) {
		t.Fatalf("non-marketable limit filled: %+v", o)
	}
	e.p.set("AAPL", 99.95, 99.97, 0, 0)
	_ = e.b.Process(ctx)
	os, _ := e.b.Orders(ctx, broker.OrderFilter{})
	if os[0].Status != broker.StatusFilled || os[0].AvgFillPrice != 10000 {
		t.Fatalf("limit fill must not exceed limit: %+v", os[0])
	}

	// A stop hit between polls: bid has recovered to 101 but the fill is
	// capped at the 99.00 stop, minus slippage.
	e.p.set("AAPL", 101.00, 101.02, 0, 0)
	sr := sell("stop", 1)
	sr.WorstPrice = money.Cents(9900)
	s, _ := e.b.SubmitOrder(ctx, sr)
	if s.Status != broker.StatusFilled || s.AvgFillPrice != 9895 {
		t.Fatalf("worst-price sell: %+v", s)
	}
}

func TestCancel(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, nil)
	e.p.set("AAPL", 100.48, 100.50, 0, 0)
	r := buy("l", 1)
	r.Type, r.LimitPrice = broker.Limit, 9000
	o, _ := e.b.SubmitOrder(ctx, r)
	c, err := e.b.CancelOrder(ctx, o.ID, "test")
	if err != nil || c.Status != broker.StatusCanceled {
		t.Fatalf("cancel %+v %v", c, err)
	}
	if _, err := e.b.CancelOrder(ctx, o.ID, "again"); err != broker.ErrFinal {
		t.Fatalf("second cancel: %v", err)
	}
}

func TestFractionalRoundTrip(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sim.Config) { c.Fractional = true })
	e.p.set("AAPL", 285.90, 286.02, 0, 0)
	q := money.SharesFor(25000, 28617) // $250 at the slipped ask
	req := buy("f1", 0)
	req.Qty = q
	o, err := e.b.SubmitOrder(ctx, req)
	if err != nil || o.Status != broker.StatusFilled || o.FilledQty != q || q%money.ShareUnit == 0 {
		t.Fatalf("buy: %+v %v", o, err)
	}
	acct, _ := e.b.Account(ctx)
	cost := money.ValueUp(o.AvgFillPrice, q)
	if acct.Cash != 100000-cost || cost > 25000 {
		t.Fatalf("cash %s cost %s", acct.Cash, cost)
	}
	// Sell half, then the rest: cost basis prorates and the book reconciles.
	e.p.set("AAPL", 290.00, 290.10, 0, 0)
	half := q / 2
	s1 := sell("f2", 0)
	s1.Qty = half
	if o, err := e.b.SubmitOrder(ctx, s1); err != nil || o.Status != broker.StatusFilled {
		t.Fatalf("sell half: %+v %v", o, err)
	}
	s2 := sell("f3", 0)
	s2.Qty = q - half
	if o, err := e.b.SubmitOrder(ctx, s2); err != nil || o.Status != broker.StatusFilled {
		t.Fatalf("sell rest: %+v %v", o, err)
	}
	if ps, _ := e.b.Positions(ctx); len(ps) != 0 {
		t.Fatalf("position left: %+v", ps)
	}
	acct, _ = e.b.Account(ctx)
	trades, _ := e.store.Trades(ctx, "a1", 10)
	if len(trades) != 1 || trades[0].Qty != q || acct.Cash != 100000+acct.Realized || trades[0].NetPnL != acct.Realized || acct.Realized <= 0 {
		t.Fatalf("account %+v trades %+v", acct, trades)
	}
}

func TestNoCosts(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sim.Config) { c.NoCosts, c.SlippageBps, c.CommissionCents = true, 50, 100 })
	e.p.set("AAPL", 100.004, 100.004, 0, 0)
	o, err := e.b.SubmitOrder(ctx, buy("c1", 2))
	if err != nil || o.AvgFillPrice != 10000 {
		t.Fatalf("buy %+v %v", o, err)
	}
	e.p.set("AAPL", 100.996, 100.996, 0, 0)
	if o, err = e.b.SubmitOrder(ctx, sell("c2", 2)); err != nil || o.AvgFillPrice != 10100 {
		t.Fatalf("sell %+v %v", o, err)
	}
	if a, _ := e.b.Account(ctx); a.Cash != 100200 || a.Fees != 0 {
		t.Fatalf("account %+v", a)
	}
}
