package simulation

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
)

// Optional trade protection, off by default: a stop that follows the price
// up (D-063) and a limit on holding stocks that move together (D-064).

const (
	// sameTick tolerates the moment between a bar starting and the tick that
	// raised a stop at its open.
	sameTick = 5 * time.Second
	// raiseStep is the smallest raise worth making, as a share of the initial
	// risk: every raise replaces the stop resting at the broker.
	raiseStep = 0.1

	similarBucket   = 30 * time.Minute
	similarLookback = 15 * 24 * time.Hour // about 10 sessions
	similarMinPairs = 60                  // about 5 sessions of 30-minute returns
	similarFewPairs = 20                  // never judge on fewer, whatever the bar length
)

// initialStop is the stop the position was opened with.
func (e *Engine) initialStop(ctx context.Context, p broker.Position) (money.Cents, error) {
	var o broker.Order
	err := e.store.InTx(ctx, func(tx sim.Tx) (err error) { o, err = tx.Order(ctx, p.EntryOrderID); return })
	return o.Stop, err
}

// stopReason names a stop exit: "trailing_stop" once the stop was raised.
func (e *Engine) stopReason(ctx context.Context, p broker.Position) string {
	if s, err := e.initialStop(ctx, p); err == nil && p.Stop > s {
		return "trailing_stop"
	}
	return "stop"
}

// stopRaise is one raise of a position's stop.
type stopRaise struct {
	at time.Time
	to money.Cents
}

// stopDuring is the stop that was in force when bar b began, with the exit
// reason. A raise while the bar formed does not count for it: its low may
// have come first. Of the raises made before a restart only the last is known;
// older bars are held to the first stop, which was in force all along. It is
// 0 when the first stop cannot be read.
func (e *Engine) stopDuring(ctx context.Context, p broker.Position, b market.Bar) (money.Cents, string) {
	first, err := e.initialStop(ctx, p)
	if err != nil {
		return 0, "" // unknown: the bid still guards the stop, the next check retries
	}
	if p.Stop <= first {
		return p.Stop, "stop"
	}
	began := b.Start.Add(sameTick)
	if !p.UpdatedAt.After(began) {
		return p.Stop, "trailing_stop"
	}
	stop, reason := first, "stop"
	for _, r := range e.raises[p.EntryOrderID] {
		if !r.at.After(began) && r.to > stop {
			stop, reason = r.to, "trailing_stop"
		}
	}
	return stop, reason
}

// raiseStop follows the price up: once the best price since entry (the bid,
// or a completed bar's close) is RisingStopStartR initial risks above the
// entry, the stop sits RisingStopDistanceR below that best price. It only
// ever moves up. It returns an exit reason when the bid is already at or
// below where the stop belongs.
func (e *Engine) raiseStop(ctx context.Context, p broker.Position, pv PositionView, now time.Time) (string, error) {
	l := e.cfg.Limits
	if !l.RisingStop || p.Stop <= 0 || p.EntryQty <= 0 || pv.MarkSource == "cost" || pv.Mark <= 0 {
		return "", nil
	}
	first, err := e.initialStop(ctx, p)
	if err != nil {
		return "", err
	}
	entry := float64(p.EntryValue) / p.EntryQty.Float() / 100 // dollars
	r := entry - first.Dollars()
	if first <= 0 || r <= 0 {
		return "", nil
	}
	best, since := 0.0, p.OpenedAt
	// A fallback mark is a bar's close, maybe from before the entry, and a
	// far-away bid is no price to follow.
	if pv.MarkSource == "quote" && !wideQuote(pv.bid, pv.ask) {
		best = pv.Mark
	}
	if e.risingSince.After(since) {
		since = e.risingSince
	}
	bars, err := e.m.StoredBars(ctx, p.Symbol, e.cfg.Timeframe, since, now)
	if err != nil {
		return "", err
	}
	for _, b := range bars {
		if !b.Start.Before(since) && market.IsComplete(b, now) {
			best = math.Max(best, b.Close)
		}
	}
	if best < entry+l.RisingStopStartR*r {
		return "", nil
	}
	next := money.Down(best - l.RisingStopDistanceR*r)
	if next <= p.Stop {
		return "", nil
	}
	if money.Down(pv.bid) <= next {
		if doubtfulBid(pv, next) {
			return "", nil // neither sell nor raise: wait for a normal quote
		}
		return "trailing_stop", nil
	}
	if next < p.Stop+max(1, money.Down(raiseStep*r)) {
		return "", nil
	}
	old := p.Stop
	err = e.store.InTx(ctx, func(tx sim.Tx) error {
		cur, ok, err := tx.Position(ctx, p.AccountID, p.Symbol)
		if err != nil || !ok || cur.EntryOrderID != p.EntryOrderID || next <= cur.Stop {
			return err
		}
		cur.Stop, cur.UpdatedAt = next, now
		return tx.SavePosition(ctx, cur)
	})
	if err != nil {
		return "", fmt.Errorf("raise stop %s: %w", p.Symbol, err)
	}
	if e.raises == nil {
		e.raises = map[string][]stopRaise{}
	}
	if len(e.raises[p.EntryOrderID]) == 0 && old > first { // raised before a restart
		e.raises[p.EntryOrderID] = []stopRaise{{at: p.UpdatedAt, to: old}}
	}
	e.raises[p.EntryOrderID] = append(e.raises[p.EntryOrderID], stopRaise{at: now, to: next})
	e.log.Info("stop raised", "symbol", p.Symbol, "from", old.String(), "to", next.String())
	e.event(ctx, "stop_raised", p.Symbol, "", false, fmt.Sprintf("stop raised from %s to %s", old, next),
		map[string]any{"from_cents": old, "to_cents": next, "best_price": best})
	return "", nil
}

