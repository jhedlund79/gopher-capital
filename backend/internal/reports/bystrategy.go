package reports

import (
	"sort"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/performance"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// StrategyResult is one strategy's signals and closed-trade results over a
// session.
type StrategyResult struct {
	Strategy     string      `json:"strategy"`
	EntrySignals int         `json:"entry_signals"`
	ExitSignals  int         `json:"exit_signals"`
	Executed     int         `json:"executed"`
	Trades       int         `json:"trades"`
	Wins         int         `json:"wins"`
	WinRate      float64     `json:"win_rate"`
	NetPnL       money.Cents `json:"net_pnl_cents"`
}

// strategyResults joins per-strategy signal counts with the per-strategy
// trade groups from performance.Compute. Best net P&L first.
func strategyResults(sigs []strategy.Signal, groups []performance.Group) []StrategyResult {
	by := map[string]*StrategyResult{}
	get := func(id string) *StrategyResult {
		r := by[id]
		if r == nil {
			r = &StrategyResult{Strategy: id}
			by[id] = r
		}
		return r
	}
	for _, sg := range sigs {
		r := get(sg.StrategyID)
		if sg.Action == strategy.ActionEnterLong {
			r.EntrySignals++
		} else {
			r.ExitSignals++
		}
		if sg.Status == "executed" || sg.Status == "accepted" {
			r.Executed++
		}
	}
	for _, g := range groups {
		r := get(g.Key)
		r.Trades, r.Wins, r.WinRate, r.NetPnL = g.Trades, g.Wins, g.WinRate, g.NetPnL
	}
	out := make([]StrategyResult, 0, len(by))
	for _, r := range by {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].NetPnL != out[j].NetPnL {
			return out[i].NetPnL > out[j].NetPnL
		}
		return out[i].Strategy < out[j].Strategy
	})
	return out
}
