// Package invest keeps the owner's own paper portfolios (D-070): several side
// by side, each with stocks the owner picked, bought and sold with virtual
// money at closing prices. It has its own ledger: no broker, no real orders,
// and nothing shared with the trading session.
package invest

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Benchmark is what every portfolio is compared with.
const Benchmark = "SPY"

// CostBps is charged on every purchase and sale (spread and slippage).
const CostBps = 10

// staleDays without a close mark a stock as no longer priced.
const staleDays = 5

// minOrder is the smallest order that is still carried out.
const minOrder = money.Cents(100)

// Portfolio is the saved state of one portfolio.
//
// A position is what it was worth at one day's close; its value later is that
// × close ÷ that day's close, both from the same download of adjusted prices.
// Splits and reinvested dividends are therefore handled by the data.
type Portfolio struct {
	ID         int64       `json:"id"`
	Name       string      `json:"name"`
	CreatedAt  time.Time   `json:"created_at"`
	Capital    money.Cents `json:"capital_cents"`
	Cash       money.Cents `json:"cash_cents"`
	Positions  []Position  `json:"positions"`
	Orders     []Order     `json:"orders"` // waiting for the next close
	NextOrder  int64       `json:"next_order"`
	Targets    []Target    `json:"targets"`   // the mix it returns to
	Rebalance  string      `json:"rebalance"` // none | quarterly | yearly, back to Targets
	Rebalanced string      `json:"rebalanced,omitempty"`
	BenchCost  money.Cents `json:"benchmark_cost_cents"`
	BenchSince string      `json:"benchmark_since,omitempty"`
	LastDate   string      `json:"last_date,omitempty"` // last trading day processed
	// Missing is since when downloads have left out a stock.
	Missing map[string]string `json:"missing,omitempty"`
	// Ends is the last day of a run with a fixed length; Finished is set once
	// it is over, and the portfolio then stays as it is.
	Ends     string      `json:"ends,omitempty"`
	Finished bool        `json:"finished,omitempty"`
	Points   []Point     `json:"points"`
	Trades   []Trade     `json:"trades"` // oldest first
	Costs    money.Cents `json:"costs_cents"`
	Stats    Stats       `json:"stats"`
}

// Position is one holding.
type Position struct {
	Symbol string      `json:"symbol"`
	Since  string      `json:"since"`       // bought first
	Basis  string      `json:"basis_date"`  // day of BasisValue
	Worth  money.Cents `json:"basis_cents"` // value at the close of Basis
	Paid   money.Cents `json:"paid_cents"`  // trading costs included
	Value  money.Cents `json:"value_cents"`
	Price  float64     `json:"price"`           // latest close, for display
	Stale  bool        `json:"stale,omitempty"` // no prices any more; keeps its last value
}

// Order is carried out at the first close after PlacedAt.
type Order struct {
	ID       int64       `json:"id"`
	Symbol   string      `json:"symbol"`
	Side     string      `json:"side"` // buy | sell
	Amount   money.Cents `json:"amount_cents"`
	All      bool        `json:"all,omitempty"` // sell everything
	PlacedAt time.Time   `json:"placed_at"`
	Start    bool        `json:"start,omitempty"`    // part of the starting mix
	NoClose  string      `json:"no_close,omitempty"` // a day found without a close to fill it at
}

// Target is one stock's share of the mix.
type Target struct {
	Symbol    string `json:"symbol"`
	WeightBps int    `json:"weight_bps"` // hundredths of a percent
}

// Trade is one purchase or sale.
type Trade struct {
	Date   string      `json:"date"`
	Symbol string      `json:"symbol"`
	Side   string      `json:"side"`
	Amount money.Cents `json:"amount_cents"` // paid, or received after the cost
	Price  float64     `json:"price"`
	Fee    money.Cents `json:"fee_cents"`
	PnL    money.Cents `json:"pnl_cents"` // for a sale, after costs
	Reason string      `json:"reason"`    // start | order | rebalance | cancelled
	// Request is the page's id of a purchase made right away; the same one
	// again buys nothing.
	Request string `json:"request,omitempty"`
}

