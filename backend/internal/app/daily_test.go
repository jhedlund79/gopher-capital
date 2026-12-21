package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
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
	add := func(id, profile string, sessions int, symbols ...string) {
		x := backtest.Summary{ID: id, From: "2026-01-05", To: "2026-12-18", Symbols: symbols, Profile: profile,
			Metrics: backtest.Metrics{Sessions: sessions, StartingCapital: 100_000, NetPnL: -24_868}}
		b, err := json.Marshal(x)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Backtests().Save(ctx, storage.BacktestRecord{ID: id, CreatedAt: time.Now(), From: x.From, To: x.To, Symbols: symbols, Summary: b, Result: b}); err != nil {
			t.Fatal(err)
		}
	}
	add("one-stock", "", 251, "AXP")
	add("preset", "aggressive", 250, "SPY", "QQQ")
	if got, err := LongestIntraday(ctx, db.Backtests(), []string{"SPY", "QQQ"}, 9_900); got != nil || err != nil {
		t.Fatalf("nothing comparable yet: %+v %v", got, err)
	}
	add("current", "", 242, "QQQ", "SPY")
	add("short", "", 20, "SPY", "QQQ")
	got, err := LongestIntraday(ctx, db.Backtests(), []string{"SPY", "QQQ"}, 9_900)
	if err != nil || got == nil || got.RunID != "current" || got.Return != -0.24868 || got.DataCost < 113_000 || got.DataCost > 114_000 {
		t.Fatalf("%+v %v", got, err)
	}
}
