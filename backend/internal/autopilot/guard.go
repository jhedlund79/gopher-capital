package autopilot

import (
	"fmt"
	"math"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// Screen is the in-sample filter: a candidate is only worth an
// out-of-sample replay if it traded enough and beat the current settings
// on the data it is selected on. It returns the reasons it fails.
func Screen(s Settings, base, cand Segment) []string {
	var out []string
	if cand.Trades < s.MinTrades {
		out = append(out, fmt.Sprintf("in-sample: %d trades, fewer than the %d required", cand.Trades, s.MinTrades))
	}
	if cand.NetPnL <= base.NetPnL {
		out = append(out, fmt.Sprintf("in-sample: net P&L %s does not beat the current settings' %s", cand.NetPnL, base.NetPnL))
	}
	return out
}

// Margin is how much a candidate must beat the current out-of-sample P&L by.
func Margin(s Settings, base money.Cents) money.Cents {
	pct := money.Cents(math.Round(math.Abs(float64(base)) * s.MarginPct / 100))
	return max(s.MarginCents, pct)
}

// DrawdownAllowance is the largest out-of-sample drawdown a candidate may
// have: the current one worsened by at most MaxDrawdownWorsenPct, plus a
// slack of 1% of capital so a near-zero baseline does not forbid any loss.
func DrawdownAllowance(s Settings, base Segment) money.Cents {
	slack := base.Capital / 100
	return money.Cents(math.Round(float64(base.MaxDrawdown)*(1+s.MaxDrawdownWorsenPct/100))) + slack
}

// Guard is the out-of-sample promotion test (the backtest numbers decide).
// An empty result means the candidate may be promoted.
func Guard(s Settings, base, cand Pair) []string {
	var out []string
	if base.InSample == nil || base.OutOfSample == nil || cand.InSample == nil || cand.OutOfSample == nil {
		return []string{"incomplete evaluation"}
	}
	out = append(out, Screen(s, *base.InSample, *cand.InSample)...)
	bo, co := *base.OutOfSample, *cand.OutOfSample
	if co.Trades < s.MinTrades {
		out = append(out, fmt.Sprintf("out-of-sample: %d trades, fewer than the %d required", co.Trades, s.MinTrades))
	}
	if co.NetPnL <= 0 {
		out = append(out, fmt.Sprintf("out-of-sample: net P&L %s is not positive", co.NetPnL))
	}
	if need := bo.NetPnL + Margin(s, bo.NetPnL); co.NetPnL < need {
		out = append(out, fmt.Sprintf("out-of-sample: net P&L %s does not beat the current %s by the required margin (needs %s)", co.NetPnL, bo.NetPnL, need))
	}
	if allow := DrawdownAllowance(s, bo); co.MaxDrawdown > allow {
		out = append(out, fmt.Sprintf("out-of-sample: max drawdown %s exceeds the allowed %s (current %s)", co.MaxDrawdown, allow, bo.MaxDrawdown))
	}
	return out
}

// Verdicts of Assess.
const (
	VerdictWatch    = "watch"
	VerdictConfirm  = "confirm"
	VerdictRollback = "rollback"
)

// minRollbackDrawdown is the smallest live drawdown that can trigger a
// rollback ($5), so one ordinary losing trade on a strategy whose backtest
// barely drew down does not.
const minRollbackDrawdown money.Cents = 500

// Assess decides what to do with a promotion being monitored: roll back on
// a drawdown breach at any time; after MonitorSessions sessions, roll back
// if the strategy lost money and did worse than the replaced settings were
// expected to, otherwise confirm.
func Assess(s Settings, ev Evidence, live Live) (string, []string) {
	var cand Segment
	if ev.Candidate.OutOfSample != nil {
		cand = *ev.Candidate.OutOfSample
	}
	limit := max(minRollbackDrawdown, money.Cents(math.Round(float64(cand.MaxDrawdown)*s.RollbackDrawdownMult)))
	if live.MaxDrawdown > limit {
		return VerdictRollback, []string{fmt.Sprintf("drawdown breach: live drawdown %s exceeds %s (%.1f× the backtest's %s)",
			live.MaxDrawdown, limit, s.RollbackDrawdownMult, cand.MaxDrawdown)}
	}
	if live.Sessions < s.MonitorSessions {
		return VerdictWatch, nil
	}
	prior := money.Cents(math.Round(ev.PriorPerSession * float64(live.Sessions)))
	expected := money.Cents(math.Round(ev.ExpectedPerSession * float64(live.Sessions)))
	if live.NetPnL < 0 && live.NetPnL < prior {
		return VerdictRollback, []string{fmt.Sprintf("underperformed: %s over %d sessions (%d trades), below the previous settings' expected %s (backtest expected %s)",
			live.NetPnL, live.Sessions, live.Trades, prior, expected)}
	}
	return VerdictConfirm, []string{fmt.Sprintf("kept: %s over %d sessions (%d trades); backtest expected %s, previous settings %s",
		live.NetPnL, live.Sessions, live.Trades, expected, prior)}
}

// perSession is a segment's P&L per session (0 without sessions).
func perSession(s *Segment) float64 {
	if s == nil || s.Sessions == 0 {
		return 0
	}
	return float64(s.NetPnL) / float64(s.Sessions)
}
