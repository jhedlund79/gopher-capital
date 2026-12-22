package alpacapaper_test

// Chaos tests: random transport failures, Alpaca 5xx answers, lost
// responses and process restarts against the fake Alpaca. Whatever
// happens, an order is sent at most once and, once the network is healthy
// again, the local book matches Alpaca exactly (D-054).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// chaos sits between the client and the fake. With probability rate a
// request fails in one of three ways: it never leaves (connection
// refused), it is answered 503 by a "proxy" without reaching Alpaca, or
// Alpaca handles it and the response is lost.
type chaos struct {
	next  http.RoundTripper
	mu    sync.Mutex
	rng   *rand.Rand
	rate  float64
	posts map[string]int // POSTs per client_order_id that reached Alpaca
	stats map[string]int
}

func (c *chaos) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	c.mu.Lock()
	mode := 0
	if c.rng.Float64() < c.rate {
		mode = 1 + c.rng.IntN(3)
	}
	c.mu.Unlock()
	switch mode {
	case 1:
		c.count("refused")
		return nil, errors.New("chaos: connection refused")
	case 2:
		c.count("proxy_503")
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(bytes.NewReader(nil)),
			Header: http.Header{}, Request: req}, nil
	}
	if req.Method == http.MethodPost && req.URL.Path == "/v2/orders" {
		var m map[string]string
		_ = json.Unmarshal(body, &m)
		c.mu.Lock()
		c.posts[m["client_order_id"]]++
		c.mu.Unlock()
	}
	res, err := c.next.RoundTrip(req)
	if err == nil && mode == 3 {
		c.count("lost_response")
		res.Body.Close()
		return nil, errors.New("chaos: connection reset after send")
	}
	return res, err
}

func (c *chaos) count(k string) {
	c.mu.Lock()
	c.stats[k]++
	c.mu.Unlock()
}

func (c *chaos) setRate(r float64) {
	c.mu.Lock()
	c.rate = r
	c.mu.Unlock()
}

func TestChaosNeverDuplicatesAndConverges(t *testing.T) {
	for seed := uint64(1); seed <= 12; seed++ {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) { runChaos(t, seed) })
	}
}

