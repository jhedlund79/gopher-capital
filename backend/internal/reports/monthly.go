package reports

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/simulation"
)

// Monthly is the report of one calendar month (D-068): the trading run and
// the paper portfolios, each next to SPY. The company stock tracker is left
// out on purpose, because the text goes through a public push service.
type Monthly struct {
	Month       string         `json:"month"` // YYYY-MM
	Complete    bool           `json:"complete"`
	GeneratedAt time.Time      `json:"generated_at"`
	Trading     *MonthTrading  `json:"trading,omitempty"`
	Longterm    *MonthHoldings `json:"longterm,omitempty"`
	Daily       *MonthHoldings `json:"daily,omitempty"`
	RealMoney   bool           `json:"real_money"` // the live broker is on, so the trading run may not be virtual
	Title       string         `json:"title"`
	Text        string         `json:"text"` // what goes to the phone
}

// MonthTrading is the trading run within the month. The profit already has
// spread, slippage and fees in it; DataCost comes on top.
type MonthTrading struct {
	SessionID   string      `json:"session_id"`
	From        string      `json:"from"`
	To          string      `json:"to"`
	StartEquity money.Cents `json:"start_equity_cents"`
	EndEquity   money.Cents `json:"end_equity_cents"`
	PnL         money.Cents `json:"pnl_cents"`
	Return      float64     `json:"return"`
	Trades      int         `json:"trades"`
	Wins        int         `json:"wins"`
	DataCost    money.Cents `json:"data_cost_cents"`
	Benchmark   *float64    `json:"benchmark,omitempty"`
}

// MonthHoldings is a paper portfolio within the month.
type MonthHoldings struct {
	Name      string      `json:"name"`
	From      string      `json:"from"`
	To        string      `json:"to"`
	Value     money.Cents `json:"value_cents"`
	Return    float64     `json:"return"`
	Benchmark float64     `json:"benchmark"`
}

// ValuePoint is a paper portfolio's value after one trading day.
type ValuePoint struct {
	Date             string
	Value, Benchmark money.Cents
}

// monthBounds returns the start of the month and of the next one, New York.
func monthBounds(month string) (time.Time, time.Time, error) {
	from, err := time.ParseInLocation("2006-01", month, market.Exchange)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("bad month %q", month)
	}
	return from, from.AddDate(0, 1, 0), nil
}

// HoldingsMonth works out a portfolio's month from its daily values, or nil
// when it has none in that month. The month starts from the last value of
// the month before, or from the capital in the first month.
func HoldingsMonth(name string, pts []ValuePoint, capital money.Cents, month string) *MonthHoldings {
	v0, b0 := capital, capital
	var out *MonthHoldings
	for _, p := range pts {
		switch m := p.Date[:7]; {
		case m < month:
			v0, b0 = p.Value, p.Benchmark
		case m == month && v0 > 0 && b0 > 0:
			if out == nil {
				out = &MonthHoldings{Name: name, From: p.Date}
			}
			out.To, out.Value = p.Date, p.Value
			out.Return, out.Benchmark = float64(p.Value)/float64(v0)-1, float64(p.Benchmark)/float64(b0)-1
		}
	}
	return out
}

// MonthTrading works out the latest run with trading days in the month, or
// nil when there is none.
func (s *Service) MonthTrading(ctx context.Context, month string) (*MonthTrading, error) {
	start, end, err := monthBounds(month)
	if err != nil {
		return nil, err
	}
	if now := s.now(); end.After(now) {
		end = now
	}
	ss, err := s.d.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	var best *MonthTrading
	var bestSession simulation.Session
	for _, x := range ss {
		if !x.StartedAt.Before(end) || x.EndedAt != nil && x.EndedAt.Before(start) || best != nil && x.StartedAt.Before(bestSession.StartedAt) {
			continue
		}
		sess, st, err := s.Performance(ctx, x.ID)
		if err != nil {
			return nil, err
		}
		var m *MonthTrading
		for _, d := range st.Days {
			if !strings.HasPrefix(d.Date, month) {
				continue
			}
			if m == nil {
				m = &MonthTrading{SessionID: x.ID, From: d.Date, StartEquity: d.StartEquity}
			}
			m.To, m.EndEquity = d.Date, d.EndEquity
			m.Trades, m.Wins = m.Trades+d.Trades, m.Wins+d.Wins
		}
		if m != nil {
			best, bestSession = m, sess
		}
	}
	if best == nil {
		return nil, nil
	}
	best.PnL = best.EndEquity - best.StartEquity
	if best.StartEquity > 0 {
		best.Return = float64(best.PnL) / float64(best.StartEquity)
	}
	from, to := maxTime(start, bestSession.StartedAt), end
	if bestSession.EndedAt != nil {
		to = minTime(to, *bestSession.EndedAt)
	}
	best.DataCost = money.Cents(math.Round(float64(DataShare(s.dataCost, bestSession.StartingCapital)) * to.Sub(from).Hours() / 24 / daysPerMonth))
	pnl, err := s.benchmarkPnL(ctx, bestSession.Feed, from, to, best.StartEquity)
	if err != nil {
		return nil, err
	}
	if pnl != nil && best.StartEquity > 0 {
		r := float64(*pnl) / float64(best.StartEquity)
		best.Benchmark = &r
	}
	return best, nil
}

// Compose fills in the title and the text. It returns false when there is
// nothing to report.
func (m *Monthly) Compose() bool {
	start, _, err := monthBounds(m.Month)
	if err != nil || m.Trading == nil && m.Longterm == nil && m.Daily == nil {
		return false
	}
	m.Title = start.Format("January 2006") + " report"
	if !m.Complete {
		m.Title = start.Format("January 2006") + " so far"
	}
	var lines []string
	if t := m.Trading; t != nil {
		l := fmt.Sprintf("Trading run: %s (%s), %d trades, %d won.", signedCents(t.PnL), signedPct(t.Return), t.Trades, t.Wins)
		if t.Benchmark != nil {
			l += fmt.Sprintf(" SPY %s.", signedPct(*t.Benchmark))
		}
		if t.DataCost > 0 {
			l += fmt.Sprintf(" After %s of market data: %s.", t.DataCost, signedCents(t.PnL-t.DataCost))
		}
		lines = append(lines, l)
	}
	for _, h := range []*MonthHoldings{m.Longterm, m.Daily} {
		if h != nil {
			lines = append(lines, fmt.Sprintf("%s: %s, now %s. SPY %s.", h.Name, signedPct(h.Return), h.Value, signedPct(h.Benchmark)))
		}
	}
	note := "Virtual money. "
	if m.RealMoney && m.Trading != nil {
		note = "The trading run is on the live account"
		if m.Longterm != nil || m.Daily != nil {
			note += "; the rest is virtual money"
		}
		note += ". "
	}
	lines = append(lines, note+"One month says little about whether a strategy works.")
	m.Text = strings.Join(lines, "\n")
	return true
}

func signedCents(c money.Cents) string {
	if c > 0 {
		return "+" + c.String()
	}
	return c.String()
}

func signedPct(x float64) string {
	x = math.Round(x*1000) / 10
	if x == 0 {
		x = 0 // no "-0.0"
	}
	return fmt.Sprintf("%+.1f%%", x)
}