// Point is the value after one day's close.
type Point struct {
	Date      string      `json:"date"`
	Value     money.Cents `json:"value_cents"`
	Benchmark money.Cents `json:"benchmark_cents"`
}

// Stats summarise the portfolio so far.
type Stats struct {
	Value           money.Cents `json:"value_cents"`
	Return          float64     `json:"return"`
	BenchmarkReturn float64     `json:"benchmark_return"`
	MaxDrawdown     float64     `json:"max_drawdown"`
	BenchmarkMaxDD  float64     `json:"benchmark_max_drawdown"`
}

func newPortfolio(name string, capital money.Cents, targets []Target, rebalance string, now time.Time) *Portfolio {
	p := &Portfolio{Name: name, CreatedAt: now.UTC(), Capital: capital, Cash: capital, Targets: targets, Rebalance: rebalance,
		Positions: []Position{}, Orders: []Order{}, Points: []Point{}, Trades: []Trade{}}
	for _, t := range targets {
		p.add(Order{Symbol: t.Symbol, Side: "buy", Amount: capital * money.Cents(t.WeightBps) / 10_000, Start: true}, now)
	}
	p.stats()
	return p
}

func (p *Portfolio) add(o Order, now time.Time) {
	p.NextOrder++
	o.ID, o.PlacedAt = p.NextOrder, now.UTC()
	p.Orders = append(p.Orders, o)
}

func (p *Portfolio) clone() *Portfolio {
	c := *p
	c.Positions, c.Orders, c.Targets = slices.Clone(p.Positions), slices.Clone(p.Orders), slices.Clone(p.Targets)
	c.Points, c.Trades = slices.Clone(p.Points), slices.Clone(p.Trades)
	return &c
}

func (p *Portfolio) position(sym string) *Position {
	i := slices.IndexFunc(p.Positions, func(x Position) bool { return x.Symbol == sym })
	if i < 0 {
		return nil
	}
	return &p.Positions[i]
}

// symbols are all whose prices are needed.
func (p *Portfolio) symbols() []string {
	out := []string{Benchmark}
	add := func(s string) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, x := range p.Positions {
		add(x.Symbol)
	}
	for _, o := range p.Orders {
		add(o.Symbol)
	}
	if p.Rebalance != "none" {
		for _, t := range p.Targets {
			add(t.Symbol)
		}
	}
	return out
}

// historyFrom is the earliest day whose price is needed.
func (p *Portfolio) historyFrom() time.Time {
	from := p.CreatedAt
	days := []string{p.BenchSince, p.LastDate}
	for _, x := range p.Positions {
		days = append(days, x.Basis)
	}
	for _, d := range days {
		if t, err := time.ParseInLocation(time.DateOnly, d, market.Exchange); err == nil && t.Before(from) {
			from = t
		}
	}
	return from.AddDate(0, 0, -10)
}

// panel is daily closes on the benchmark's trading days.
type panel struct {
	dates  []string
	index  map[string]int
	closes map[string][]float64 // NaN = no price
}

func buildPanel(bars map[string][]market.Bar) (*panel, error) {
	p := &panel{index: map[string]int{}, closes: map[string][]float64{}}
	for _, b := range bars[Benchmark] {
		p.dates = append(p.dates, market.ExchangeDate(b.Start))
	}
	if len(p.dates) == 0 {
		return nil, errors.New("no daily prices for " + Benchmark)
	}
	sort.Strings(p.dates)
	p.dates = slices.Compact(p.dates)
	for i, d := range p.dates {
		p.index[d] = i
	}
	for sym, list := range bars {
		c := make([]float64, len(p.dates))
		for i := range c {
			c[i] = math.NaN()
		}
		for _, b := range list {
			if i, ok := p.index[market.ExchangeDate(b.Start)]; ok && b.Close > 0 {
				c[i] = b.Close
			}
		}
		p.closes[sym] = c
	}
	return p, nil
}

