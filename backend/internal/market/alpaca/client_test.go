package alpaca

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// The fixtures in testdata follow the response schemas in Alpaca's published
// OpenAPI docs (checked 2026-12-20). They are hand-made, not live recordings.

type fakeAlpaca struct {
	t        *testing.T
	mu       sync.Mutex
	requests []*http.Request
	handle   func(w http.ResponseWriter, r *http.Request)
}

func (f *fakeAlpaca) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Clone(context.Background()))
	f.mu.Unlock()
	if r.Header.Get("APCA-API-KEY-ID") != "key" || r.Header.Get("APCA-API-SECRET-KEY") != "secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	f.handle(w, r)
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newTestClient(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) (*Client, *fakeAlpaca) {
	t.Helper()
	fake := &fakeAlpaca{t: t, handle: h}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	c, err := New(Config{
		KeyID: "key", SecretKey: "secret", DataURL: srv.URL, TradingURL: srv.URL,
		RatePerMinute: 60000,
		Sleep:         func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, fake
}

func TestBarsPaginatesAndSetsIEXFeed(t *testing.T) {
	c, fake := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/stocks/bars" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("page_token") == "" {
			w.Write(fixture(t, "bars_page1.json"))
		} else {
			w.Write(fixture(t, "bars_page2.json"))
		}
	})
	start := time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC)
	got, err := c.Bars(context.Background(), market.BarsRequest{
		Symbols: []string{"AAPL", "SPY"}, Timeframe: "5Min", Start: start, End: start.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got["AAPL"]) != 2 || len(got["SPY"]) != 1 {
		t.Fatalf("got %d AAPL / %d SPY bars", len(got["AAPL"]), len(got["SPY"]))
	}
	b := got["AAPL"][1]
	if !b.Start.Equal(start.Add(5*time.Minute)) || b.Close != 251.05 || b.Volume != 30211 || b.Feed != market.FeedIEX || b.Timeframe != "5Min" {
		t.Errorf("unexpected bar %+v", b)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("want 2 requests, got %d", len(fake.requests))
	}
	q := fake.requests[0].URL.Query()
	for k, want := range map[string]string{"feed": "iex", "timeframe": "5Min", "adjustment": "raw", "symbols": "AAPL,SPY", "start": "2026-12-18T14:30:00Z"} {
		if q.Get(k) != want {
			t.Errorf("query %s=%q, want %q", k, q.Get(k), want)
		}
	}
	if fake.requests[1].URL.Query().Get("page_token") != "QUFQTHxNfDIwMjYtMTItMTg=" {
		t.Error("second request did not send page_token")
	}
}

func TestLatestQuotes(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write(fixture(t, "quotes_latest.json")) })
	got, err := c.LatestQuotes(context.Background(), []string{"AAPL"}, "")
	if err != nil {
		t.Fatal(err)
	}
	q := got["AAPL"]
	if q.BidPrice != 251.28 || q.AskPrice != 251.32 || q.AskSize != 2 || q.Feed != market.FeedIEX || q.Tape != "C" || len(q.Conditions) != 1 {
		t.Errorf("unexpected quote %+v", q)
	}
}

func TestAsset(t *testing.T) {
	c, fake := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write(fixture(t, "asset_aapl.json")) })
	a, err := c.Asset(context.Background(), "AAPL")
	if err != nil {
		t.Fatal(err)
	}
	if a.Symbol != "AAPL" || !a.Tradable || a.Exchange != "NASDAQ" || a.ProviderID == "" {
		t.Errorf("unexpected asset %+v", a)
	}
	if fake.requests[0].URL.Path != "/v2/assets/AAPL" {
		t.Errorf("path %s", fake.requests[0].URL.Path)
	}
}

func TestAssetFractionable(t *testing.T) {
	for body, want := range map[string]bool{`{"fractionable":false}`: true, `{"fractionable":true}`: false, `{}`: false} {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
		if a, err := c.Asset(context.Background(), "KORU"); err != nil || a.NotFractionable != want {
			t.Errorf("%s: %+v %v", body, a, err)
		}
	}
}

func TestCalendarV3DetectsEarlyClose(t *testing.T) {
	c, fake := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write(fixture(t, "calendar_v3.json")) })
	got, err := c.Calendar(context.Background(), time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC), time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if fake.requests[0].URL.Path != "/v3/calendar/XNYS" || fake.requests[0].URL.Query().Get("start") != "2026-11-25" {
		t.Errorf("request %s", fake.requests[0].URL)
	}
	if len(got) != 2 {
		t.Fatalf("got %d sessions", len(got))
	}
	if got[0].EarlyClose || !got[0].Open.Equal(time.Date(2026, 11, 25, 14, 30, 0, 0, time.UTC)) || !got[0].Close.Equal(time.Date(2026, 11, 25, 21, 0, 0, 0, time.UTC)) {
		t.Errorf("regular day wrong: %+v", got[0])
	}
	if !got[1].EarlyClose || !got[1].Close.Equal(time.Date(2026, 11, 27, 18, 0, 0, 0, time.UTC)) {
		t.Errorf("early close wrong: %+v", got[1])
	}
}

func TestCalendarFallsBackToV2(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/calendar" {
			w.Write(fixture(t, "calendar_v2.json"))
			return
		}
		http.NotFound(w, r)
	})
	got, err := c.Calendar(context.Background(), time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC), time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	// July: EDT (UTC-4), so 09:30 local is 13:30 UTC.
	if len(got) != 2 || !got[0].Open.Equal(time.Date(2026, 7, 2, 13, 30, 0, 0, time.UTC)) || got[0].EarlyClose {
		t.Errorf("unexpected %+v", got)
	}
}

