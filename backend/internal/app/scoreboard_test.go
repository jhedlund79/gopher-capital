package app

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/scoreboard"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

func TestScoreboardEndpoint(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "s.db")
	db, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	body := func(v any) []byte {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	d0 := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	week := func(i int) string { return d0.AddDate(0, 0, 7*i).Format(time.DateOnly) }

	bench := 0.1
	b := daily.Backtest{From: week(0), To: week(60), Capital: 100_000, Benchmark: "SPY",
		Intraday: &daily.Intraday{RunID: "bt", From: week(5), To: week(45), Capital: 100_000, NetPnL: -20_000, DataCost: 90_000, Benchmark: &bench}}
	rule := daily.RuleResult{Rule: daily.Rules[0]}
	var equity []map[string]any
	for i := range 61 {
		b.BenchCurve = append(b.BenchCurve, daily.CurvePoint{Date: week(i), Value: money.Cents(100_000 + 200*i)})
		rule.Curve = append(rule.Curve, daily.CurvePoint{Date: week(i), Value: money.Cents(100_000 + 100*i + 900*(i%2))})
		if i >= 5 && i <= 45 {
			equity = append(equity, map[string]any{"time": week(i) + "T21:00:00Z", "equity_cents": 100_000 - 500*(i-5) - 300*(i%2)})
		}
	}
	b.Rules = []daily.RuleResult{rule}
	must(db.Daily().SaveDaily(ctx, "backtest", body(b), now))
	must(db.Backtests().Save(ctx, storage.BacktestRecord{ID: "bt", CreatedAt: now, Summary: []byte(`{}`), Result: body(map[string]any{"equity": equity})}))
	lt := longterm.BacktestResult{From: week(0), Benchmark: "SPY"}
	for i := range 61 {
		lt.Curve = append(lt.Curve, longterm.CurvePoint{Date: week(i), Strategy: 9990 + 100*float64(i) + 20*float64(i%2), Benchmark: 10_000 + 10*float64(i)})
	}
	must(db.Longterm().SaveLongterm(ctx, "backtest", body(lt), now))
	must(db.Invest().SavePortfolio(ctx, 7, []byte(`{"name":"ARKK","capital_cents":100000,"finished":true,"ends":"2026-01-21","points":[{"date":"2025-12-22","value_cents":101000,"benchmark_cents":100500}]}`), now))
	db.Close()

	a := newTestApp(t, map[string]string{"DATABASE_PATH": path})
	for range 2 { // the second time from the cached curve
		rr := httptest.NewRecorder()
		a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/scoreboard", nil))
		var got scoreboard.Board
		if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil || rr.Code != 200 {
			t.Fatalf("%d %s", rr.Code, rr.Body)
		}
		if len(got.Runs.Rows) != 1 || len(got.Tests.Rows) != 3 {
			t.Fatalf("%+v", got)
		}
		if r := got.Runs.Rows[0]; r.Verdict != scoreboard.Early || r.Status != "finished" || r.Ends != "" || math.Abs(*r.Lead-0.005) > 1e-9 {
			t.Errorf("portfolio %+v", r)
		}
		// The totals are those of the saved backtest, whatever the weeks say.
		r := got.Tests.Rows[0]
		if math.Abs(r.Return+1.1) > 1e-9 || math.Abs(*r.BeforeData+0.2) > 1e-9 || math.Abs(*r.Benchmark-0.1) > 1e-9 || r.Returns != 41 || !r.LuckBeforeData || r.Verdict != scoreboard.Behind {
			t.Errorf("current strategy %+v", r)
		}
		if r := got.Tests.Rows[1]; !r.PerYear || r.Returns != 61 || r.Luck == nil {
			t.Errorf("daily rule %+v", r)
		}
		if r := got.Tests.Rows[2]; r.Verdict != scoreboard.Flattered || r.Note == "" {
			t.Errorf("long-term %+v", r)
		}
	}
}