// last is the newest close among the n days ending at day i, or NaN.
func (p *panel) last(sym string, i, n int) float64 {
	c := p.closes[sym]
	for j := min(i, len(c)-1); j >= max(0, i-n+1); j-- {
		if !math.IsNaN(c[j]) {
			return c[j]
		}
	}
	return math.NaN()
}

// late names a stock that has a close for the day before the newest one but
// not for the newest. Without either it is halted or gone, and waiting would
// not help.
func (p *panel) late(symbols []string) string {
	i := len(p.dates) - 1
	for _, s := range symbols {
		if i > 0 && math.IsNaN(p.last(s, i, 1)) && !math.IsNaN(p.last(s, i-1, 1)) {
			return s
		}
	}
	return ""
}

// missing names a stock the download left out although its prices are needed.
// One that stays out for several trading days is gone and no longer waited for.
func (p *Portfolio) missing(px *panel) (waitFor string) {
	last, seen := len(px.dates)-1, map[string]string{}
	for _, sym := range p.symbols() {
		x := p.position(sym)
		if x != nil && x.Stale {
			continue
		}
		ok := !math.IsNaN(px.last(sym, last, last+1))
		if x != nil {
			_, ok = px.worth(sym, x.Basis, x.Worth, last)
		}
		if ok {
			continue
		}
		since := p.Missing[sym]
		if since == "" {
			since = px.dates[last]
		}
		seen[sym] = since
		if last < staleDays || px.dates[last-staleDays] < since {
			waitFor = sym
		}
	}
	p.Missing = seen
	return waitFor
}

// noClose notes which orders found no price on the newest day. They can still
// be cancelled.
func (p *Portfolio) noClose(px *panel) {
	last := len(px.dates) - 1
	for k := range p.Orders {
		if math.IsNaN(px.last(p.Orders[k].Symbol, last, 1)) {
			p.Orders[k].NoClose = px.dates[last]
		}
	}
}

func (p *panel) without(days int) *panel {
	return &panel{dates: p.dates[:len(p.dates)-days], index: p.index, closes: p.closes}
}

// worth is a value at the close of day since, at the prices of day i.
func (p *panel) worth(sym, since string, v money.Cents, i int) (money.Cents, bool) {
	b, ok := p.index[since]
	if !ok {
		return 0, false
	}
	base, now := p.last(sym, b, 1), p.last(sym, i, i+1)
	if math.IsNaN(base) || math.IsNaN(now) {
		return 0, false
	}
	return money.Cents(math.Round(float64(v) * now / base)), true
}

// advance processes every trading day after the last one, in order: it values
// the holdings, carries out orders placed before that day's close and
// rebalances. closing tells when a day's trading ended. After an error p is
// partly updated: callers work on a clone.
func (p *Portfolio) advance(px *panel, closing func(date string) time.Time) error {
	created := market.ExchangeDate(p.CreatedAt)
	for i, date := range px.dates {
		if date <= p.LastDate || date < created {
			continue
		}
		if p.Ends != "" && date > p.Ends {
			p.finish()
			break
		}
		for k := range p.Positions {
			x := &p.Positions[k]
			v, ok := px.worth(x.Symbol, x.Basis, x.Worth, i)
			x.Stale = !ok || i >= staleDays && math.IsNaN(px.last(x.Symbol, i, staleDays))
			if ok {
				x.Value, x.Price = v, px.last(x.Symbol, i, i+1)
			}
		}
		if err := p.trade(px, i, closing(date)); err != nil {
			return err
		}
		if p.BenchSince != "" {
			b, ok := px.worth(Benchmark, p.BenchSince, p.BenchCost, i)
			if !ok {
				return fmt.Errorf("no price for %s on %s", Benchmark, date)
			}
			p.Points = append(p.Points, Point{Date: date, Value: p.total(), Benchmark: b})
		}
		p.LastDate = date
	}
	p.stats()
	return nil
}

// finish ends a run with a fixed length: waiting orders lapse.
func (p *Portfolio) finish() {
	p.Finished = true
	for _, o := range p.Orders {
		p.cancel(p.LastDate, o)
	}
	p.Orders = []Order{}
}

