package backtest

import (
	"math"
	"slices"
	"sort"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// Per-stock spreads (D-065). Historical quotes are not stored, so the spread
// is estimated from the bars themselves and only ever raises the flat
// assumption: a backtest must not look better because of an estimate.
const (
	// spreadSessions is how many earlier sessions an estimate looks back over.
	spreadSessions = 10
	// spreadMinPairs is the fewest consecutive bar pairs worth estimating from.
	spreadMinPairs = 200
	// spreadMinT is how far above zero, in standard errors, the measured
	// bounce must be to count; below that it is price noise.
	spreadMinT = 2
	// spreadMaxBps caps an estimate; more points at bad data.
	spreadMaxBps = 200
	// tick is the smallest quoted price step (stocks at $1 or more).
	tick = 0.01
)

// estimateSpreadBps estimates the full bid/ask spread with the close-high-low
// method of Abdi and Ranaldo (2017): closes bounce between bid and ask around
// the middle of the high-low range, so the product of a close's distance from
// its own bar's middle and from the next bar's middle averages spread²/4.
// It returns 0 when there is too little data or no bounce clearly above noise.
func estimateSpreadBps(bars []market.Bar, tf time.Duration) float64 {
	var n, sum, sq float64
	for i := 1; i < len(bars); i++ {
		a, b := bars[i-1], bars[i]
		if !b.Start.Equal(a.Start.Add(tf)) || a.Low <= 0 || b.Low <= 0 || a.Close <= 0 {
			continue // a gap (overnight or missing bars) is a price move, not bounce
		}
		c := math.Log(a.Close)
		x := (c - (math.Log(a.High)+math.Log(a.Low))/2) * (c - (math.Log(b.High)+math.Log(b.Low))/2)
		n, sum, sq = n+1, sum+x, sq+x*x
	}
	if n < spreadMinPairs {
		return 0
	}
	mean := sum / n
	se := math.Sqrt(math.Max(sq/n-mean*mean, 0) / n)
	if mean <= 0 || mean < spreadMinT*se {
		return 0
	}
	return math.Min(2*math.Sqrt(mean)*1e4, spreadMaxBps)
}

// spreadFor is the full spread in bps for sym on the replay's current day:
// the largest of the flat assumption and an estimate from earlier sessions
// only (never the day being traded).
func (r *replay) spreadFor(sym string) float64 {
	day := market.ExchangeDate(r.now)
	if s, ok := r.spreads[sym]; ok && s.day == day {
		return s.bps
	}
	bps := math.Max(r.spreadBps, estimateSpreadBps(r.earlierSessions(sym, day), r.tfDur))
	if r.spreads == nil {
		r.spreads = map[string]daySpread{}
	}
	r.spreads[sym] = daySpread{day: day, bps: bps}
	return bps
}

// earlierSessions are sym's regular-hours bars of the last spreadSessions
// sessions before day. SIP history also has thin pre-market and after-hours
// bars, whose wide spreads say nothing about trading in the session.
func (r *replay) earlierSessions(sym, day string) []market.Bar {
	bars := r.bars[sym]
	i := sort.Search(len(bars), func(i int) bool { return market.ExchangeDate(bars[i].Start) >= day })
	var out []market.Bar
	var sess market.Session
	known, sessions, last := false, 0, ""
	for i--; i >= 0; i-- {
		b := bars[i]
		if d := market.ExchangeDate(b.Start); d != last {
			if sess, known = r.cal.SessionOn(d); known {
				if sessions == spreadSessions {
					break
				}
				sessions++
			}
			last = d
		}
		if known && !b.Start.Before(sess.Open) && b.Start.Before(sess.Close) {
			out = append(out, b)
		}
	}
	slices.Reverse(out)
	return out
}

// HalfSpread is half the spread as dollars per share at price: never less
// than half a cent, because quotes move in whole cents. A run without costs
// has no spread.
func (r *replay) HalfSpread(sym string, price float64) float64 {
	if r.noCosts {
		return 0
	}
	return math.Max(price*r.spreadFor(sym)/1e4, tick) / 2
}

type daySpread struct {
	day string
	bps float64
}
