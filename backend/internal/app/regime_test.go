package app

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

func TestMarketContextEndpoints(t *testing.T) {
	a := newTestApp(t, nil)
	code, body, raw := call(t, a, "GET", "/api/v1/market-context", "", "")
	if code != 200 {
		t.Fatalf("get: %d %s", code, raw)
	}
	rg := body["regime"].(map[string]any)
	if rg["level"] != "unknown" || rg["enabled"] != true || body["news_available"] != false {
		t.Fatalf("defaults: %s", raw)
	}

	upd := `{"regime":{"enabled":true,"symbols":["spy","QQQ"],"fast_ema":20,"slow_ema":50,"risk_off_drawdown_pct":2,"caution_drawdown_pct":1,"risk_off_action":"shrink","risk_off_size_pct":40,"neutral_size_pct":80},
		"news":{"enabled":true,"skip_earnings_day":false,"refresh_minutes":30,"lookback_hours":48,"major_news_count":6,"ai_headlines":3}}`
	if code, _, _ := call(t, a, "PUT", "/api/v1/market-context/settings", "", upd); code != http.StatusUnauthorized {
		t.Fatalf("PUT without token: %d", code)
	}
	if code, _, raw := call(t, a, "PUT", "/api/v1/market-context/settings", "tok", `{"regime":{"enabled":true,"symbols":["AAPL"]}}`); code != 400 {
		t.Fatalf("invalid accepted: %d %s", code, raw)
	}
	if code, _, raw := call(t, a, "PUT", "/api/v1/market-context/settings", "tok", `{"bogus":1}`); code != 400 {
		t.Fatalf("unknown field accepted: %d %s", code, raw)
	}
	code, body, raw = call(t, a, "PUT", "/api/v1/market-context/settings", "tok", upd)
	if code != 200 {
		t.Fatalf("put: %d %s", code, raw)
	}
	rc := body["regime_config"].(map[string]any)
	if rc["risk_off_action"] != "shrink" || len(rc["symbols"].([]any)) != 2 || body["news_config"].(map[string]any)["lookback_hours"] != float64(48) {
		t.Fatalf("not applied: %s", raw)
	}
	// Survives a restart.
	a2, err := New(context.Background(), a.cfg, a.log)
	if err != nil {
		t.Fatal(err)
	}
	defer a2.db.Close()
	if c := a2.mctx.RegimeConfig(); c.RiskOffSizePct != 40 || c.Symbols[1] != "QQQ" || a2.mctx.NewsConfig().SkipEarningsDay {
		t.Fatalf("not persisted: %+v", c)
	}
	if bt := a2.backtestConfig(); bt.Regime == nil || bt.Regime.RiskOffAction != "shrink" {
		t.Fatalf("backtests should use the regime settings: %+v", bt.Regime)
	}

	if code, body, raw := call(t, a, "GET", "/api/v1/news?symbols=AAPL,MSFT", "", ""); code != 200 || len(body["symbols"].([]any)) != 2 {
		t.Fatalf("news: %d %s", code, raw)
	}
	if code, _, _ := call(t, a, "GET", "/api/v1/news?symbols=bad$", "", ""); code != 400 {
		t.Fatalf("bad symbol: %d", code)
	}
	if code, body, raw := call(t, a, "GET", "/api/v1/news/AAPL", "", ""); code != 200 || body["symbol"] != "AAPL" {
		t.Fatalf("symbol news: %d %s", code, raw)
	}
	if code, _, _ := call(t, a, "POST", "/api/v1/news/refresh", "tok", ""); code != http.StatusConflict {
		t.Fatalf("refresh without Alpaca: %d", code)
	}
}

// The regime gate reaches the simulation engine: stored SPY daily bars in a
// downtrend block new entries with a market_regime reason.
func TestRegimeBlocksEntriesInApp(t *testing.T) {
	a := newTestApp(t, nil)
	ctx := context.Background()
	var bars []market.Bar
	start := time.Now().UTC().AddDate(0, 0, -100).Truncate(24 * time.Hour).Add(5 * time.Hour)
	for i := range 95 {
		c := 600 - float64(i)
		bars = append(bars, market.Bar{Symbol: "SPY", Timeframe: "1Day", Start: start.AddDate(0, 0, i), Open: c, High: c + 1, Low: c - 1, Close: c, Volume: 1000, Feed: a.market.Feed()})
	}
	if err := a.db.Market().EnsureSymbol(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Market().SaveBars(ctx, bars, time.Now()); err != nil {
		t.Fatal(err)
	}
	r := a.mctx.Regime(ctx)
	if r.Level != "risk_off" || !r.Blocks {
		t.Fatalf("regime: %+v", r)
	}
	gates := a.mctx.entryGates(ctx, "AAPL", time.Now())
	if len(gates) == 0 || gates[0].Name != "market_regime" || gates[0].Passed || !gates[0].Blocking {
		t.Fatalf("gates: %+v", gates)
	}
}
