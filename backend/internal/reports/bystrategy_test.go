package reports

import (
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/performance"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

func TestStrategyResults(t *testing.T) {
	sigs := []strategy.Signal{
		{StrategyID: "momentum", Action: strategy.ActionEnterLong, Status: "executed"},
		{StrategyID: "momentum", Action: strategy.ActionExitLong, Status: "ignored"},
		{StrategyID: "orb", Action: strategy.ActionEnterLong, Status: "rejected"},
		{StrategyID: "orb", Action: strategy.ActionEnterLong, Status: "executed"},
	}
	groups := []performance.Group{{Key: "orb", Trades: 1, Wins: 1, NetPnL: 250, WinRate: 1}, {Key: "momentum", Trades: 1, NetPnL: -80}}
	got := strategyResults(sigs, groups)
	if len(got) != 2 || got[0].Strategy != "orb" || got[1].Strategy != "momentum" {
		t.Fatalf("%+v", got)
	}
	if o := got[0]; o.EntrySignals != 2 || o.Executed != 1 || o.Trades != 1 || o.NetPnL != 250 || o.WinRate != 1 {
		t.Errorf("orb %+v", o)
	}
	if m := got[1]; m.EntrySignals != 1 || m.ExitSignals != 1 || m.NetPnL != -80 {
		t.Errorf("momentum %+v", m)
	}
}
