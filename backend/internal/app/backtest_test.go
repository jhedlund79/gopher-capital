package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

func TestBacktestAPI(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"DATABASE_PATH": filepath.Join(t.TempDir(), "b.db"), "API_TOKEN": "tok"}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.btCancel(); a.backtests.Wait(); a.db.Close() })

	// Seed three weeks of calendar and flat 5-minute bars for one symbol.
	ms := a.db.Market()
	first := time.Date(2026, 11, 2, 14, 30, 0, 0, time.UTC)
	var sessions []market.Session
	var bars []market.Bar
	for d := 0; d < 21; d++ {
		day := first.AddDate(0, 0, d)
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		sessions = append(sessions, market.Session{Date: day.Format(time.DateOnly), Open: day, Close: day.Add(390 * time.Minute)})
		for k := 0; k < 78; k++ {
			p := 50 + float64(k%5)*0.01
			bars = append(bars, market.Bar{Symbol: "SPY", Timeframe: "5Min", Start: day.Add(time.Duration(k) * 5 * time.Minute),
				Open: p, High: p + 0.02, Low: p - 0.02, Close: p, Volume: 1000, TradeCount: 10, VWAP: p, Feed: market.FeedIEX})
		}
	}
	if err := ms.ReplaceSessions(ctx, "2026-10-01", "2026-11-30", sessions, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := ms.EnsureSymbol(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if err := ms.SaveBars(ctx, bars, time.Now()); err != nil {
		t.Fatal(err)
	}

	do := func(method, path, token, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rr := httptest.NewRecorder()
		a.server.Handler.ServeHTTP(rr, r)
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}
	req := `{"name":"flat","symbols":["spy"],"from":"2026-11-09","to":"2026-11-20"}`
	if code, _ := do(http.MethodPost, "/api/v1/backtests", "", req); code != http.StatusUnauthorized {
		t.Fatalf("start without token: %d", code)
	}
	if code, _ := do(http.MethodPost, "/api/v1/backtests", "tok", `{"symbols":["SPY"],"from":"2026-11-20","to":"2026-11-09"}`); code != http.StatusBadRequest {
		t.Fatalf("bad range: %d", code)
	}
	if code, _ := do(http.MethodPost, "/api/v1/backtests", "tok", `{"symbols":["SPY"],"from":"2026-11-09","to":"2026-11-20","fetch":true}`); code != http.StatusBadRequest {
		t.Fatalf("fetch without keys: %d", code)
	}
	code, job := do(http.MethodPost, "/api/v1/backtests", "tok", req)
	if code != http.StatusAccepted {
		t.Fatalf("start: %d %v", code, job)
	}
	id, _ := job["id"].(string)
	deadline := time.Now().Add(60 * time.Second)
	for {
		cur := a.backtests.Current()
		if cur.Status == "done" {
			break
		}
		if cur.Status == "failed" {
			t.Fatalf("backtest failed: %s", cur.Error)
		}
		if time.Now().After(deadline) {
			t.Fatal("backtest did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	code, list := do(http.MethodGet, "/api/v1/backtests", "", "")
	runs, _ := list["runs"].([]any)
	if code != 200 || len(runs) != 1 {
		t.Fatalf("list: %d %v", code, list)
	}
	code, res := do(http.MethodGet, "/api/v1/backtests/"+id, "", "")
	m, _ := res["metrics"].(map[string]any)
	if code != 200 || res["id"] != id || m["sessions"] != float64(10) || m["starting_capital_cents"] != float64(100000) {
		t.Fatalf("get: %d %v", code, res)
	}
	// The test without costs runs twice and leaves nothing behind.
	with, without, err := a.BacktestNoCosts(ctx, backtest.Request{Symbols: []string{"SPY"}, From: "2026-11-09", To: "2026-11-20"}, false)
	if err != nil || with.Assumptions["no_costs"] != nil || without.Assumptions["no_costs"] != true || with.Metrics.Sessions != 10 || without.Metrics.Sessions != 10 {
		t.Fatalf("without costs: %v %v %v", err, with.Assumptions, without.Assumptions)
	}
	if raw, err := a.backtests.List(ctx, 10); err != nil || len(raw) != 1 {
		t.Fatalf("a test without costs was saved: %d runs, %v", len(raw), err)
	}
	if code, _ := do(http.MethodGet, "/api/v1/backtests/bt_nope", "", ""); code != http.StatusNotFound {
		t.Fatalf("unknown run: %d", code)
	}
}
