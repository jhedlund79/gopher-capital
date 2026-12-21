package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/config"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// fakeAlpacaServer serves calendar, asset, bars and quotes relative to the
// real clock: a session that opened two hours ago, with 5-minute bars up to now.
func fakeAlpacaServer(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	now := time.Now().UTC()
	open := now.Truncate(5 * time.Minute).Add(-2 * time.Hour)
	closeAt := open.Add(390 * time.Minute)
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		if r.Method != http.MethodGet {
			t.Errorf("non-GET request to Alpaca: %s %s", r.Method, r.URL)
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/v3/calendar/"):
			fmt.Fprintf(w, `{"market":{"acronym":"NYSE","name":"NYSE","timezone":"America/New_York"},"calendar":[{"date":%q,"core_start":%q,"core_end":%q}]}`,
				market.ExchangeDate(open), open.Format(time.RFC3339), closeAt.Format(time.RFC3339))
		case strings.HasPrefix(r.URL.Path, "/v2/assets/"):
			sym := strings.TrimPrefix(r.URL.Path, "/v2/assets/")
			fmt.Fprintf(w, `{"id":"x","class":"us_equity","exchange":"NASDAQ","symbol":%q,"name":"Test","status":"active","tradable":true}`, sym)
		case r.URL.Path == "/v2/stocks/bars":
			sym := r.URL.Query().Get("symbols")
			var bars []string
			for ts := open; ts.Before(now); ts = ts.Add(5 * time.Minute) {
				bars = append(bars, fmt.Sprintf(`{"t":%q,"o":100,"h":101,"l":99,"c":100.5,"v":1000,"n":10,"vw":100.2}`, ts.Format(time.RFC3339)))
			}
			fmt.Fprintf(w, `{"bars":{%q:[%s]},"next_page_token":null}`, sym, strings.Join(bars, ","))
		case r.URL.Path == "/v2/stocks/quotes/latest":
			var parts []string
			for _, sym := range strings.Split(r.URL.Query().Get("symbols"), ",") {
				parts = append(parts, fmt.Sprintf(`%q:{"t":%q,"ap":100.6,"as":1,"ax":"V","bp":100.5,"bs":2,"bx":"V","c":["R"],"z":"C"}`, sym, time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano)))
			}
			fmt.Fprintf(w, `{"quotes":{%s}}`, strings.Join(parts, ","))
		case r.URL.Path == "/v1beta1/screener/stocks/most-actives":
			fmt.Fprint(w, `{"most_actives":[{"symbol":"NVDA","volume":180000000,"trade_count":900000},{"symbol":"AAPL","volume":90000000,"trade_count":500000},{"symbol":"PENNY","volume":80000000,"trade_count":10}],"last_updated":"2026-12-18T21:00:00Z"}`)
		case r.URL.Path == "/v1beta1/screener/stocks/movers":
			fmt.Fprint(w, `{"gainers":[{"symbol":"PLTR","percent_change":7.5,"change":5,"price":71},{"symbol":"PENNY","percent_change":12,"change":0.2,"price":1.9}],"losers":[],"market_type":"stocks","last_updated":"2026-12-18T21:00:00Z"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func TestMarketEndToEnd(t *testing.T) {
	srv, seen := fakeAlpacaServer(t)
	env := map[string]string{
		"DATABASE_PATH":      filepath.Join(t.TempDir(), "app.db"),
		"API_TOKEN":          "tok",
		"ALPACA_API_KEY":     "key",
		"ALPACA_SECRET_KEY":  "secret",
		"ALPACA_DATA_URL":    srv.URL,
		"ALPACA_TRADING_URL": srv.URL,
		"MARKET_SYMBOLS":     "AAPL,SPY",
	}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.db.Close() })
	h := a.server.Handler

	do := func(method, path, body string, auth bool) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			req.Header.Set("Authorization", "Bearer tok")
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		var out map[string]any
		json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}

	if code, _ := do(http.MethodPost, "/api/v1/market/sync", "", false); code != http.StatusUnauthorized {
		t.Fatalf("sync without token: %d", code)
	}
	code, rep := do(http.MethodPost, "/api/v1/market/sync", "", true)
	if code != http.StatusOK || rep["ok"] != true {
		t.Fatalf("sync: %d %v", code, rep)
	}

	code, st := do(http.MethodGet, "/api/v1/market/status", "", false)
	mkt, _ := st["market"].(map[string]any)
	if code != http.StatusOK || st["provider_configured"] != true || st["feed"] != "iex" || mkt["is_open"] != true || mkt["calendar_known"] != true {
		t.Fatalf("status: %d %v", code, st)
	}

	code, bars := do(http.MethodGet, "/api/v1/market/bars?symbol=AAPL", "", false)
	report, _ := bars["report"].(map[string]any)
	if code != http.StatusOK || report["usable"] != true || report["stale"] != false || report["present_bars"].(float64) < 20 {
		t.Fatalf("bars: %d %v", code, report)
	}

	code, q := do(http.MethodGet, "/api/v1/market/quotes/latest?symbol=SPY", "", false)
	if code != http.StatusOK || q["usable"] != true {
		t.Fatalf("quote: %d %v", code, q)
	}

	if code, _ := do(http.MethodGet, "/api/v1/market/bars?symbol=bad!", "", false); code != http.StatusBadRequest {
		t.Errorf("bad symbol: %d", code)
	}

	// Scanner and strategies.
	code, sc := do(http.MethodPost, "/api/v1/scanner/run", "", true)
	scan, _ := sc["scan"].(map[string]any)
	if code != http.StatusOK || scan["live"] != true || scan["error"] != nil || len(scan["symbols"].([]any)) != 2 {
		t.Fatalf("scan: %d %v", code, sc)
	}
	first := scan["symbols"].([]any)[0].(map[string]any)
	if first["evaluation"] == nil {
		t.Errorf("no evaluation: %v", first)
	}
	if code, last := do(http.MethodGet, "/api/v1/scanner", "", false); code != http.StatusOK || last["scan"] == nil {
		t.Errorf("last scan: %d %v", code, last)
	}
	code, strats := do(http.MethodGet, "/api/v1/strategies", "", false)
	if code != http.StatusOK || len(strats["strategies"].([]any)) != 2 {
		t.Fatalf("strategies: %d %v", code, strats)
	}
	if code, _ := do(http.MethodPut, "/api/v1/strategies/orb/enabled", `{"enabled":true}`, false); code != http.StatusUnauthorized {
		t.Errorf("enable without token: %d", code)
	}
	if code, _ := do(http.MethodPut, "/api/v1/strategies/momentum/enabled", `{"enabled":false}`, true); code != http.StatusConflict {
		t.Errorf("disabling the only enabled strategy: %d", code)
	}
	if code, en := do(http.MethodPut, "/api/v1/strategies/orb/enabled", `{"enabled":true}`, true); code != http.StatusOK || en["enabled"] != true {
		t.Errorf("enable orb: %d %v", code, en)
	}
	if code, _ := do(http.MethodPut, "/api/v1/strategies/orb/enabled", `{}`, true); code != http.StatusBadRequest {
		t.Errorf("enable without body: %d", code)
	}
	if code, _ := do(http.MethodPut, "/api/v1/strategies/momentum/params", `{"rsi_min":55}`, false); code != http.StatusUnauthorized {
		t.Errorf("param update without token: %d", code)
	}
	code, upd := do(http.MethodPut, "/api/v1/strategies/momentum/params", `{"rsi_min":55}`, true)
	if code != http.StatusOK || upd["params"].(map[string]any)["rsi_min"] != float64(55) {
		t.Errorf("param update: %d %v", code, upd)
	}
	if code, _ := do(http.MethodPut, "/api/v1/strategies/momentum/params", `{"ema_fast":99}`, true); code != http.StatusBadRequest {
		t.Errorf("invalid params accepted: %d", code)
	}
	if code, sigs := do(http.MethodGet, "/api/v1/signals?limit=5", "", false); code != http.StatusOK || sigs["signals"] == nil {
		t.Errorf("signals: %d %v", code, sigs)
	}

	var n int
	a.db.QueryRow(`SELECT count(*) FROM audit_events WHERE category='market' AND action='sync'`).Scan(&n)
	if n != 1 {
		t.Errorf("market sync audit rows = %d", n)
	}
	for _, s := range *seen {
		if strings.Contains(s, "order") || strings.Contains(s, "position") {
			t.Errorf("touched trading endpoint: %s", s)
		}
	}
}

func TestMarketWithoutKeys(t *testing.T) {
	cfg, _ := config.FromLookup(func(k string) (string, bool) {
		if k == "DATABASE_PATH" {
			return filepath.Join(t.TempDir(), "x.db"), true
		}
		if k == "API_TOKEN" {
			return "tok", true
		}
		return "", false
	})
	a, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.db.Close() })
	req := httptest.NewRequest(http.MethodPost, "/api/v1/market/sync", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rr := httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("sync without keys: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/market/status", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"provider_configured":false`) || !strings.Contains(rr.Body.String(), `"calendar_known":false`) {
		t.Fatalf("status without keys: %d %s", rr.Code, rr.Body)
	}
}
