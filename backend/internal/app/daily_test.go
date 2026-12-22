package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// A longer run on one stock, or with a preset, is not the current strategy.
func TestLongestIntradayUsesTheConfiguredSymbols(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	evaluated, capital := 99, money.Cents(100_000)
	timeframe := market.Timeframe("5Min")
	var gate *backtest.AIGateStats
	limits := risk.DefaultLimits()
	used, costs := limits, map[string]any{"spread_bps_average": "SPY 10", "market_regime": "off", "slippage_bps": 10, "eod_exit_minutes": 10}
	add := func(id, profile, hash string, sessions int, symbols ...string) {
		x := backtest.Summary{ID: id, From: "2026-01-05", To: "2026-12-18", Symbols: symbols, Profile: profile, StrategyID: "momentum", ParamsHash: hash,
			Metrics: backtest.Metrics{Sessions: sessions, StartingCapital: capital, NetPnL: -24_868, AIGate: gate}}
		b, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		r := backtest.Result{Timeframe: timeframe, Limits: used, Assumptions: costs, Request: backtest.Request{Symbols: symbols}, Diagnostics: map[string]backtest.SymbolDiag{}}
		for _, s := range symbols {
			r.Diagnostics[s] = backtest.SymbolDiag{Scans: 100, Evaluated: evaluated}
		}
		full, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Backtests().Save(ctx, storage.BacktestRecord{ID: id, CreatedAt: time.Now(), From: x.From, To: x.To, Symbols: symbols, Summary: b, Result: full}); err != nil {
			t.Fatal(err)
		}
	}
	add("one-stock", "", "new", 251, "AXP")
	add("preset", "aggressive", "new", 250, "SPY", "QQQ")
	if got, err := LongestIntraday(ctx, db.Backtests(), []string{"SPY", "QQQ"}, "momentum", "new", &RunRules{Timeframe: "5Min", EODExit: 10, Limits: limits, Regime: "off", Costs: map[string]float64{"slippage_bps": 10}}, 100_000, 9_900); got != nil || err != nil {
		t.Fatalf("nothing comparable yet: %+v %v", got, err)
	}
	add("old settings", "", "old", 249, "SPY", "QQQ")
	add("current", "", "new", 242, "QQQ", "SPY")
	evaluated = 40
	gate = &backtest.AIGateStats{}
	add("with AI", "", "new", 250, "SPY", "QQQ")
	gate = nil
	timeframe = "15Min"
	add("other bars", "", "new", 251, "SPY", "QQQ")
	timeframe = "5Min"
	add("half without prices", "", "new", 260, "SPY", "QQQ")
	evaluated, capital = 99, 10_000_000
	add("other capital", "", "new", 260, "SPY", "QQQ")
	capital = 100_000
	used.MaxOpenPositions++
	add("other limits", "", "new", 255, "SPY", "QQQ")
	used, costs = limits, nil
	add("old costs", "", "new", 256, "SPY", "QQQ")
	costs = map[string]any{"spread_bps_average": "SPY 10", "market_regime": "off", "slippage_bps": 10, "eod_exit_minutes": 10}
	costs["market_regime"] = "on: SPY"
	add("other market filter", "", "new", 257, "SPY", "QQQ")
	costs["market_regime"], costs["slippage_bps"] = "off", 5
	add("cheaper", "", "new", 258, "SPY", "QQQ")
	costs["slippage_bps"] = 10
	used.RisingStopStartR = 0 // off, so it says nothing
	add("short", "", "new", 20, "SPY", "QQQ")
	if got, err := LongestIntraday(ctx, db.Backtests(), []string{"SPY", "QQQ"}, "", "", nil, 100_000, 9_900); err != nil || got == nil || got.RunID != "current" {
		t.Fatalf("settings of the newest run: %+v %v", got, err)
	}
	got, err := LongestIntraday(ctx, db.Backtests(), []string{"SPY", "QQQ"}, "momentum", "new", &RunRules{Timeframe: "5Min", EODExit: 10, Limits: limits, Regime: "off", Costs: map[string]float64{"slippage_bps": 10}}, 100_000, 9_900)
	if err != nil || got == nil || got.RunID != "current" || got.Return != -0.24868 || got.DataCost < 113_000 || got.DataCost > 114_000 {
		t.Fatalf("%+v %v", got, err)
	}
}
