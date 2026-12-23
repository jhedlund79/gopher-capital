package backtest

import (
	"fmt"
	"math"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
)

// NoCostsWarning labels every run without trading costs (D-079).
const NoCostsWarning = "TEST WITHOUT TRADING COSTS: no spread, slippage, commission or fees. Nobody can trade like this, so the result only shows whether the strategy earns anything before costs."

// Edge is what an average trade earned, as a share of the money put into it.
type Edge struct {
	Trades int
	// MeanBps is the average result per trade in basis points of the
	// position's value at entry; StdErrBps is how uncertain that average is.
	MeanBps, StdErrBps float64
}

// EdgeOf measures the average trade after whatever costs the run had.
func EdgeOf(trades []broker.Trade) Edge {
	var n, sum, sq float64
	for _, t := range trades {
		value := t.EntryPrice * t.Qty.Float()
		if value <= 0 {
			continue
		}
		x := t.NetPnL.Dollars() / value * 1e4
		n, sum, sq = n+1, sum+x, sq+x*x
	}
	e := Edge{Trades: int(n)}
	if n == 0 {
		return e
	}
	e.MeanBps = sum / n
	if n > 1 {
		e.StdErrBps = math.Sqrt(math.Max(sq/n-e.MeanBps*e.MeanBps, 0) / (n - 1))
	}
	return e
}

// edgeMinTrades is the fewest trades worth judging an average by.
const edgeMinTrades = 30

// NoCostsVerdict says what a run without costs means. The rule was fixed
// before the first run on real prices (D-079): a strategy that loses or only
// breaks even without costs cannot be saved by cheaper trading, and a gain
// within two standard errors of zero may be luck.
func NoCostsVerdict(r Result) string {
	e := EdgeOf(r.Trades)
	switch {
	case e.Trades < edgeMinTrades:
		return fmt.Sprintf("Too few trades to judge (%d, at least %d needed).", e.Trades, edgeMinTrades)
	case r.Metrics.NetPnL <= 0 || e.MeanBps <= 0:
		return "No edge: the strategy does not make money even without costs."
	case e.MeanBps < 2*e.StdErrBps:
		return "Not proven: a gain without costs, but too small to tell from luck."
	default:
		return "An edge before costs: the gain is larger than luck would explain. It still has to be larger than the costs."
	}
}