func runChaos(t *testing.T, seed uint64) {
	ctx := context.Background()
	e := newEnv(t)
	rng := rand.New(rand.NewPCG(seed, 99))
	srv := httptest.NewServer(e.fake)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	ch := &chaos{next: redirect{to: u}, rng: rand.New(rand.NewPCG(seed, 7)), rate: 0.3, posts: map[string]int{}, stats: map[string]int{}}
	api, err := alpacapaper.NewClient(alpacapaper.ClientConfig{KeyID: "PKTEST", SecretKey: "secret",
		HTTPClient: &http.Client{Transport: ch}, RatePerMinute: 600000, Sleep: func(context.Context, time.Duration) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	restart := func() *alpacapaper.Broker {
		cfg := alpacapaper.Config{Execution: sim.Config{AccountID: e.acct, Now: e.Now,
			IsOpen: func(context.Context) (bool, error) { return true, nil }},
			Sleep: func(context.Context, time.Duration) error { return nil }}
		b, err := alpacapaper.New(api, e.db.Simulation(), prices{sim.Price{Bid: 99.98, Ask: 100, Time: e.now, Source: "quote"}}, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := restart()
	position := func() money.Shares {
		ps, _ := b.Positions(ctx)
		for _, p := range ps {
			if p.Symbol == "AAPL" {
				return p.Qty
			}
		}
		return 0
	}

	for step := 0; step < 60; step++ {
		e.advance(10 * time.Second)
		switch r := rng.IntN(10); {
		case r < 4: // buy
			e.fake.mu.Lock()
			e.fake.fillMode = []string{"fill", "partial", "none"}[rng.IntN(3)]
			e.fake.mu.Unlock()
			_, _ = b.SubmitOrder(ctx, buy(fmt.Sprintf("entry|c%d", step), money.WholeShares(int64(1+rng.IntN(3)))))
		case r < 6: // sell what the book holds
			if q := position(); q > 0 {
				e.fake.mu.Lock()
				e.fake.fillMode = "fill"
				e.fake.mu.Unlock()
				_, _ = b.SubmitOrder(ctx, broker.OrderRequest{ClientOrderID: fmt.Sprintf("exit|c%d", step), Symbol: "AAPL",
					Side: broker.Sell, Type: broker.Market, Qty: q, Intent: broker.IntentExit, Reason: "chaos"})
			}
		case r < 8:
			_ = b.Process(ctx)
		case r < 9: // Alpaca completes some working orders
			completeSome(e.fake, rng)
		default: // the process restarts: a new broker over the same database
			b = restart()
		}
	}

	// Network heals; give pending orders time to resolve.
	ch.setRate(0)
	completeAll(e.fake)
	for i := 0; i < 4; i++ {
		e.advance(3 * time.Minute)
		if err := b.Process(ctx); err != nil {
			t.Fatalf("process after heal: %v", err)
		}
	}

	// 1. No client order id ever reached Alpaca twice.
	for cid, n := range ch.posts {
		if n > 1 {
			t.Fatalf("order %s sent %d times (chaos %v)", cid, n, ch.stats)
		}
	}
	// 2. Every local order is final and its filled quantity matches Alpaca.
	local, err := b.Orders(ctx, broker.OrderFilter{})
	if err != nil {
		t.Fatal(err)
	}
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	var alpacaNet money.Shares
	for _, o := range e.fake.orders {
		q, _ := strconv.ParseFloat(o["filled_qty"].(string), 64)
		n := money.Shares(q * float64(money.ShareUnit))
		if o["side"] == "sell" {
			n = -n
		}
		alpacaNet += n
	}
	byCID := map[string]map[string]any{}
	for cid, o := range e.fake.orders {
		byCID[cid] = o
	}
	filled := 0
	for _, o := range local {
		if o.FilledQty > 0 {
			filled++
		}
		if !o.Status.Final() {
			t.Fatalf("still working after heal: %+v", o)
		}
		ro, sent := byCID[alpacapaper.ClientOrderID(e.acct, o.ClientOrderID)]
		if !sent {
			if o.FilledQty != 0 {
				t.Fatalf("filled locally but unknown at Alpaca: %+v", o)
			}
			continue
		}
		q, _ := strconv.ParseFloat(ro["filled_qty"].(string), 64)
		if want := money.Shares(q * float64(money.ShareUnit)); o.FilledQty != want {
			t.Fatalf("order %s filled %d locally, %d at Alpaca", o.ClientOrderID, o.FilledQty, want)
		}
	}
	if filled == 0 {
		t.Fatal("no order filled: the run exercised nothing")
	}
	// 3. The local position equals Alpaca's net fills.
	ps, _ := b.Positions(ctx)
	var held money.Shares
	for _, p := range ps {
		held += p.Qty
	}
	if held != alpacaNet {
		t.Fatalf("local position %d, Alpaca net %d (chaos %v)", held, alpacaNet, ch.stats)
	}
	if ch.stats["refused"]+ch.stats["proxy_503"]+ch.stats["lost_response"] == 0 {
		t.Fatal("no failures were injected")
	}
}

// completeSome fills or cancels a random subset of working orders at Alpaca.
func completeSome(f *fakeAlpaca, rng *rand.Rand) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.orders {
		if s := o["status"]; s != "new" && s != "partially_filled" {
			continue
		}
		switch rng.IntN(3) {
		case 0:
			o["filled_qty"], o["filled_avg_price"], o["status"] = o["qty"], "100.02", "filled"
		case 1:
			o["status"] = "canceled"
		}
	}
}

// completeAll ends every working order (the end of the trading day).
func completeAll(f *fakeAlpaca) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.orders {
		if s := o["status"]; s == "new" || s == "partially_filled" {
			o["status"] = "canceled"
		}
	}
}
