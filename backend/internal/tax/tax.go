// Package tax turns closed trades into a Form 8949-style realized gain
// report with estimated wash-sale adjustments. It is a planning aid for
// reconciling against the broker's 1099-B, which is authoritative; it is
// not tax advice.
package tax

import (
	"math"
	"sort"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// WashWindow is the wash-sale window on each side of a loss sale.
const WashWindow = 30 * 24 * time.Hour

// Row is one sale.
type Row struct {
	TradeID  int64        `json:"trade_id"`
	Symbol   string       `json:"symbol"`
	Qty      money.Shares `json:"qty"`
	Acquired time.Time    `json:"acquired"`
	Sold     time.Time    `json:"sold"`
	// Proceeds are net of selling fees; Basis is the purchase cost.
	Proceeds money.Cents `json:"proceeds_cents"`
	Basis    money.Cents `json:"basis_cents"`
	Gain     money.Cents `json:"gain_cents"` // Proceeds - Basis
	// LongTerm is true for lots held more than one year.
	LongTerm bool `json:"long_term"`
	// WashDisallowed is the estimated loss disallowed by a repurchase of
	// the same symbol within 30 days (code W on Form 8949).
	WashDisallowed money.Cents `json:"wash_disallowed_cents"`
	WashTradeIDs   []int64     `json:"wash_trade_ids,omitempty"`
}

// AdjustedGain is the gain after adding back a disallowed wash loss.
func (r Row) AdjustedGain() money.Cents { return r.Gain + r.WashDisallowed }

// Summary totals a report.
type Summary struct {
	Year           int         `json:"year"`
	Sales          int         `json:"sales"`
	Proceeds       money.Cents `json:"proceeds_cents"`
	Basis          money.Cents `json:"basis_cents"`
	Gain           money.Cents `json:"gain_cents"`
	WashSales      int         `json:"wash_sales"`
	WashDisallowed money.Cents `json:"wash_disallowed_cents"`
	ShortTermGain  money.Cents `json:"short_term_gain_cents"` // after wash adjustments
	LongTermGain   money.Cents `json:"long_term_gain_cents"`
}

// Report builds the rows for trades closed in year (in loc), oldest first.
// All trades are used to find repurchases across the year boundary.
func Report(trades []broker.Trade, year int, loc *time.Location) ([]Row, Summary) {
	if loc == nil {
		loc = time.UTC
	}
	sorted := append([]broker.Trade(nil), trades...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ClosedAt.Before(sorted[j].ClosedAt) })
	sum := Summary{Year: year}
	var rows []Row
	for _, t := range sorted {
		if t.ClosedAt.In(loc).Year() != year || t.Qty <= 0 {
			continue
		}
		basis := money.Cents(math.Round(t.EntryPrice * 100 * float64(t.Qty) / float64(money.ShareUnit)))
		r := Row{TradeID: t.ID, Symbol: t.Symbol, Qty: t.Qty, Acquired: t.OpenedAt, Sold: t.ClosedAt,
			Basis: basis, Proceeds: basis + t.NetPnL, Gain: t.NetPnL,
			LongTerm: t.ClosedAt.Sub(t.OpenedAt) > 365*24*time.Hour}
		if r.Gain < 0 {
			var replaced money.Shares
			for _, o := range sorted {
				if o.ID == t.ID || o.Symbol != t.Symbol {
					continue
				}
				d := o.OpenedAt.Sub(t.ClosedAt)
				if d < -WashWindow || d > WashWindow {
					continue
				}
				// A purchase before this lot was bought, that was also sold
				// before it, is not a replacement for it.
				if o.ClosedAt.Before(t.OpenedAt) {
					continue
				}
				replaced += o.Qty
				r.WashTradeIDs = append(r.WashTradeIDs, o.ID)
			}
			if replaced > 0 {
				loss := -r.Gain
				if replaced < t.Qty {
					loss = money.Prorate(loss, replaced, t.Qty)
				}
				r.WashDisallowed = loss
			}
		}
		rows = append(rows, r)
		sum.Sales++
		sum.Proceeds += r.Proceeds
		sum.Basis += r.Basis
		sum.Gain += r.Gain
		if r.WashDisallowed > 0 {
			sum.WashSales++
			sum.WashDisallowed += r.WashDisallowed
		}
		if r.LongTerm {
			sum.LongTermGain += r.AdjustedGain()
		} else {
			sum.ShortTermGain += r.AdjustedGain()
		}
	}
	return rows, sum
}
