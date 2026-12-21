package alpacapaper_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/calibration"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/simulation"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// fakeAlpaca is a fixture server for the paper trading API.
type fakeAlpaca struct {
	mu       sync.Mutex
	orders   map[string]map[string]any // by client_order_id
	posts    int
	deletes  int
	hosts    []string
	fillMode string // "fill" (default), "none", "partial"
	// dropNextPost accepts the order but answers 500 (uncertain outcome).
	dropNextPost bool
	// failLookups answers 503 to by_client_order_id this many times.
	failLookups int
	account     string
	positions   string
}

func newFake() *fakeAlpaca {
	return &fakeAlpaca{orders: map[string]map[string]any{}, fillMode: "fill",
		account: `{"id":"acc-1","status":"ACTIVE","currency":"USD","cash":"100000.00","buying_power":"100000.00",
		"regt_buying_power":"100000","non_marginable_buying_power":"100000.123","equity":"100000","last_equity":"99950.5",
		"multiplier":"1","trading_blocked":false,"account_blocked":false,"trade_suspended_by_user":false}`,
		positions: `[]`}
}

func (f *fakeAlpaca) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hosts = append(f.hosts, r.Host)
	if r.Header.Get("APCA-API-KEY-ID") != "PKTEST" || r.Header.Get("APCA-API-SECRET-KEY") != "secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v2/account":
		fmt.Fprint(w, f.account)
	case r.Method == http.MethodGet && r.URL.Path == "/v2/positions":
		fmt.Fprint(w, f.positions)
	case r.Method == http.MethodGet && r.URL.Path == "/v2/orders":
		var out []map[string]any
		all := r.URL.Query().Get("status") == "all"
		for _, o := range f.orders {
			if s := o["status"]; all || s == "new" || s == "partially_filled" || s == "accepted" {
				out = append(out, o)
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.Method == http.MethodGet && r.URL.Path == "/v2/orders:by_client_order_id":
		if f.failLookups > 0 {
			f.failLookups--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		o, ok := f.orders[r.URL.Query().Get("client_order_id")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"order not found"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(o)
	case r.Method == http.MethodPost && r.URL.Path == "/v2/orders":
		f.posts++
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		cid := req["client_order_id"]
		if _, dup := f.orders[cid]; dup {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"code":40010001,"message":"client_order_id must be unique"}`)
			return
		}
		if req["time_in_force"] != "day" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		if req["symbol"] == "NOPE" {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"code":40310000,"message":"insufficient buying power"}`)
			return
		}
		o := map[string]any{"id": fmt.Sprintf("alp-%d", f.posts), "client_order_id": cid, "symbol": req["symbol"],
			"side": req["side"], "type": req["type"], "time_in_force": "day", "qty": req["qty"], "filled_qty": "0",
			"filled_avg_price": nil, "status": "new"}
		if req["type"] == "stop" {
			o["stop_price"] = req["stop_price"]
		}
		switch mode := f.fillMode; {
		case req["type"] == "stop":
			// rests until the test triggers it
		case mode == "fill":
			o["filled_qty"], o["filled_avg_price"], o["status"] = req["qty"], "100.004", "filled"
		case mode == "partial":
			o["filled_qty"], o["filled_avg_price"], o["status"] = "1", "100.00", "partially_filled"
		}
		f.orders[cid] = o
		if f.dropNextPost {
			f.dropNextPost = false
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(o)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v2/orders/"):
		f.deletes++
		id := strings.TrimPrefix(r.URL.Path, "/v2/orders/")
		for _, o := range f.orders {
			if o["id"] == id {
				if o["status"] == "filled" {
					w.WriteHeader(http.StatusUnprocessableEntity)
					return
				}
				o["status"] = "canceled"
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// redirect sends requests (already checked to target the paper host) to
// the fixture server.
type redirect struct{ to *url.URL }

func (r redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = r.to.Scheme, r.to.Host
	return http.DefaultTransport.RoundTrip(req)
}

type prices struct{ p sim.Price }

func (p prices) Price(context.Context, string) (sim.Price, error) { return p.p, nil }

type env struct {
	fake  *fakeAlpaca
	api   *alpacapaper.Client
	b     *alpacapaper.Broker
	db    *storage.DB
	acct  string
	now   time.Time
	nowMu sync.Mutex
}

func (e *env) Now() time.Time { e.nowMu.Lock(); defer e.nowMu.Unlock(); return e.now }
func (e *env) advance(d time.Duration) {
	e.nowMu.Lock()
	e.now = e.now.Add(d)
	e.nowMu.Unlock()
}

func newEnv(t *testing.T) *env { return newEnvWith(t, false) }

func newEnvWith(t *testing.T, stops bool) *env {
	t.Helper()
	ctx := context.Background()
	fake := newFake()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	api, err := alpacapaper.NewClient(alpacapaper.ClientConfig{KeyID: "PKTEST", SecretKey: "secret",
		HTTPClient: &http.Client{Transport: redirect{to: u}}, Sleep: func(context.Context, time.Duration) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{fake: fake, api: api, db: db, acct: "acct_p1", now: time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)}
	if err := db.Simulation().CreateSession(ctx, simulation.Session{ID: "sim_p1", Name: "p", Status: simulation.StatusRunning,
		StartingCapital: 100000, DurationDays: 30, Feed: "iex", StartedAt: e.now, EndsAt: e.now.AddDate(0, 0, 30), CreatedAt: e.now},
		broker.Account{ID: e.acct, SessionID: "sim_p1", StartingCash: 100000, Cash: 100000}); err != nil {
		t.Fatal(err)
	}
	cfg := alpacapaper.Config{Execution: sim.Config{AccountID: e.acct, Now: e.Now,
		IsOpen: func(context.Context) (bool, error) { return true, nil }},
		Sleep: func(context.Context, time.Duration) error { return nil }}
	if stops {
		cfg.Stops = db.Stops()
	}
	b, err := alpacapaper.New(api, db.Simulation(), prices{sim.Price{Bid: 99.98, Ask: 100, Time: e.now, Source: "quote"}}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.b = b
	return e
}

func buy(key string, qty money.Shares) broker.OrderRequest {
	return broker.OrderRequest{ClientOrderID: key, Symbol: "AAPL", Side: broker.Buy, Type: broker.Market, Qty: qty,
		Intent: broker.IntentEntry, Reason: "signal", SignalUID: "sig-" + key}
}

func TestConstructorRefusesNonPaperHosts(t *testing.T) {
	for _, u := range []string{"https://api.alpaca.markets", "http://paper-api.alpaca.markets", "https://paper-api.alpaca.markets.evil.com",
		"https://paper-api.alpaca.markets/v2", "http://127.0.0.1:9999", "https://user@paper-api.alpaca.markets"} {
		if _, err := alpacapaper.NewClient(alpacapaper.ClientConfig{KeyID: "k", SecretKey: "s", BaseURL: u}); !errors.Is(err, alpacapaper.ErrNotPaper) {
			t.Errorf("%s: want ErrNotPaper, got %v", u, err)
		}
	}
	for _, u := range []string{"", "https://paper-api.alpaca.markets", "https://paper-api.alpaca.markets/"} {
		if _, err := alpacapaper.NewClient(alpacapaper.ClientConfig{KeyID: "k", SecretKey: "s", BaseURL: u}); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	if _, err := alpacapaper.NewClient(alpacapaper.ClientConfig{BaseURL: ""}); err == nil {
		t.Error("missing keys accepted")
	}
}

func TestRequestsOnlyGoToPaperHost(t *testing.T) {
	e := newEnv(t)
	if _, err := e.api.Account(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, h := range e.fake.hosts {
		if h != alpacapaper.PaperHost {
			t.Fatalf("request host %q", h)
		}
	}
}

func TestSubmitFillsAndBooksLocally(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	o, err := e.b.SubmitOrder(ctx, buy("entry|s1", money.WholeShares(2)))
	if err != nil {
		t.Fatal(err)
	}
	// 100.004 rounds up to 100.01 for a buy: the book never understates cost.
	if o.Status != broker.StatusFilled || o.FilledQty != money.WholeShares(2) || o.AvgFillPrice != 10001 {
		t.Fatalf("order %+v", o)
	}
	a, _ := e.b.Account(ctx)
	if a.Cash != 100000-20002 {
		t.Fatalf("cash %d", a.Cash)
	}
	ps, _ := e.b.Positions(ctx)
	if len(ps) != 1 || ps[0].Qty != money.WholeShares(2) {
		t.Fatalf("positions %+v", ps)
	}
	// Same idempotency key: no second POST, same order back.
	again, err := e.b.SubmitOrder(ctx, buy("entry|s1", money.WholeShares(2)))
	if err != nil || again.ID != o.ID || e.fake.posts != 1 {
		t.Fatalf("duplicate submit: %+v %v posts=%d", again, err, e.fake.posts)
	}
	// Sell closes the position and books a trade.
	sell := broker.OrderRequest{ClientOrderID: "exit|1", Symbol: "AAPL", Side: broker.Sell, Type: broker.Market,
		Qty: money.WholeShares(2), Intent: broker.IntentExit, Reason: "target"}
	so, err := e.b.SubmitOrder(ctx, sell)
	if err != nil || so.Status != broker.StatusFilled || so.AvgFillPrice != 10000 { // sells round down
		t.Fatalf("sell %+v %v", so, err)
	}
	if ps, _ := e.b.Positions(ctx); len(ps) != 0 {
		t.Fatalf("still open %+v", ps)
	}
	trades, _ := e.db.Simulation().Trades(ctx, e.acct, 5)
	if len(trades) != 1 || trades[0].ExitReason != "target" {
		t.Fatalf("trades %+v", trades)
	}
}

func TestUncertainPostIsResolvedByLookupNotResent(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.fake.dropNextPost = true // Alpaca accepted and filled it, but we got a 502
	o, err := e.b.SubmitOrder(ctx, buy("entry|s2", money.WholeShares(1)))
	if err != nil {
		t.Fatal(err)
	}
	if e.fake.posts != 1 {
		t.Fatalf("order was resent: %d posts", e.fake.posts)
	}
	if o.Status != broker.StatusFilled || o.FilledQty != money.WholeShares(1) {
		t.Fatalf("order %+v", o)
	}
}

func TestUncertainLookupLeavesOrderWorkingThenProcessResolves(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.fake.dropNextPost = true
	e.fake.failLookups = 3 // lookup GET retries 3 times and still fails
	o, err := e.b.SubmitOrder(ctx, buy("entry|s3", money.WholeShares(1)))
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != broker.StatusAccepted || e.fake.posts != 1 {
		t.Fatalf("expected a working order and one POST: %+v posts=%d", o, e.fake.posts)
	}
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	os, _ := e.b.Orders(ctx, broker.OrderFilter{})
	if len(os) != 1 || os[0].Status != broker.StatusFilled || e.fake.posts != 1 {
		t.Fatalf("after process %+v posts=%d", os, e.fake.posts)
	}
}

func TestDefinitiveRejection(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	r := buy("entry|s4", money.WholeShares(1))
	r.Symbol = "NOPE"
	o, err := e.b.SubmitOrder(ctx, r)
	if err != nil || o.Status != broker.StatusRejected || !strings.Contains(o.RejectReason, "insufficient buying power") {
		t.Fatalf("%+v %v", o, err)
	}
}

func TestPartialFillThenCancel(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.fake.fillMode = "partial"
	o, err := e.b.SubmitOrder(ctx, buy("entry|s5", money.WholeShares(3)))
	if err != nil || o.Status != broker.StatusPartiallyFilled || o.FilledQty != money.WholeShares(1) {
		t.Fatalf("%+v %v", o, err)
	}
	// Process is idempotent: the same cumulative fill is not booked twice.
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	fills, _ := e.db.Simulation().AllFills(ctx, e.acct)
	if len(fills) != 1 {
		t.Fatalf("fills %+v", fills)
	}
	c, err := e.b.CancelOrder(ctx, o.ID, "entry order expired")
	if err != nil || c.Status != broker.StatusCanceled || c.RejectReason != "entry order expired" || e.fake.deletes != 1 {
		t.Fatalf("cancel %+v %v", c, err)
	}
	if _, err := e.b.CancelOrder(ctx, o.ID, "again"); !errors.Is(err, broker.ErrFinal) {
		t.Fatalf("want ErrFinal, got %v", err)
	}
}

func TestNeverPlacedOrderIsEndedNotResent(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.fake.fillMode = "none"
	// Simulate a crash after the local insert: record the order through the
	// broker with Alpaca refusing every request, then recover.
	e.fake.failLookups = 0
	o, err := e.b.SubmitOrder(ctx, buy("entry|s6", money.WholeShares(1)))
	if err != nil || o.Status != broker.StatusAccepted {
		t.Fatalf("%+v %v", o, err)
	}
	// Remove it at the fake (as if Alpaca never had it).
	e.fake.mu.Lock()
	e.fake.orders = map[string]map[string]any{}
	e.fake.mu.Unlock()
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	os, _ := e.b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if len(os) != 1 {
		t.Fatalf("ended too early: %+v", os)
	}
	e.advance(3 * time.Minute)
	if err := e.b.Process(ctx); err != nil {
		t.Fatal(err)
	}
	all, _ := e.b.Orders(ctx, broker.OrderFilter{})
	if all[0].Status != broker.StatusRejected || e.fake.posts != 1 {
		t.Fatalf("%+v posts=%d", all[0], e.fake.posts)
	}
}

func TestShortSellRefusedLocally(t *testing.T) {
	e := newEnv(t)
	o, err := e.b.SubmitOrder(context.Background(), broker.OrderRequest{ClientOrderID: "x", Symbol: "AAPL", Side: broker.Sell,
		Type: broker.Market, Qty: money.WholeShares(1), Intent: broker.IntentExit})
	if err != nil || o.Status != broker.StatusRejected || e.fake.posts != 0 {
		t.Fatalf("%+v %v posts=%d", o, err, e.fake.posts)
	}
}

func TestRemoteAccountParsesOptionalPDTFields(t *testing.T) {
	e := newEnv(t)
	a, err := e.b.RemoteAccount(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a.BuyingPower.Cents() != 10000000 || a.NonMarginableBuyingPower.Cents() != 10000012 || a.Multiplier != 1 ||
		a.DaytradeCount != nil || a.PatternDayTrader != nil {
		t.Fatalf("%+v", a)
	}
	e.fake.account = `{"id":"a","cash":"5","buying_power":"5","multiplier":"4","pattern_day_trader":false,"daytrade_count":2}`
	a, err = e.b.RemoteAccount(context.Background())
	if err != nil || a.DaytradeCount == nil || *a.DaytradeCount != 2 || a.PatternDayTrader == nil {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestClientOrderIDDeterministicAndBounded(t *testing.T) {
	a := alpacapaper.ClientOrderID("acct", "entry|"+strings.Repeat("x", 500))
	if a != alpacapaper.ClientOrderID("acct", "entry|"+strings.Repeat("x", 500)) || len(a) > 128 {
		t.Fatal(a)
	}
	if a == alpacapaper.ClientOrderID("acct2", "entry|"+strings.Repeat("x", 500)) {
		t.Fatal("account not part of id")
	}
}

func TestFillsCarrySubmitQuoteForCalibration(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	if _, err := e.b.SubmitOrder(ctx, buy("entry|cal", money.WholeShares(2))); err != nil {
		t.Fatal(err)
	}
	fs, err := e.db.Simulation().PaperFills(ctx, time.Time{}, 10)
	if err != nil || len(fs) != 1 {
		t.Fatalf("paper fills %+v %v", fs, err)
	}
	f := fs[0]
	// Quote 99.98 x 100.00, fill 100.01: slippage is measured against the ask.
	if f.Bid != 99.98 || f.Ask != 100 || f.Price != 10001 || f.Slippage != 2 {
		t.Fatalf("fill %+v", f)
	}
	if bps, ok := calibration.SlippageBps(f); !ok || bps < 0.99 || bps > 1.01 {
		t.Fatalf("bps %v %v", bps, ok)
	}
}
