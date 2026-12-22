package reports

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/simulation"
)

// Monthly is the report of one calendar month (D-068): the trading run and
// the paper portfolios, each next to its benchmark. The company stock tracker is left
// out on purpose, because the text goes through a public push service.
type Monthly struct {
	Month       string         `json:"month"` // YYYY-MM
	Complete    bool           `json:"complete"`
	GeneratedAt time.Time      `json:"generated_at"`
	Trading     *MonthTrading  `json:"trading,omitempty"`
	Longterm    *MonthHoldings `json:"longterm,omitempty"`
	Daily       *MonthHoldings `json:"daily,omitempty"`
	RealMoney   bool           `json:"real_money"` // the live broker was armed in this month
	Title       string         `json:"title"`
	Text        string         `json:"text"` // what goes to the phone
}

// MonthTrading is the trading within the month, usually one run. The profit already has
// spread, slippage and fees in it; DataCost comes on top.
type MonthTrading struct {
	SessionID   string      `json:"session_id"` // the newest run
	Runs        int         `json:"runs"`       // in this month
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
	Against   string      `json:"against"` // the benchmark's ticker
	// Partial: the days after To were not valued yet.
	Partial bool `json:"partial,omitempty"`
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
func HoldingsMonth(name, against string, pts []ValuePoint, capital money.Cents, month string) *MonthHoldings {
	v0, b0 := capital, capital
	var out *MonthHoldings
	for _, p := range pts {
		switch m := p.Date[:7]; {
		case m < month:
			v0, b0 = p.Value, p.Benchmark
		case m == month && v0 > 0 && b0 > 0:
			if out == nil {
				out = &MonthHoldings{Name: name, Against: against, From: p.Date}
			}
			out.To, out.Value = p.Date, p.Value
			out.Return, out.Benchmark = float64(p.Value)/float64(v0)-1, float64(p.Benchmark)/float64(b0)-1
		}
	}
	return out
}

// MonthTrading adds up every run with trading days in the month, or returns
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
	ss = slices.Clone(ss)
	slices.SortStableFunc(ss, func(a, b simulation.Session) int { return a.StartedAt.Compare(b.StartedAt) })
	var out *MonthTrading
	for _, x := range ss {
		if !x.StartedAt.Before(end) || x.EndedAt != nil && x.EndedAt.Before(start) {
			continue
		}
		m, err := s.runMonth(ctx, x.ID, month, start, end)
		if err != nil {
			return nil, err
		}
		if m == nil {
			continue
		}
		if out != nil {
			m.join(*out)
		}
		out = m
	}
	return out, nil
}

// join puts an earlier run in front of m. Returns follow each other.
func (m *MonthTrading) join(first MonthTrading) {
	m.Runs += first.Runs
	m.From, m.StartEquity = first.From, first.StartEquity
	m.PnL, m.Trades, m.Wins, m.DataCost = m.PnL+first.PnL, m.Trades+first.Trades, m.Wins+first.Wins, m.DataCost+first.DataCost
	m.Return = (1+first.Return)*(1+m.Return) - 1
	if m.Benchmark != nil && first.Benchmark != nil {
		b := (1+*first.Benchmark)*(1+*m.Benchmark) - 1
		m.Benchmark = &b
	} else {
		m.Benchmark = nil
	}
}

// runMonth is one run's part of the month, or nil without trading days in it.
func (s *Service) runMonth(ctx context.Context, id, month string, start, end time.Time) (*MonthTrading, error) {
	sess, st, err := s.Performance(ctx, id)
	if err != nil {
		return nil, err
	}
	var m *MonthTrading
	for _, d := range st.Days {
		if !strings.HasPrefix(d.Date, month) {
			continue
		}
		if m == nil {
			m = &MonthTrading{SessionID: id, Runs: 1, From: d.Date, StartEquity: d.StartEquity}
		}
		m.To, m.EndEquity = d.Date, d.EndEquity
		m.Trades, m.Wins = m.Trades+d.Trades, m.Wins+d.Wins
	}
	if m == nil {
		return nil, nil
	}
	m.PnL = m.EndEquity - m.StartEquity
	if m.StartEquity > 0 {
		m.Return = float64(m.PnL) / float64(m.StartEquity)
	}
	from, to := maxTime(start, sess.StartedAt), end
	if sess.EndedAt != nil {
		to = minTime(to, *sess.EndedAt)
	}
	m.DataCost = money.Cents(math.Round(float64(DataShare(s.dataCost, sess.StartingCapital)) * to.Sub(from).Hours() / 24 / daysPerMonth))
	pnl, err := s.benchmarkPnL(ctx, sess.Feed, from, to, sess.StartedAt.Before(start), m.StartEquity)
	if err != nil {
		return nil, err
	}
	if pnl != nil && m.StartEquity > 0 {
		r := float64(*pnl) / float64(m.StartEquity)
		m.Benchmark = &r
	}
	return m, nil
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
		name := "Trading run"
		if t.Runs > 1 {
			name = fmt.Sprintf("%d trading runs", t.Runs)
		}
		l := name + fmt.Sprintf(": %s (%s), %d trades, %d won.", signedCents(t.PnL), signedPct(t.Return), t.Trades, t.Wins)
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
			l := fmt.Sprintf("%s: %s, now %s. %s %s.", h.Name, signedPct(h.Return), h.Value, h.Against, signedPct(h.Benchmark))
			if h.Partial {
				l += " Only through " + h.To + "."
			}
			lines = append(lines, l)
		}
	}
	note := "Virtual money. "
	if m.RealMoney && m.Trading != nil {
		note = "Real money was switched on for the trading run this month"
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