// similarGate refuses an entry whose recent moves match a stock already
// held or being bought by the strategy. Too little shared history also refuses: the rule
// was asked for and cannot be checked.
func (e *Engine) similarGate(ctx context.Context, symbol string, now time.Time) (risk.Gate, error) {
	limit := e.cfg.Limits.MaxCorrelation
	g := risk.Gate{Check: risk.Check{Name: "similar_stock", Passed: true, Blocking: true, Detail: "no other stock held"}}
	var held []string
	ps, err := e.b.Positions(ctx)
	if err != nil {
		return g, err
	}
	for _, p := range ps {
		if !e.isManual(ctx, p) {
			held = append(held, p.Symbol)
		}
	}
	os, err := e.b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if err != nil {
		return g, err
	}
	for _, o := range os {
		if o.Side == broker.Buy && !manualOrder(o) {
			held = append(held, o.Symbol)
		}
	}
	var mine map[time.Time]float64
	top := math.Inf(-1)
	for _, h := range held {
		if h == symbol {
			continue // the duplicate rule covers it
		}
		if mine == nil {
			if mine, err = e.bucketReturns(ctx, symbol, now); err != nil {
				return g, err
			}
		}
		theirs, err := e.bucketReturns(ctx, h, now)
		if err != nil {
			return g, err
		}
		c, n := correlation(mine, theirs)
		if need := max(int(similarMinPairs*similarBucket/e.similarStep()), similarFewPairs); n < need {
			g.Passed, g.Detail = false, fmt.Sprintf("too little shared price history with %s to compare (%d of %d price moves)", h, n, need)
			return g, nil
		}
		if c > top {
			top = c
			g.Passed = c <= limit
			g.Detail = fmt.Sprintf("correlation with %s %.2f (max %.2f)", h, c, limit)
		}
	}
	return g, nil
}

// similarStep is the spacing of the compared closes: half an hour, or one
// bar when bars are longer.
func (e *Engine) similarStep() time.Duration {
	if d, err := e.cfg.Timeframe.Duration(); err == nil && d > similarBucket {
		return d
	}
	return similarBucket
}

// bucketReturns are log returns between closes one similarStep apart within
// a session, keyed by the step's start.
func (e *Engine) bucketReturns(ctx context.Context, symbol string, now time.Time) (map[time.Time]float64, error) {
	bars, err := e.m.StoredBars(ctx, symbol, e.cfg.Timeframe, now.Add(-similarLookback), now)
	if err != nil {
		return nil, err
	}
	dur, err := e.cfg.Timeframe.Duration()
	if err != nil {
		return nil, err
	}
	cal, err := e.m.CachedCalendar(ctx)
	if err != nil {
		return nil, err
	}
	// Thin pre-market and after-hours trades would blur the comparison.
	regular := func(b market.Bar) bool {
		s, ok := cal.SessionOn(market.ExchangeDate(b.Start))
		return !ok || b.Start.Add(dur).After(s.Open) && b.Start.Before(s.Close)
	}
	step := e.similarStep()
	closes := map[time.Time]float64{}
	for _, b := range bars {
		if market.IsComplete(b, now) && b.Close > 0 && regular(b) {
			closes[b.Start.UTC().Truncate(step)] = b.Close // ascending: the last bar wins
		}
	}
	out := map[time.Time]float64{}
	for t, c := range closes {
		if prev, ok := closes[t.Add(-step)]; ok {
			out[t] = math.Log(c / prev)
		}
	}
	return out, nil
}

// correlation is Pearson's r over the shared keys, and how many there are.
func correlation(a, b map[time.Time]float64) (float64, int) {
	var n, sa, sb, saa, sbb, sab float64
	for t, x := range a {
		y, ok := b[t]
		if !ok {
			continue
		}
		n++
		sa, sb, saa, sbb, sab = sa+x, sb+y, saa+x*x, sbb+y*y, sab+x*y
	}
	va, vb := n*saa-sa*sa, n*sbb-sb*sb
	if va <= 0 || vb <= 0 {
		return 0, int(n)
	}
	return (n*sab - sa*sb) / math.Sqrt(va*vb), int(n)
}

// protectionGates are the engine's own entry gates.
func (e *Engine) protectionGates(ctx context.Context, symbol string, now time.Time) []risk.Gate {
	if !e.cfg.Limits.LimitSimilar {
		return nil
	}
	g, err := e.similarGate(ctx, symbol, now)
	if err != nil {
		g.Passed, g.Detail = false, "could not compare with held stocks: "+err.Error()
	}
	return []risk.Gate{g}
}
