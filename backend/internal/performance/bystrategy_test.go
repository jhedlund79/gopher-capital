package performance

import (
	"testing"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
)

func TestComputeGroupsByStrategy(t *testing.T) {
	trades := []broker.Trade{
		{Symbol: "AAPL", Strategy: "momentum", NetPnL: 300, OpenedAt: at("2026-12-01T15:00:00Z"), ClosedAt: at("2026-12-01T15:30:00Z")},
		{Symbol: "MSFT", Strategy: "orb", NetPnL: -100, OpenedAt: at("2026-12-01T15:00:00Z"), ClosedAt: at("2026-12-01T16:10:00Z")},
		{Symbol: "AAPL", Strategy: "orb", NetPnL: 500, OpenedAt: at("2026-12-02T15:00:00Z"), ClosedAt: at("2026-12-02T15:20:00Z")},
		{Symbol: "AMD", NetPnL: -50, OpenedAt: at("2026-12-02T15:00:00Z"), ClosedAt: at("2026-12-02T15:20:00Z")},
	}
	st := Compute(Input{StartingCapital: 100000, Trades: trades, Now: at("2026-12-03T00:00:00Z")})
	want := []Group{
		{Key: "orb", Trades: 2, Wins: 1, NetPnL: 400, WinRate: 0.5},
		{Key: "momentum", Trades: 1, Wins: 1, NetPnL: 300, WinRate: 1},
		{Key: UnknownStrategy, Trades: 1, Wins: 0, NetPnL: -50, WinRate: 0},
	}
	if len(st.ByStrategy) != len(want) {
		t.Fatalf("%+v", st.ByStrategy)
	}
	for i := range want {
		if st.ByStrategy[i] != want[i] {
			t.Errorf("group %d = %+v, want %+v", i, st.ByStrategy[i], want[i])
		}
	}
	if g := ByStrategy(trades); len(g) != 3 || g[0] != want[0] {
		t.Errorf("ByStrategy %+v", g)
	}
	if g := Compute(Input{StartingCapital: 1}).ByStrategy; g == nil || len(g) != 0 {
		t.Errorf("empty input should give an empty, non-nil list: %#v", g)
	}
}
