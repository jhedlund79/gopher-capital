package invest

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/longterm"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// Buying during trading hours (D-072).
//
// The ledger values a position from one day's close to another, in one
// download of adjusted prices. A purchase between two closes is therefore
// booked as what the money would have been worth at the previous close:
// amount × previous close ÷ price now. From then on it is an ordinary
// position, and later splits and dividends are handled by the data.

const (
	// maxQuoteAge is generous: a standing quote of a quiet stock is still its
	// price, and only virtual money depends on it.
	maxQuoteAge = 15 * time.Minute
	// maxSpread refuses a quote too wide to tell the price.
	maxSpread = 0.02
	// maxGap refuses a price this far from the previous close. It may be a
	// split the adjusted prices do not know about yet.
	maxGap = 0.18
)

// spot is the prices during a trading day.
type spot struct {
	date, prev string             // today and the trading day before
	price      map[string]float64 // now
	ratio      map[string]float64 // previous close ÷ price now
	failed     map[string]error   // symbols without a usable price
}

func (x *spot) check(symbols ...string) error {
	for _, s := range symbols {
		if err := x.failed[s]; err != nil {
			return err
		}
	}
	return nil
}

func trading(cal *market.Calendar, now time.Time) bool { return cal != nil && cal.IsOpen(now) }

// marketOpen tells whether Buy now works at this moment.
func (s *Service) marketOpen() bool {
	if s.o.Data == nil || s.o.Quotes == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := s.o.Now()
	return trading(s.calendar(ctx, now.AddDate(0, 0, -1), now.AddDate(0, 0, 1)), now)
}

// spot reads the current prices of the symbols and the benchmark.
func (s *Service) spot(ctx context.Context, symbols []string) (*spot, error) {
	if s.o.Data == nil || s.o.Quotes == nil {
		return nil, ErrUnavailable
	}
	now := s.o.Now()
	cal := s.today(ctx, now)
	if !trading(cal, now) {
		return nil, input("the market is closed, so nothing can be bought right now. Buy at the next close instead")
	}
	x := &spot{date: market.ExchangeDate(now), price: map[string]float64{}, ratio: map[string]float64{}, failed: map[string]error{}}
	x.prev = longterm.LastSessionBefore(cal, x.date)
	symbols = slices.Clone(symbols)
	if !slices.Contains(symbols, Benchmark) {
		symbols = append(symbols, Benchmark)
	}
	bars, _, _, err := s.o.Data.AdjustedDailyClosed(ctx, symbols, now.AddDate(0, 0, -10), now)
	if err != nil {
		return nil, fmt.Errorf("daily prices: %w", err)
	}
	quotes, err := s.o.Quotes(ctx, symbols)
	if err != nil {
		return nil, fmt.Errorf("current prices: %w", err)
	}
	for _, sym := range symbols {
		if len(bars[sym]) == 0 {
			x.failed[sym] = input("no recent prices for " + sym + ". Check the ticker")
			continue
		}
		last := 0.0
		for _, b := range bars[sym] {
			if market.ExchangeDate(b.Start) == x.prev {
				last = b.Close
			}
		}
		q := quotes[sym].Quote
		q.Symbol = sym
		mid := (q.BidPrice + q.AskPrice) / 2
		switch {
		case !(last > 0):
			x.failed[sym] = input(fmt.Sprintf("%s has no closing price for %s, so it cannot be bought right now. Buy at the next close instead", sym, x.prev))
		case len(market.ValidateQuote(q, now, maxQuoteAge)) > 0 || q.AskPrice-q.BidPrice > maxSpread*mid:
			x.failed[sym] = input("there is no reliable current price for " + sym + ". Try again in a moment, or buy at the next close")
		case math.Abs(mid/last-1) > maxGap:
			x.failed[sym] = input(fmt.Sprintf("%s is more than %.0f%% away from its last close, which can be a stock split. Buy at the next close instead", sym, maxGap*100))
		default:
			x.price[sym], x.ratio[sym] = mid, last/mid
		}
	}
	if err := x.check(Benchmark); err != nil {
		return nil, err // the comparison starts with it
	}
	return x, nil
}

// ready tells whether every trading day before today is in the books.
func (p *Portfolio) ready(x *spot) bool {
	return p.LastDate == x.prev || p.LastDate == "" && market.ExchangeDate(p.CreatedAt) > x.prev
}

// buyNow is buy at the current price.
func (p *Portfolio) buyNow(x *spot, sym string, amt money.Cents, reason string) {
	atPrev := func(v money.Cents, sym string) money.Cents {
		return money.Cents(math.Round(float64(v) * x.ratio[sym]))
	}
	before := money.Cents(0) // of what is held already, at the previous close
	if h := p.position(sym); h != nil {
		if before = h.Value; h.Basis == x.prev {
			before = h.Worth // Value may hold an earlier purchase of today
		}
	}
	p.buy(x.date, sym, amt, x.price[sym], reason)
	h := p.position(sym)
	h.Basis, h.Worth = x.prev, before+atPrev(amt-money.MulBpsUp(amt, CostBps), sym)
	if reason == "order" {
		p.Rebalance = "none" // it would undo what the owner did
	} else if p.Rebalance != "none" && p.Rebalanced == "" {
		p.Rebalanced = x.date
	}
	if p.BenchSince == "" {
		p.BenchSince, p.BenchCost = x.prev, atPrev(p.Capital-money.MulBpsUp(p.Capital, CostBps), Benchmark)
	}
}

