package daily

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// Book is the ledger of one rule. The backtest and the paper run use the same
// one, so the paper run does exactly what was tested.
//
// A position is its cost at one day's open; its value later is cost × price
// ÷ that open, both from the same download, so splits and dividends are
// handled by the adjusted data (as in D-062).
type Book struct {
	Rule       string      `json:"rule"`
	Capital    money.Cents `json:"capital_cents"`
	Cash       money.Cents `json:"cash_cents"`
	Positions  []Position  `json:"positions"`
	Pending    *Pending    `json:"pending,omitempty"`
	BenchCost  money.Cents `json:"benchmark_cost_cents"`
	BenchSince string      `json:"benchmark_since,omitempty"`
	LastDate   string      `json:"last_date,omitempty"` // last day processed
	Points     []Point     `json:"points"`
	Trades     []Trade     `json:"trades"`
	Costs      money.Cents `json:"costs_cents"`
	Missed     int         `json:"missed"` // decisions made after the open they were for (app off)
}

// Position is one holding.
type Position struct {
	Symbol string      `json:"symbol"`
	Since  string      `json:"since"`      // bought at this day's open
	Cost   money.Cents `json:"cost_cents"` // invested after the trading cost
	Paid   money.Cents `json:"paid_cents"` // taken from cash, trading cost included
	Value  money.Cents `json:"value_cents"`
}

// Pending is a decision waiting for the next open.
type Pending struct {
	SignalDate string    `json:"signal_date"`
	MadeAt     time.Time `json:"made_at"`
	Hold       []string  `json:"hold"`
}

// Point is the value after one day's close.
type Point struct {
	Date      string      `json:"date"`
	Value     money.Cents `json:"value_cents"`
	Benchmark money.Cents `json:"benchmark_cents"`
	Invested  bool        `json:"invested"`
}

// Trade is one completed round trip.
type Trade struct {
	Symbol string      `json:"symbol"`
	Bought string      `json:"bought"`
	Sold   string      `json:"sold"`
	Paid   money.Cents `json:"paid_cents"`
	Got    money.Cents `json:"got_cents"`
	PnL    money.Cents `json:"pnl_cents"` // after trading costs
}

func newBook(rule string, capital money.Cents) *Book {
	return &Book{Rule: rule, Capital: capital, Cash: capital, Positions: []Position{}, Points: []Point{}, Trades: []Trade{}}
}

func (b *Book) clone() *Book {
	c := *b
	c.Positions, c.Points, c.Trades = slices.Clone(b.Positions), slices.Clone(b.Points), slices.Clone(b.Trades)
	if b.Pending != nil {
		q := *b.Pending
		q.Hold = slices.Clone(q.Hold)
		c.Pending = &q
	}
	return &c
}

func (b *Book) held() []string {
	out := make([]string, len(b.Positions))
	for i, x := range b.Positions {
		out[i] = x.Symbol
	}
	return out
}

// worth is cost, invested at the open of day since, at price now.
func worth(p *Panel, sym, since string, cost money.Cents, now float64) (money.Cents, error) {
	i, ok := p.index[since]
	if !ok || p.Opens[sym] == nil {
		return 0, fmt.Errorf("no price history for %s on %s", sym, since)
	}
	base := p.Opens[sym][i]
	if math.IsNaN(base) || math.IsNaN(now) {
		return 0, fmt.Errorf("no price for %s since %s", sym, since)
	}
	return money.Cents(math.Round(float64(cost) * now / base)), nil
}

// step processes day i of the panel: it carries out a decision made before
// that day's open, values the holdings at the close and, when decideAt is
// set, decides (at that time) what to hold from the next open on. After an
// error b is partly updated: callers work on a clone.
func (b *Book) step(p *Panel, i int, rule Rule, decideAt *time.Time) error {
	date := p.Dates[i]
	if b.Pending != nil {
		open, err := openTime(date)
		if err != nil {
			return err
		}
		if open.After(b.Pending.MadeAt) {
			if err := b.trade(p, i, rule.Slots); err != nil {
				return err
			}
		} else {
			b.Pending = nil
			b.Missed++
		}
	}
	total := b.Cash
	for k := range b.Positions {
		x := &b.Positions[k]
		if now := closeAt(p.Closes[x.Symbol], i); !math.IsNaN(now) { // otherwise it keeps its last value
			v, err := worth(p, x.Symbol, x.Since, x.Cost, now)
			if err != nil {
				return err
			}
			x.Value = v
		}
		total += x.Value
	}
	if b.BenchSince != "" {
		v, err := worth(p, Benchmark, b.BenchSince, b.BenchCost, closeAt(p.Closes[Benchmark], i))
		if err != nil {
			return err
		}
		b.Points = append(b.Points, Point{Date: date, Value: total, Benchmark: v, Invested: len(b.Positions) > 0})
	}
	b.LastDate = date
	if decideAt != nil {
		hold := rule.decide(p, i, b.held())
		if hold == nil {
			hold = []string{}
		}
		b.Pending = &Pending{SignalDate: date, MadeAt: decideAt.UTC(), Hold: hold}
	}
	return nil
}

// trade carries out the pending decision at the open of day i: sales first,
// then purchases of one slot each. Holdings that stay are left alone.
func (b *Book) trade(p *Panel, i, slots int) error {
	date, hold := p.Dates[i], b.Pending.Hold
	b.Pending = nil
	if b.BenchSince == "" {
		b.BenchSince, b.BenchCost = date, b.Capital-money.MulBpsUp(b.Capital, CostBps)
	}
	open := func(s string) float64 {
		if o := p.Opens[s]; o != nil {
			return o[i]
		}
		return math.NaN()
	}
	total := b.Cash
	var keep []Position
	for _, x := range b.Positions {
		px := open(x.Symbol)
		if math.IsNaN(px) { // did not trade this morning: keep it
			keep, total = append(keep, x), total+x.Value
			continue
		}
		v, err := worth(p, x.Symbol, x.Since, x.Cost, px)
		if err != nil {
			return err
		}
		x.Value = v
		if slices.Contains(hold, x.Symbol) {
			keep, total = append(keep, x), total+v
			continue
		}
		fee := money.MulBpsUp(v, CostBps)
		b.Cash, b.Costs, total = b.Cash+v-fee, b.Costs+fee, total+v-fee
		b.Trades = append(b.Trades, Trade{Symbol: x.Symbol, Bought: x.Since, Sold: date, Paid: x.Paid, Got: v - fee, PnL: v - fee - x.Paid})
	}
	b.Positions = append([]Position{}, keep...)
	for _, s := range hold {
		if len(b.Positions) >= slots {
			break
		}
		if slices.Contains(b.held(), s) || math.IsNaN(open(s)) {
			continue
		}
		pay := money.Min(b.Cash, total/money.Cents(slots))
		if pay <= 0 {
			break
		}
		fee := money.MulBpsUp(pay, CostBps)
		b.Cash, b.Costs = b.Cash-pay, b.Costs+fee
		b.Positions = append(b.Positions, Position{Symbol: s, Since: date, Cost: pay - fee, Paid: pay, Value: pay - fee})
	}
	return nil
}
