package storage

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

func TestShadowStoreKeepsShadowVerdictsApart(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	mgr, _ := strategy.NewManager(ctx, db.Strategies())
	db.Market().EnsureSymbol(ctx, "AAPL")
	bar := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	ev := strategy.Evaluation{Symbol: "AAPL", BarStart: bar, Price: 250, Action: strategy.ActionEnterLong,
		Score: 0.7, Stop: 249, Target: 252, Indicators: map[string]float64{"rsi": 60}, Entry: []strategy.Check{{Name: "trend", Passed: true}}}
	sig, _ := strategy.NewSignal(mgr.Current(), ev, "5Min", "iex", bar)
	if _, err := db.Strategies().SaveSignal(ctx, sig); err != nil {
		t.Fatal(err)
	}
	now := bar.Add(time.Minute)
	rec := &ai.Recommendation{Symbol: "AAPL", Action: "BUY", Confidence: 0.7, Reasoning: "r", RiskFlags: []string{"x"}}
	if _, err := db.AI().SaveAnalysis(ctx, ai.Analysis{SignalUID: sig.UID, Symbol: "AAPL", Provider: "ollama", Model: "big",
		PromptVersion: "v", Valid: true, Recommendation: rec, LatencyMs: 900, CreatedAt: now}, "u", "{}"); err != nil {
		t.Fatal(err)
	}
	sh := db.Shadow()
	if _, err := sh.SaveAnalysis(ctx, ai.Analysis{Symbol: "AAPL", Model: "m"}, "", ""); err == nil {
		t.Fatal("shadow verdict without signal accepted")
	}
	for i, a := range []ai.Analysis{
		{SignalUID: sig.UID, Symbol: "AAPL", Provider: "ollama", Model: "small", PromptVersion: "v", Valid: true, Recommendation: rec, LatencyMs: 200, CreatedAt: now.Add(time.Second)},
		{SignalUID: sig.UID, Symbol: "AAPL", Provider: "ollama", Model: "tiny", PromptVersion: "v", Error: "bad json", LatencyMs: 50, CreatedAt: now.Add(2 * time.Second)},
	} {
		if id, err := sh.SaveAnalysis(ctx, a, "", ""); err != nil || id != int64(i+1) {
			t.Fatalf("save %d: %v %v", i, id, err)
		}
	}
	// The decision path's store never sees shadow verdicts.
	if a, ok, err := db.AI().AnalysisForSignal(ctx, sig.UID); err != nil || !ok || a.Model != "big" {
		t.Fatalf("primary analysis %+v %v %v", a, ok, err)
	}
	if a, ok, _ := sh.AnalysisForSignal(ctx, sig.UID); !ok || a.Model != "tiny" || a.Valid {
		t.Fatalf("latest shadow %+v", a)
	}
	list, err := sh.ListAnalyses(ctx, "", 10)
	if err != nil || len(list) != 2 || list[1].Recommendation.RiskFlags[0] != "x" {
		t.Fatalf("list %+v %v", list, err)
	}
	stats, err := sh.ModelStats(ctx)
	if err != nil || len(stats) != 2 || stats[0].Model != "small" || stats[0].Buys != 1 || stats[1].ValidRate != 0 {
		t.Fatalf("stats %+v %v", stats, err)
	}
	vs, err := sh.LeaderboardVerdicts(ctx, bar, 100)
	if err != nil || len(vs) != 3 || vs[0].Shadow || vs[0].Model != "big" || !vs[1].Shadow || vs[1].Action != "BUY" || vs[2].Valid {
		t.Fatalf("verdicts %+v %v", vs, err)
	}
	infos, err := sh.LeaderboardSignals(ctx, []string{sig.UID, "missing"})
	if err != nil || len(infos) != 1 || infos[sig.UID].Stop != 249 || infos[sig.UID].Timeframe != "5Min" || !infos[sig.UID].BarStart.Equal(bar) {
		t.Fatalf("signals %+v %v", infos, err)
	}
	if outs, err := sh.LeaderboardTrades(ctx, bar); err != nil || len(outs) != 0 {
		t.Fatalf("trades %+v %v", outs, err)
	}
	// A trade closed in two parts: 2 shares bought at $250, net -$3 + $1.
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ts := fmtNanos(now)
	for _, q := range []string{
		`PRAGMA foreign_keys = OFF`,
		`INSERT INTO orders (id, client_order_id, account_id, symbol, side, type, qty, status, intent, signal_uid, created_at, updated_at)
		 VALUES ('o1', 'c1', 'a', 'AAPL', 'buy', 'market', 2000000, 'filled', 'entry', '` + sig.UID + `', '` + ts + `', '` + ts + `')`,
		`INSERT INTO trades (account_id, symbol, qty, entry_order_id, exit_order_id, entry_price, exit_price, gross_pnl_cents, fees_cents,
		 net_pnl_cents, opened_at, closed_at) VALUES ('a', 'AAPL', 1000000, 'o1', 'o2', 250, 247, -300, 0, -300, '` + ts + `', '` + ts + `'),
		 ('a', 'AAPL', 1000000, 'o1', 'o3', 250, 251, 100, 0, 100, '` + ts + `', '` + ts + `')`,
		`PRAGMA foreign_keys = ON`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	outs, err := sh.LeaderboardTrades(ctx, bar)
	if o := outs[sig.UID]; err != nil || !o.Known || o.Win || o.ReturnPct != -0.4 || o.Source != "trade" {
		t.Fatalf("trade outcome %+v %v", outs, err)
	}
}