func (p *Portfolio) total() money.Cents {
	t := p.Cash
	for _, x := range p.Positions {
		t += x.Value
	}
	return t
}

// trade carries out what is due at the close of day i: sales first, so their
// money can pay for purchases of the same day.
func (p *Portfolio) trade(px *panel, i int, closed time.Time) error {
	date, n := px.dates[i], len(p.Trades)
	var rest []Order
	for _, side := range []string{"sell", "buy"} {
		for _, o := range p.Orders {
			if o.Side != side {
				continue
			}
			if !closed.After(o.PlacedAt) {
				rest = append(rest, o)
				continue
			}
			reason := "order"
			if o.Start {
				reason = "start"
			}
			price, x := px.last(o.Symbol, i, 1), p.position(o.Symbol)
			switch {
			case side == "sell" && x == nil:
				p.cancel(date, o)
			case math.IsNaN(price) && !(side == "sell" && x.Stale):
				if closed.Sub(o.PlacedAt) > 10*24*time.Hour {
					p.cancel(date, o)
				} else { // did not trade today
					rest = append(rest, o)
				}
			case side == "sell":
				amt := o.Amount
				if o.All || amt > x.Value-minOrder {
					amt = x.Value
				}
				p.sell(date, x, amt, x.Price, reason) // gone from the market: at its last value
			case o.Amount > p.Cash && slices.ContainsFunc(rest, func(w Order) bool { return w.Side == "sell" && w.ID < o.ID }):
				rest = append(rest, o) // the sale that pays for it is still waiting
			case money.Min(o.Amount, p.Cash) < minOrder:
				p.cancel(date, o)
			default:
				p.buy(date, o.Symbol, money.Min(o.Amount, p.Cash), price, reason)
			}
		}
	}
	p.Orders = append([]Order{}, rest...)
	slices.SortFunc(p.Orders, func(a, b Order) int { return int(a.ID - b.ID) })
	if slices.ContainsFunc(p.Trades[n:], func(t Trade) bool { return t.Reason == "order" }) {
		p.Rebalance = "none" // it would undo what the owner did
	}
	if len(p.Orders) == 0 && p.Rebalanced != "" && period(p.Rebalance, date) > period(p.Rebalance, p.Rebalanced) {
		p.rebalance(px, i)
	}
	if p.Rebalance != "none" && p.Rebalanced == "" && len(p.Trades) > n {
		p.Rebalanced = date
	}
	if p.BenchSince == "" && slices.ContainsFunc(p.Trades[n:], func(t Trade) bool { return t.Reason != "cancelled" }) {
		p.BenchSince, p.BenchCost = date, p.Capital-money.MulBpsUp(p.Capital, CostBps)
	}
	return nil
}

func (p *Portfolio) cancel(date string, o Order) {
	p.Trades = append(p.Trades, Trade{Date: date, Symbol: o.Symbol, Side: o.Side, Reason: "cancelled"})
}

// buy spends amt, the cost included.
func (p *Portfolio) buy(date, sym string, amt money.Cents, price float64, reason string) {
	fee := money.MulBpsUp(amt, CostBps)
	x := p.position(sym)
	if x == nil {
		p.Positions = append(p.Positions, Position{Symbol: sym, Since: date})
		x = &p.Positions[len(p.Positions)-1]
	}
	x.Value += amt - fee
	x.Paid, x.Price, x.Stale = x.Paid+amt, price, false
	x.Basis, x.Worth = date, x.Value
	p.Cash, p.Costs = p.Cash-amt, p.Costs+fee
	p.Trades = append(p.Trades, Trade{Date: date, Symbol: sym, Side: "buy", Amount: amt, Price: price, Fee: fee, Reason: reason})
}

