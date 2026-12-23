package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/autopilot"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
	"github.com/jhedlund79/gopher-capital/backend/internal/tuner"
)

func newAutopilotApp(t *testing.T, days int) *App {
	t.Helper()
	ctx := context.Background()
	env := map[string]string{"DATABASE_PATH": filepath.Join(t.TempDir(), "ap.db"), "API_TOKEN": "tok", "MARKET_SYMBOLS": "SPY"}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.btCancel(); a.backtests.Wait(); a.db.Close() })
	ms := a.db.Market()
	first := time.Date(2026, 9, 1, 13, 30, 0, 0, time.UTC)
	var sessions []market.Session
	var bars []market.Bar
	for d := 0; d < days; d++ {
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
	if err := ms.ReplaceSessions(ctx, "2026-08-01", "2026-12-31", sessions, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := ms.EnsureSymbol(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if err := ms.SaveBars(ctx, bars, time.Now()); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAutopilotCoverage(t *testing.T) {
	a := newAutopilotApp(t, 42)
	syms, sessions, err := autopilotHistory{a}.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 1 || syms[0] != "SPY" || len(sessions) != 30 || sessions[0] != "2026-09-01" {
		t.Fatalf("syms %v sessions %d %v", syms, len(sessions), sessions)
	}
	h := autopilotHistory{a}.Snapshot(context.Background())
	if _, ok := h.Strategies[strategy.MomentumID]; !ok {
		t.Fatalf("snapshot %+v", h)
	}
	live, err := autopilotLive{a}.Since(context.Background(), strategy.MomentumID, time.Now().Add(-time.Hour))
	if err != nil || live != (autopilot.Live{}) {
		t.Fatalf("live %+v %v", live, err)
	}
}

func TestAutopilotAPIEndToEnd(t *testing.T) {
	a := newAutopilotApp(t, 42)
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
	code, st := do(http.MethodGet, "/api/v1/autopilot", "", "")
	if code != 200 || st["settings"].(map[string]any)["enabled"] != true {
		t.Fatalf("status %d %v", code, st)
	}
	if code, _ := do(http.MethodPost, "/api/v1/autopilot/run", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("run without token: %d", code)
	}
	if code, _ := do(http.MethodPut, "/api/v1/autopilot/settings", "tok", `{"max_step_pct": 90}`); code != http.StatusBadRequest {
		t.Fatalf("bad settings: %d", code)
	}
	if code, _ := do(http.MethodPut, "/api/v1/autopilot/settings", "tok", `{"daily_loss_limit_cents": 1}`); code != http.StatusBadRequest {
		t.Fatalf("risk keys must be refused: %d", code)
	}
	code, saved := do(http.MethodPut, "/api/v1/autopilot/settings", "tok", `{"paused": true, "nightly_candidates": 2, "use_ai": false}`)
	if code != 200 || saved["paused"] != true || saved["paused_reason"] != "paused from the dashboard" {
		t.Fatalf("pause: %d %v", code, saved)
	}
	if code, _ := do(http.MethodPost, "/api/v1/autopilot/revert/99", "tok", ""); code != http.StatusNotFound {
		t.Fatalf("revert unknown: %d", code)
	}
	code, started := do(http.MethodPost, "/api/v1/autopilot/run", "tok", "")
	if code != http.StatusAccepted || started["run_id"] == "" {
		t.Fatalf("run: %d %v", code, started)
	}
	deadline := time.Now().Add(90 * time.Second)
	var res map[string]any
	for {
		_, res = do(http.MethodGet, "/api/v1/autopilot/candidates", "", "")
		if res["running"] == false && res["run"] != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("autopilot run did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	run := res["run"].(map[string]any)
	if run["status"] != "done" || run["split"] == nil {
		t.Fatalf("run %v", run)
	}
	// Flat bars never trade, so nothing passes and the params are unchanged.
	if p := a.strats.Current().Params().(strategy.MomentumParams); p != strategy.DefaultMomentumParams() {
		t.Fatalf("params changed: %+v", p)
	}
	cands := run["candidates"].([]any)
	if len(cands) == 0 {
		t.Fatal("no candidates")
	}
	_, hist := do(http.MethodGet, "/api/v1/autopilot/history", "", "")
	if ch := hist["changes"].([]any); len(ch) != 1 || ch[0].(map[string]any)["action"] != "reject" {
		t.Fatalf("history %v", hist)
	}
	acts, err := a.db.Insights().Activity(context.Background(), storage.ActivityFilter{Categories: []string{"autopilot"}})
	if err != nil || len(acts) < 2 {
		t.Fatalf("activity %v %v", acts, err)
	}
}

func TestParamsEvaluatorApplyRestore(t *testing.T) {
	a := newAutopilotApp(t, 10)
	ctx := context.Background()
	ev := &autopilot.ParamsEvaluator{Strategies: a.strats}
	cur := tuner.FieldMap(a.strats.Current().Params())
	c := candidates.Candidate{ID: "c1", Kind: candidates.KindParams, StrategyID: strategy.MomentumID, Params: tuner.Merge(cur, map[string]any{"rsi_min": 52.0})}
	if err := ev.Check(ctx, c, 0.25); err == nil || !strings.Contains(err.Error(), "retired") {
		t.Fatalf("a retired strategy is still tuned: %v", err)
	}
	if err := ev.Check(ctx, candidates.Candidate{Kind: candidates.KindParams, StrategyID: strategy.ORBID, Params: map[string]any{"target_r": 2.2}}, 0.25); err == nil {
		t.Fatal("disabled strategy accepted")
	}
	before, after, err := ev.Apply(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if p := a.strats.Current().Params().(strategy.MomentumParams); p.RSIMin != 52 {
		t.Fatalf("not applied: %+v", p)
	}
	if err := ev.Restore(ctx, c, before, after); err != nil {
		t.Fatal(err)
	}
	if p := a.strats.Current().Params().(strategy.MomentumParams); p.RSIMin != 50 {
		t.Fatalf("not restored: %+v", p)
	}
	before, after, _ = ev.Apply(ctx, c)
	if _, err := a.strats.UpdateParams(ctx, strategy.MomentumID, map[string]json.RawMessage{"rsi_min": json.RawMessage("51")}); err != nil {
		t.Fatal(err)
	}
	if err := ev.Restore(ctx, c, before, after); !errors.Is(err, autopilot.ErrSuperseded) {
		t.Fatalf("got %v", err)
	}
	// Risk limits are untouched by any of this.
	if a.engine.Limits() != a.cfg.RiskLimits() {
		t.Fatal("risk limits changed")
	}
}
