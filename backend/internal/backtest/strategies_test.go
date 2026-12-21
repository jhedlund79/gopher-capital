package backtest

import (
	"context"
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

func twoStrategyConfig(t *testing.T) Config {
	t.Helper()
	cfg := testConfig(t)
	p := strategy.DefaultORBParams()
	p.VolumeConfirm = false
	orb, err := strategy.NewORB(p)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Strategies = []strategy.Strategy{cfg.Strategy, orb}
	cfg.Strategy = nil
	cfg.Default = []string{strategy.MomentumID}
	return cfg
}

func TestRunSelectsStrategies(t *testing.T) {
	ctx := context.Background()
	src := newFakeSource("AAA", "BBB")
	cfg := twoStrategyConfig(t)
	base := Request{Symbols: []string{"AAA", "BBB"}, From: "2026-11-16", To: "2026-11-27"}

	orbOnly := base
	orbOnly.Strategies = []string{strategy.ORBID}
	o, err := Run(ctx, src, scratch, cfg, orbOnly)
	if err != nil {
		t.Fatal(err)
	}
	if o.StrategyID != strategy.ORBID || len(o.Strategies) != 1 {
		t.Fatalf("strategy %q %+v", o.StrategyID, o.Strategies)
	}
	if o.Metrics.Trades == 0 {
		t.Fatalf("ORB made no trades (signals %d, rejected %v)", o.Metrics.Signals, o.Metrics.RejectionReasons)
	}
	for _, tr := range o.Trades {
		if tr.Strategy != strategy.ORBID {
			t.Fatalf("trade attributed to %q", tr.Strategy)
		}
	}

	both := base
	both.Strategies = []string{strategy.ORBID, strategy.MomentumID} // order does not matter
	b, err := Run(ctx, src, scratch, cfg, both)
	if err != nil {
		t.Fatal(err)
	}
	if b.StrategyID != "momentum+orb" || len(b.Strategies) != 2 {
		t.Fatalf("strategy %q", b.StrategyID)
	}
	var sum money.Cents
	n := 0
	for _, g := range b.Metrics.ByStrategy {
		sum += g.NetPnL
		n += g.Trades
		if g.Key != strategy.ORBID && g.Key != strategy.MomentumID {
			t.Errorf("unexpected group %q", g.Key)
		}
	}
	if n != b.Metrics.Trades || sum != b.Metrics.NetPnL {
		t.Fatalf("per-strategy groups (%d trades, %d) do not add up to %d trades, %d", n, sum, b.Metrics.Trades, b.Metrics.NetPnL)
	}
	again, err := Run(ctx, src, scratch, cfg, both)
	if err != nil || again.Fingerprint != b.Fingerprint || again.Metrics.NetPnL != b.Metrics.NetPnL {
		t.Fatalf("combined run not deterministic: %v", err)
	}

	def, err := Run(ctx, src, scratch, cfg, base) // no selection: the default (enabled) set
	if err != nil || def.StrategyID != strategy.MomentumID {
		t.Fatalf("default selection %q %v", def.StrategyID, err)
	}

	bad := base
	bad.Strategies = []string{"nope"}
	if _, err := Run(ctx, src, scratch, cfg, bad); err == nil {
		t.Fatal("unknown strategy accepted")
	}
	dup := base
	dup.Strategies = []string{"orb", "orb"}
	if err := dup.Validate(); err == nil {
		t.Fatal("duplicate strategy accepted")
	}
}
