package backtest

import (
	"context"
	"sort"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// replay is a market that only ever shows the past: bars that have fully
// completed by the simulated clock, and a quote synthesized from the last
// completed bar's close. It implements scanner.Market and simulation.Market.
type replay struct {
	cal        *market.Calendar
	bars       map[string][]market.Bar // sorted by start
	tf         market.Timeframe
	tfDur      time.Duration
	feed       market.Feed
	validation market.ValidationConfig
	spreadBps  float64 // flat full spread; per-stock estimates only raise it
	spreads    map[string]daySpread
	noCosts    bool // bid and ask are both the bar's close
	now        time.Time
}

func (r *replay) CachedCalendar(context.Context) (*market.Calendar, error) { return r.cal, nil }
func (r *replay) NoCosts() bool                                            { return r.noCosts }
func (r *replay) Now() time.Time                                           { return r.now }
func (r *replay) Feed() market.Feed                                        { return r.feed }
func (r *replay) ValidationConfig() market.ValidationConfig                { return r.validation }

// visible returns bars for sym with start in [from, to) that completed by now.
func (r *replay) visible(sym string, from, to time.Time) []market.Bar {
	all := r.bars[sym]
	i := sort.Search(len(all), func(i int) bool { return !all[i].Start.Before(from) })
	var out []market.Bar
	for ; i < len(all); i++ {
		b := all[i]
		if !b.Start.Before(to) || r.now.Before(b.Start.Add(r.tfDur)) {
			break
		}
		out = append(out, b)
	}
	return out
}

func (r *replay) StoredBars(_ context.Context, sym string, _ market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	return r.visible(sym, from, to), nil
}

// StoredQuote synthesizes a quote around the last completed bar's close.
// It is stale (unusable) if that bar ended more than two bar lengths ago,
// so the engine never trades on a gap in the data.
func (r *replay) StoredQuote(_ context.Context, sym string) (market.QuoteResult, bool, error) {
	bars := r.visible(sym, r.now.Add(-24*time.Hour), r.now)
	if len(bars) == 0 {
		return market.QuoteResult{}, false, nil
	}
	b := bars[len(bars)-1]
	half := r.HalfSpread(sym, b.Close)
	q := market.Quote{Symbol: sym, Time: r.now, BidPrice: b.Close - half, AskPrice: b.Close + half, Feed: r.feed}
	if r.now.Sub(b.Start.Add(r.tfDur)) > 2*r.tfDur {
		iss := []market.Issue{{Severity: market.SeverityError, Code: "stale", Symbol: sym, Message: "no recent bar"}}
		return market.QuoteResult{Quote: q, Issues: iss}, true, nil
	}
	return market.QuoteResult{Quote: q, Usable: true}, true, nil
}