// sell turns amt of the position's value into cash; what was paid leaves in
// the same proportion.
func (p *Portfolio) sell(date string, x *Position, amt money.Cents, price float64, reason string) {
	paid := x.Paid
	if amt < x.Value {
		paid = money.Cents(math.Round(float64(x.Paid) * float64(amt) / float64(x.Value)))
	}
	fee := money.MulBpsUp(amt, CostBps)
	p.Cash, p.Costs = p.Cash+amt-fee, p.Costs+fee
	p.Trades = append(p.Trades, Trade{Date: date, Symbol: x.Symbol, Side: "sell", Amount: amt - fee, Price: price, Fee: fee, PnL: amt - fee - paid, Reason: reason})
	if amt >= x.Value {
		sym := x.Symbol
		p.Positions = slices.DeleteFunc(p.Positions, func(y Position) bool { return y.Symbol == sym })
		return
	}
	left := x.Value - amt
	if x.Stale { // no close today to start from again
		x.Worth = money.Cents(math.Round(float64(x.Worth) * float64(left) / float64(x.Value)))
	} else {
		x.Basis, x.Worth = date, left
	}
	x.Value, x.Paid = left, x.Paid-paid
}

// period numbers the calendar quarters or years; always 0 without rebalancing.
func period(kind, date string) int {
	t, err := time.Parse(time.DateOnly, date)
	switch {
	case err != nil:
		return 0
	case kind == "quarterly":
		return t.Year()*4 + (int(t.Month())-1)/3
	case kind == "yearly":
		return t.Year()
	}
	return 0
}

// rebalance brings the holdings back to the mix at the close of day i. It
// waits a day when a stock of the mix has no price.
func (p *Portfolio) rebalance(px *panel, i int) {
	date := px.dates[i]
	gone := func(sym string) bool { return math.IsNaN(px.last(sym, i, staleDays)) }
	for _, t := range p.Targets {
		if math.IsNaN(px.last(t.Symbol, i, 1)) && !gone(t.Symbol) {
			return
		}
	}
	// Nobody can trade a holding without prices: it stays, and the rest of the
	// money is split among the others.
	total, parts := p.total(), 10_000
	for _, x := range p.Positions {
		if gone(x.Symbol) {
			total -= x.Value
		}
	}
	for _, t := range p.Targets {
		if gone(t.Symbol) && p.position(t.Symbol) != nil {
			parts -= t.WeightBps
		}
	}
	want := map[string]money.Cents{}
	for _, t := range p.Targets {
		if !gone(t.Symbol) { // not held and gone: its part stays in cash
			want[t.Symbol] = total * money.Cents(t.WeightBps) / money.Cents(parts)
		}
	}
	for _, held := range slices.Clone(p.Positions) {
		if gone(held.Symbol) {
			continue
		}
		x := p.position(held.Symbol)
		if over := x.Value - want[x.Symbol]; over >= minOrder || want[x.Symbol] == 0 {
			p.sell(date, x, over, x.Price, "rebalance")
		}
	}
	for _, t := range p.Targets {
		if gone(t.Symbol) {
			continue
		}
		have := money.Cents(0)
		if x := p.position(t.Symbol); x != nil {
			have = x.Value
		}
		if amt := money.Min(want[t.Symbol]-have, p.Cash); amt >= minOrder {
			p.buy(date, t.Symbol, amt, px.last(t.Symbol, i, 1), "rebalance")
		}
	}
	p.Rebalanced = date
}

func (p *Portfolio) stats() {
	v, b := p.curves()
	a, c := longterm.CurveStats(v, 1), longterm.CurveStats(b, 1)
	p.Stats = Stats{Value: p.total(), Return: a.TotalReturn, BenchmarkReturn: c.TotalReturn, MaxDrawdown: a.MaxDrawdown, BenchmarkMaxDD: c.MaxDrawdown}
}

// curves are the daily values, starting from the capital.
func (p *Portfolio) curves() (own, bench []float64) {
	own, bench = []float64{float64(p.Capital)}, []float64{float64(p.Capital)}
	for _, x := range p.Points {
		own, bench = append(own, float64(x.Value)), append(bench, float64(x.Benchmark))
	}
	return own, bench
}