// fillNow carries out the waiting purchases that have a price. Those that need
// the money of a waiting sale keep waiting. It returns how many were made.
func (p *Portfolio) fillNow(x *spot) int {
	n, rest := 0, []Order{}
	for _, o := range p.Orders {
		amt := money.Min(o.Amount, p.Cash)
		pays := func(w Order) bool { return w.Side == "sell" && w.ID < o.ID }
		if o.Side != "buy" || x.failed[o.Symbol] != nil || amt < minOrder || o.Amount > p.Cash && slices.ContainsFunc(p.Orders, pays) {
			rest = append(rest, o)
			continue
		}
		reason := "order"
		if o.Start {
			reason = "start"
		}
		p.buyNow(x, o.Symbol, amt, reason)
		n++
	}
	p.Orders = rest
	p.stats()
	return n
}

// changeNow is change at current prices, after booking the days before today.
func (s *Service) changeNow(ctx context.Context, id int64, x *spot, edit func(p *Portfolio) error) error {
	s.mu.Lock()
	i := s.find(id)
	behind := i >= 0 && !s.all[i].Finished && !s.all[i].ready(x)
	s.mu.Unlock()
	if behind { // the app was off last night
		if err := s.update(ctx); err != nil {
			s.o.Logger.Warn("paper portfolios", "err", err)
		}
	}
	now := s.o.Now()
	cal := s.today(ctx, now)
	return s.change(ctx, id, func(p *Portfolio) error {
		switch {
		case p.Finished || p.over(cal, now):
			return input("this run is over")
		case !trading(cal, now) || market.ExchangeDate(now) != x.date:
			return input("the market just closed. Buy at the next close instead")
		case !p.ready(x):
			return input("the last closing prices are not in yet. Try again in a few minutes")
		}
		return edit(p)
	})
}

// BuyNow buys at the current price. Only while the market is open. The same
// request (optional) again buys nothing, so a lost answer is safe to retry.
func (s *Service) BuyNow(ctx context.Context, id int64, symbol string, amount money.Cents, request string) error {
	sym, err := cleanSymbol(symbol)
	if err != nil {
		return err
	}
	if amount < minOrder {
		return input("the smallest order is $1")
	}
	if len(request) > 64 {
		return input("the request id is too long")
	}
	x, err := s.spot(ctx, []string{sym})
	if err != nil {
		return err
	}
	if err := x.check(sym); err != nil {
		return err
	}
	return s.changeNow(ctx, id, x, func(p *Portfolio) error {
		if request != "" && slices.ContainsFunc(p.Trades, func(t Trade) bool { return t.Request == request }) {
			return nil
		}
		free := p.Cash // a waiting sale has not brought its money in yet
		for _, o := range p.Orders {
			if o.Side == "buy" {
				free -= o.Amount
			}
		}
		if free = max(free, 0); amount > free {
			return input(fmt.Sprintf("only %s is free to invest right now", free))
		}
		if p.position(sym) == nil && len(p.Positions) >= maxHoldings {
			return input(fmt.Sprintf("at most %d stocks", maxHoldings))
		}
		p.buyNow(x, sym, amount, "order")
		p.Trades[len(p.Trades)-1].Request = request
		p.stats()
		return nil
	})
}

// FillNow carries out the waiting purchases at current prices instead of at
// the next close. One without a usable price keeps waiting.
func (s *Service) FillNow(ctx context.Context, id int64) error {
	var symbols []string
	s.mu.Lock()
	if i := s.find(id); i >= 0 {
		for _, o := range s.all[i].Orders {
			if o.Side == "buy" && !slices.Contains(symbols, o.Symbol) {
				symbols = append(symbols, o.Symbol)
			}
		}
	}
	s.mu.Unlock()
	if len(symbols) == 0 {
		return input("no purchase is waiting")
	}
	x, err := s.spot(ctx, symbols)
	if err != nil {
		return err
	}
	return s.changeNow(ctx, id, x, func(p *Portfolio) error {
		for _, o := range p.Orders {
			if _, ok := x.price[o.Symbol]; !ok && x.failed[o.Symbol] == nil {
				x.failed[o.Symbol] = input(o.Symbol + " was just added. Try again")
			}
		}
		if p.fillNow(x) == 0 {
			if err := x.check(symbols...); err != nil {
				return err
			}
			return input("nothing could be bought: the money is not there yet")
		}
		return nil
	})
}