func TestRetriesOn429And5xx(t *testing.T) {
	calls := 0
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch calls {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.Write(fixture(t, "quotes_latest.json"))
		}
	})
	if _, err := c.LatestQuotes(context.Background(), []string{"AAPL"}, market.FeedIEX); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Errorf("calls=%d", calls)
	}
}

func TestGivesUpAfterMaxAttempts(t *testing.T) {
	calls := 0
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(http.StatusServiceUnavailable) })
	if _, err := c.LatestQuotes(context.Background(), []string{"AAPL"}, market.FeedIEX); err == nil {
		t.Fatal("expected error")
	}
	if calls != maxAttempts {
		t.Errorf("calls=%d", calls)
	}
}

func TestErrorMapping(t *testing.T) {
	for code, want := range map[int]error{401: ErrUnauthorized, 403: ErrForbidden, 404: ErrNotFound} {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			w.Write([]byte(`{"message":"nope"}`))
		})
		_, err := c.Asset(context.Background(), "ZZZZ")
		if !errors.Is(err, want) {
			t.Errorf("HTTP %d: got %v, want %v", code, err, want)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("error leaks secret: %v", err)
		}
	}
}

func TestNeverSendsNonGET(t *testing.T) {
	c, fake := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "bars"):
			w.Write(fixture(t, "bars_page2.json"))
		case strings.Contains(r.URL.Path, "quotes"):
			w.Write(fixture(t, "quotes_latest.json"))
		case strings.Contains(r.URL.Path, "assets"):
			w.Write(fixture(t, "asset_aapl.json"))
		default:
			w.Write(fixture(t, "calendar_v3.json"))
		}
	})
	ctx := context.Background()
	now := time.Now()
	c.Bars(ctx, market.BarsRequest{Symbols: []string{"SPY"}, Timeframe: "5Min", Start: now, End: now})
	c.LatestQuotes(ctx, []string{"AAPL"}, "")
	c.Asset(ctx, "AAPL")
	c.Calendar(ctx, now, now)
	for _, r := range fake.requests {
		if r.Method != http.MethodGet {
			t.Errorf("non-GET request %s %s", r.Method, r.URL)
		}
		if strings.Contains(r.URL.Path, "order") || strings.Contains(r.URL.Path, "position") {
			t.Errorf("client touched a trading endpoint: %s", r.URL.Path)
		}
	}
}

func TestNewRequiresKeys(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("expected error without keys")
	}
}

func TestScreenerEndpoints(t *testing.T) {
	c, fake := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1beta1/screener/stocks/most-actives":
			if r.URL.Query().Get("by") != "volume" || r.URL.Query().Get("top") != "100" {
				t.Errorf("bad query %s", r.URL.RawQuery)
			}
			w.Write(fixture(t, "most_actives.json"))
		case "/v1beta1/screener/stocks/movers":
			if r.URL.Query().Get("top") != "50" {
				t.Errorf("bad query %s", r.URL.RawQuery)
			}
			w.Write(fixture(t, "movers.json"))
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()
	acts, updated, err := c.MostActives(ctx, "bogus", 500)
	if err != nil || len(acts) != 3 || acts[0].Symbol != "NVDA" || acts[0].Volume != 182000000 || updated.IsZero() {
		t.Fatalf("most actives = %+v %v %v", acts, updated, err)
	}
	mv, err := c.Movers(ctx, 99)
	if err != nil || len(mv.Gainers) != 2 || mv.Gainers[0].PercentChange != 8.4 || len(mv.Losers) != 1 {
		t.Fatalf("movers = %+v %v", mv, err)
	}
	for _, r := range fake.requests {
		if r.Method != http.MethodGet {
			t.Errorf("non-GET request %s %s", r.Method, r.URL)
		}
	}
}

func TestNewsPaginatesWithGETOnly(t *testing.T) {
	c, fake := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta1/news" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("symbols") != "AAPL,MSFT" || q.Get("sort") != "desc" || q.Get("include_content") != "false" ||
			(q.Get("limit") != "50" && q.Get("limit") != "2") || q.Get("start") != "2026-12-17T00:00:00Z" {
			t.Errorf("bad query %s", r.URL.RawQuery)
		}
		if q.Get("page_token") == "" {
			w.Write(fixture(t, "news_page1.json"))
		} else {
			w.Write(fixture(t, "news_page2.json"))
		}
	})
	got, err := c.News(context.Background(), []string{"AAPL", "MSFT"}, time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].ID != 41230001 || got[0].URL == "" || got[1].URL != "" || len(got[1].Symbols) != 3 ||
		got[2].Headline != "Microsoft Announces New Data Center Investment" || got[0].CreatedAt.Location() != time.UTC {
		t.Fatalf("news = %+v", got)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("want 2 pages, got %d requests", len(fake.requests))
	}
	for _, r := range fake.requests {
		if r.Method != http.MethodGet {
			t.Errorf("non-GET request %s %s", r.Method, r.URL)
		}
	}
	// limit stops pagination early.
	fake.requests = nil
	if got, err := c.News(context.Background(), []string{"AAPL", "MSFT"}, time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), 2); err != nil || len(got) != 2 {
		t.Fatalf("limited = %d %v", len(got), err)
	}
}
