package simulation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// Market is the stored-market-data view the engine needs.
type Market interface {
	CachedCalendar(ctx context.Context) (*market.Calendar, error)
	StoredQuote(ctx context.Context, symbol string) (market.QuoteResult, bool, error)
	StoredBars(ctx context.Context, symbol string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error)
	Now() time.Time
	Feed() market.Feed
}

// Spreader is a Market that knows a symbol's usual spread (a backtest). The
// fallback price never assumes a narrower one.
type Spreader interface {
	// HalfSpread is half the bid/ask spread in dollars per share at price.
	HalfSpread(symbol string, price float64) float64
}

// CostFree is a Market whose prices may be used without any trading costs.
// Only a backtest replay is one: the engine refuses sim.Config.NoCosts on
// every other market, so a paper or live run can never leave costs out.
type CostFree interface {
	NoCosts() bool
}

func costFree(m Market) bool {
	c, ok := m.(CostFree)
	return ok && c.NoCosts()
}

// Pricer turns stored market data into simulator prices: the latest valid
// quote, or else a conservative bar-close fallback with an assumed spread.
// Entries require a usable quote (checked by the engine); the fallback
// exists so positions can always be exited and marked.
type Pricer struct {
	M                 Market
	Timeframe         market.Timeframe
	FallbackSpreadBps float64 // full assumed spread for bar fallback (default 20)
}

// Price implements sim.PriceSource.
func (p *Pricer) Price(ctx context.Context, symbol string) (sim.Price, error) {
	if q, ok, err := p.M.StoredQuote(ctx, symbol); err == nil && ok && q.Usable {
		return sim.Price{Bid: q.Quote.BidPrice, Ask: q.Quote.AskPrice, BidSize: q.Quote.BidSize,
			AskSize: q.Quote.AskSize, Time: q.Quote.Time, Source: "quote"}, nil
	}
	return p.fallback(ctx, symbol)
}

func (p *Pricer) fallback(ctx context.Context, symbol string) (sim.Price, error) {
	now := p.M.Now()
	bars, err := p.M.StoredBars(ctx, symbol, p.Timeframe, now.Add(-24*time.Hour), now)
	if err != nil {
		return sim.Price{}, err
	}
	for i := len(bars) - 1; i >= 0; i-- {
		b := bars[i]
		if !market.IsComplete(b, now) || !(b.Close > 0) {
			continue
		}
		hs := p.FallbackSpreadBps
		if hs == 0 {
			hs = 20
		}
		half := b.Close * hs / 2 / 10000
		if s, ok := p.M.(Spreader); ok {
			half = max(half, s.HalfSpread(symbol, b.Close))
		}
		if costFree(p.M) {
			half = 0
		}
		return sim.Price{Bid: b.Close - half, Ask: b.Close + half, Time: b.End(), Source: "bar_fallback"}, nil
	}
	return sim.Price{}, errors.New("no usable quote or recent bar for " + symbol)
}

// Quote returns the usable quote for entry checks, or why it is unusable.
func (p *Pricer) Quote(ctx context.Context, symbol string) (sim.Price, bool, string) {
	q, ok, err := p.M.StoredQuote(ctx, symbol)
	switch {
	case err != nil:
		return sim.Price{}, false, err.Error()
	case !ok:
		return sim.Price{}, false, "no stored quote"
	case !q.Usable:
		msg := "unusable quote"
		if len(q.Issues) > 0 {
			msg = fmt.Sprintf("%s: %s", q.Issues[0].Code, q.Issues[0].Message)
		}
		return sim.Price{}, false, msg
	}
	return sim.Price{Bid: q.Quote.BidPrice, Ask: q.Quote.AskPrice, BidSize: q.Quote.BidSize, AskSize: q.Quote.AskSize,
		Time: q.Quote.Time, Source: "quote"}, true, ""
}
