package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/screener"
)

func TestScreenerSchedule(t *testing.T) {
	ny := market.Exchange
	open := time.Date(2026, 12, 21, 9, 30, 0, 0, ny)
	cal := market.NewCalendar([]market.Session{{Date: "2026-12-21", Open: open.UTC(), Close: open.Add(390 * time.Minute).UTC()},
		{Date: "2026-12-22", Open: open.AddDate(0, 0, 1).UTC(), Close: open.AddDate(0, 0, 1).Add(390 * time.Minute).UTC()}}, "2026-12-19", "2026-12-23")
	at := func(h, m int) time.Time { return time.Date(2026, 12, 21, h, m, 0, 0, ny) }
	pre := &screener.Result{Date: "2026-12-21", RanAt: at(9, 20)}
	opened := &screener.Result{Date: "2026-12-21", RanAt: at(9, 51)}
	old := &screener.Result{Date: "2026-12-18", RanAt: at(9, 51).AddDate(0, 0, -3)}
	for _, c := range []struct {
		now  time.Time
		last *screener.Result
		want string
	}{
		{at(8, 0), nil, ""}, {at(9, 19), old, ""}, {at(9, 20), old, "premarket"}, {at(9, 25), pre, ""},
		{at(9, 50), pre, "open"}, {at(11, 0), nil, "open"}, {at(11, 0), opened, ""}, {at(16, 5), old, ""},
		{time.Date(2026, 12, 20, 9, 25, 0, 0, ny), nil, ""}, // Sunday
	} {
		if got := screenerDue(cal, c.now, c.last); got != c.want {
			t.Errorf("due at %s = %q, want %q", c.now.Format("Mon 15:04"), got, c.want)
		}
	}
	if got := nextScreenerRun(cal, at(8, 0), nil); got != "today 09:20 ET" {
		t.Errorf("next = %q", got)
	}
	if got := nextScreenerRun(cal, at(9, 25), pre); got != "today 09:50 ET" {
		t.Errorf("next = %q", got)
	}
	if got := nextScreenerRun(cal, at(12, 0), opened); !strings.Contains(got, "Dec 22 09:20") {
		t.Errorf("next = %q", got)
	}
}

func TestScreenerEndpoints(t *testing.T) {
	srv, seen := fakeAlpacaServer(t)
	env := map[string]string{
		"DATABASE_PATH": filepath.Join(t.TempDir(), "app.db"), "API_TOKEN": "tok",
		"ALPACA_API_KEY": "key", "ALPACA_SECRET_KEY": "secret", "ALPACA_DATA_URL": srv.URL, "ALPACA_TRADING_URL": srv.URL,
		"MARKET_SYMBOLS": "AAPL,SPY", "MARKET_SYNC_ENABLED": "false",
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
	do := func(method, path, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		rr := httptest.NewRecorder()
		a.server.Handler.ServeHTTP(rr, req)
		var out map[string]any
		json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}

	code, v := do("GET", "/api/v1/screener", "")
	if code != 200 || v["available"] != true || v["last"] != nil {
		t.Fatalf("view = %d %v", code, v)
	}
	if code, _ := do("POST", "/api/v1/screener/run", ""); code != 200 {
		t.Fatalf("run = %d", code)
	}
	// AAPL is pinned (skipped), PENNY is under $5.
	if got := a.symbols(); !slices.Equal(got, []string{"AAPL", "SPY", "NVDA", "PLTR"}) {
		t.Errorf("universe = %v", got)
	}
	_, v = do("GET", "/api/v1/screener", "")
	last := v["last"].(map[string]any)
	if last["phase"] != "manual" || len(last["picks"].([]any)) != 2 || len(last["rejected"].([]any)) != 1 {
		t.Errorf("last = %v", last)
	}
	u := v["universe"].(map[string]any)
	if len(u["picks"].([]any)) != 2 || len(u["effective"].([]any)) != 4 {
		t.Errorf("universe view = %v", u)
	}
	if _, act := do("GET", "/api/v1/activity?category=screener", ""); len(act["items"].([]any)) != 1 ||
		!strings.Contains(act["items"].([]any)[0].(map[string]any)["summary"].(string), "watching NVDA, PLTR") {
		t.Errorf("activity = %v", act)
	}
	for _, s := range *seen {
		if !strings.HasPrefix(s, "GET ") {
			t.Errorf("non-GET %s", s)
		}
	}

	// The result survives a restart.
	a2, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a2.db.Close() })
	if got := a2.symbols(); len(got) != 4 {
		t.Errorf("after restart = %v", got)
	}

	// Turning the screener off drops the picks and refuses manual runs.
	if code, _ := do("PUT", "/api/v1/settings", `{"screener":{"enabled":false,"max_picks":10,"min_price":5,"max_price":0,"max_change_pct":40,"sources":["most_active"],"exclude":[]}}`); code != 200 {
		t.Fatalf("disable = %d", code)
	}
	if got := a.symbols(); len(got) != 2 {
		t.Errorf("disabled universe = %v", got)
	}
	if code, _ := do("POST", "/api/v1/screener/run", ""); code != http.StatusConflict {
		t.Errorf("run while off = %d", code)
	}
	if code, _ := do("PUT", "/api/v1/settings", `{"screener":{"enabled":true,"max_picks":59,"sources":["gainers"]}}`); code != http.StatusUnprocessableEntity {
		t.Errorf("bad screener settings accepted: %d", code)
	}
}

func TestHasHistory(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	daily := func(skipFrom, skipTo int) []market.Bar {
		var out []market.Bar
		for d := 30; d >= 1; d-- {
			at := now.AddDate(0, 0, -d)
			if wd := at.Weekday(); wd == time.Saturday || wd == time.Sunday || d <= skipFrom && d >= skipTo {
				continue
			}
			out = append(out, market.Bar{Start: at})
		}
		return out
	}
	if !hasHistory(daily(0, 1), now) {
		t.Error("full history refetched")
	}
	if hasHistory(daily(24, 5), now) {
		t.Error("a symbol that was away for weeks has a hole")
	}
	if hasHistory(daily(10, 1), now) || hasHistory(daily(30, 20), now) || hasHistory(nil, now) {
		t.Error("missing recent or old bars not noticed")
	}
}
