// Package reports assembles what the dashboard shows about a simulation
// session beyond the live book: performance statistics, daily summaries,
// the per-trade journal and the final 30-day report (PROJECT.md §13).
package reports

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/performance"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Data is everything the reports read. The app adapts its stores to it.
type Data interface {
	Sessions(ctx context.Context) ([]simulation.Session, error)
	Session(ctx context.Context, id string) (simulation.Session, bool, error)
	AccountForSession(ctx context.Context, sessionID string) (broker.Account, error)
	AllTrades(ctx context.Context, accountID string) ([]broker.Trade, error)
	AllFills(ctx context.Context, accountID string) ([]broker.Fill, error)
	Snapshots(ctx context.Context, accountID string, since time.Time, limit int) ([]simulation.Snapshot, error)
	RiskEventsBetween(ctx context.Context, sessionID string, from, to time.Time) ([]simulation.RiskEvent, error)
	Trade(ctx context.Context, id int64) (broker.Trade, error)
	Order(ctx context.Context, id string) (broker.Order, error)
	FillsForOrders(ctx context.Context, ids ...string) ([]broker.Fill, error)
	RiskEventsForSignal(ctx context.Context, uid string) ([]simulation.RiskEvent, error)
	SignalByUID(ctx context.Context, uid string) (strategy.Signal, error)
	SignalsSince(ctx context.Context, since time.Time) ([]strategy.Signal, error)
	AnalysisForSignal(ctx context.Context, uid string) (ai.Analysis, bool, error)
	AnalysesSince(ctx context.Context, since time.Time) ([]ai.Analysis, error)
	StoredBars(ctx context.Context, symbol string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error)
	StoredBarsFeed(ctx context.Context, feed market.Feed, symbol string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error)
	SaveReport(ctx context.Context, id, sessionID, kind, period string, body any, now time.Time) error
}

// Live provides the current valuation of the active session (optional).
type Live interface {
	SessionID(ctx context.Context) string
	Status(ctx context.Context) (simulation.View, error)
}

// Baseline runs the same strategy without AI over a date range (a
// backtest) so the final report can compare AI-gated and strategy-only
// results. Optional.
type Baseline func(ctx context.Context, from, to string, symbols []string) (*BaselineResult, error)

// BaselineResult is the strategy-only comparison.
type BaselineResult struct {
	BacktestID   string      `json:"backtest_id"`
	NetPnL       money.Cents `json:"net_pnl_cents"`
	ReturnPct    float64     `json:"return_pct"`
	Trades       int         `json:"trades"`
	WinRate      float64     `json:"win_rate"`
	ProfitFactor float64     `json:"profit_factor"`
	MaxDrawdown  money.Cents `json:"max_drawdown_cents"`
	Note         string      `json:"note"`
}

// Service builds reports.
type Service struct {
	d         Data
	live      Live
	baseline  Baseline
	timeframe market.Timeframe
	now       func() time.Time
	dataCost  money.Cents // monthly market-data subscription (profit check)
}

// New builds a Service.
func New(d Data, live Live, baseline Baseline, tf market.Timeframe) *Service {
	return &Service{d: d, live: live, baseline: baseline, timeframe: tf, now: time.Now}
}

// ErrNoSession means there is no session to report on.
var ErrNoSession = errors.New("no simulation session yet")

// resolve returns the requested session ("" = active or latest).
func (s *Service) resolve(ctx context.Context, id string) (simulation.Session, broker.Account, error) {
	if id == "" && s.live != nil {
		id = s.live.SessionID(ctx)
	}
	if id == "" {
		ss, err := s.d.Sessions(ctx)
		if err != nil {
			return simulation.Session{}, broker.Account{}, err
		}
		if len(ss) == 0 {
			return simulation.Session{}, broker.Account{}, ErrNoSession
		}
		id = ss[0].ID
	}
	sess, ok, err := s.d.Session(ctx, id)
	if err != nil {
		return sess, broker.Account{}, err
	}
	if !ok {
		return sess, broker.Account{}, ErrNoSession
	}
	acct, err := s.d.AccountForSession(ctx, id)
	return sess, acct, err
}

// Performance computes statistics for a session.
func (s *Service) Performance(ctx context.Context, sessionID string) (simulation.Session, performance.Stats, error) {
	sess, acct, err := s.resolve(ctx, sessionID)
	if err != nil {
		return sess, performance.Stats{}, err
	}
	trades, err := s.d.AllTrades(ctx, acct.ID)
	if err != nil {
		return sess, performance.Stats{}, err
	}
	fills, err := s.d.AllFills(ctx, acct.ID)
	if err != nil {
		return sess, performance.Stats{}, err
	}
	snaps, err := s.d.Snapshots(ctx, acct.ID, time.Time{}, 100_000)
	if err != nil {
		return sess, performance.Stats{}, err
	}
	in := performance.Input{StartingCapital: acct.StartingCash, Trades: trades, Fills: fills, Now: s.now()}
	for _, sn := range snaps {
		in.Equity = append(in.Equity, performance.EquityPoint{Time: sn.TakenAt, Equity: sn.Equity})
	}
	if s.live != nil && s.live.SessionID(ctx) == sess.ID && (sess.Status == simulation.StatusRunning || sess.Status == simulation.StatusPaused) {
		if v, err := s.live.Status(ctx); err == nil && v.Valuation != nil {
			in.CurrentEquity = v.Valuation.Equity
		}
	}
	return sess, performance.Compute(in), nil
}

// Journal is everything known about one closed trade.
type Journal struct {
	Trade       broker.Trade           `json:"trade"`
	EntryOrder  *broker.Order          `json:"entry_order,omitempty"`
	ExitOrder   *broker.Order          `json:"exit_order,omitempty"`
	Fills       []broker.Fill          `json:"fills"`
	Signal      *strategy.Signal       `json:"signal,omitempty"`
	Analysis    *ai.Analysis           `json:"analysis,omitempty"`
	RiskEvents  []simulation.RiskEvent `json:"risk_events"`
	Bars        []market.Bar           `json:"bars"`
	HoldMinutes float64                `json:"hold_minutes"`
	ReturnPct   float64                `json:"return_pct"` // net P&L / entry value
	RMultiple   float64                `json:"r_multiple"` // net P&L / initial risk (0 when unknown)
	Notes       []string               `json:"notes"`
}

// TradeJournal assembles the journal for a trade.
func (s *Service) TradeJournal(ctx context.Context, id int64) (Journal, error) {
	t, err := s.d.Trade(ctx, id)
	if err != nil {
		return Journal{}, err
	}
	j := Journal{Trade: t, Fills: []broker.Fill{}, RiskEvents: []simulation.RiskEvent{}, Bars: []market.Bar{}, Notes: []string{}}
	j.HoldMinutes = t.ClosedAt.Sub(t.OpenedAt).Minutes()
	if entry := t.EntryPrice * t.Qty.Float(); entry > 0 {
		j.ReturnPct = float64(t.NetPnL) / (entry * 100) * 100
	}
	if o, err := s.d.Order(ctx, t.EntryOrderID); err == nil {
		j.EntryOrder = &o
		if o.Stop > 0 {
			if risk := money.ValueUp(money.Nearest(t.EntryPrice)-o.Stop, t.Qty); risk > 0 {
				j.RMultiple = float64(t.NetPnL) / float64(risk)
			}
		}
	}
	if o, err := s.d.Order(ctx, t.ExitOrderID); err == nil {
		j.ExitOrder = &o
	}
	if j.Fills, err = s.d.FillsForOrders(ctx, t.EntryOrderID, t.ExitOrderID); err != nil {
		return j, err
	}
	for _, f := range j.Fills {
		if f.PriceSource != "quote" {
			j.Notes = append(j.Notes, fmt.Sprintf("%s fill priced from %s (no fresh quote)", f.Side, f.PriceSource))
		}
	}
	if j.EntryOrder != nil && j.EntryOrder.SignalUID != "" {
		uid := j.EntryOrder.SignalUID
		if sig, err := s.d.SignalByUID(ctx, uid); err == nil {
			j.Signal = &sig
		}
		if an, ok, err := s.d.AnalysisForSignal(ctx, uid); err == nil && ok {
			j.Analysis = &an
		}
		if evs, err := s.d.RiskEventsForSignal(ctx, uid); err == nil {
			j.RiskEvents = evs
		}
	} else {
		j.Notes = append(j.Notes, "entry order has no linked signal")
	}
	// Bars: from 30 minutes before entry to 30 minutes after exit, at least
	// the whole session when it was a short trade.
	from, to := t.OpenedAt.Add(-45*time.Minute), t.ClosedAt.Add(30*time.Minute)
	if bars, err := s.d.StoredBars(ctx, t.Symbol, s.timeframe, from, to); err == nil {
		j.Bars = bars
	}
	if len(j.Bars) == 0 {
		j.Notes = append(j.Notes, "no stored bars for this period")
	}
	return j, nil
}

// Daily is the summary for one exchange date.
type Daily struct {
	SessionID   string                 `json:"session_id"`
	Date        string                 `json:"date"`
	Day         performance.Day        `json:"day"`
	CumPnL      money.Cents            `json:"cumulative_pnl_cents"`
	Trades      []broker.Trade         `json:"trades"`
	Signals     int                    `json:"signals"`
	AIVetoes    int                    `json:"ai_vetoes"`
	RiskRejects int                    `json:"risk_rejections"`
	Halted      bool                   `json:"halted"`
	RiskEvents  []simulation.RiskEvent `json:"risk_events"`
	Headline    string                 `json:"headline"`
	GeneratedAt time.Time              `json:"generated_at"`
}

// DailySummaries builds a summary per traded date of a session (newest first).
func (s *Service) DailySummaries(ctx context.Context, sessionID string) (simulation.Session, []Daily, error) {
	sess, st, err := s.Performance(ctx, sessionID)
	if err != nil {
		return sess, nil, err
	}
	acct, err := s.d.AccountForSession(ctx, sess.ID)
	if err != nil {
		return sess, nil, err
	}
	trades, err := s.d.AllTrades(ctx, acct.ID)
	if err != nil {
		return sess, nil, err
	}
	sigs, err := s.d.SignalsSince(ctx, sess.StartedAt)
	if err != nil {
		return sess, nil, err
	}
	evs, err := s.d.RiskEventsBetween(ctx, sess.ID, sess.StartedAt, s.now().Add(time.Hour))
	if err != nil {
		return sess, nil, err
	}
	out := make([]Daily, 0, len(st.Days))
	cum := money.Cents(0)
	for _, d := range st.Days {
		cum += d.PnL
		dl := Daily{SessionID: sess.ID, Date: d.Date, Day: d, CumPnL: cum, Trades: []broker.Trade{}, RiskEvents: []simulation.RiskEvent{}, GeneratedAt: s.now().UTC()}
		for _, t := range trades {
			if performance.ExchangeDate(t.ClosedAt) == d.Date {
				dl.Trades = append(dl.Trades, t)
			}
		}
		for _, sg := range sigs {
			if performance.ExchangeDate(sg.GeneratedAt) != d.Date || sg.Action != strategy.ActionEnterLong {
				continue
			}
			dl.Signals++
		}
		for _, e := range evs {
			if performance.ExchangeDate(e.OccurredAt) != d.Date {
				continue
			}
			dl.RiskEvents = append(dl.RiskEvents, e)
			switch {
			case e.Kind == "daily_loss_halt":
				dl.Halted = true
			case e.Kind == "entry_rejected" && strings.HasPrefix(e.Message, "ai_gate"):
				dl.AIVetoes++
			case e.Kind == "entry_rejected":
				dl.RiskRejects++
			}
		}
		dl.Headline = headline(dl)
		out = append(out, dl)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return sess, out, nil
}

func headline(d Daily) string {
	var b strings.Builder
	switch {
	case d.Day.Trades == 0 && d.Day.PnL == 0:
		b.WriteString("No trades")
	default:
		fmt.Fprintf(&b, "%s %s (%+.2f%%) on %d trade", sign(d.Day.PnL), abs(d.Day.PnL), d.Day.ReturnPct, d.Day.Trades)
		if d.Day.Trades != 1 {
			b.WriteString("s")
		}
		if d.Day.Trades > 0 {
			fmt.Fprintf(&b, ", %d won", d.Day.Wins)
		}
	}
	if d.Halted {
		b.WriteString("; daily loss limit halted trading")
	}
	return b.String()
}

func sign(c money.Cents) string {
	if c < 0 {
		return "Down"
	}
	return "Up"
}

func abs(c money.Cents) string {
	if c < 0 {
		c = -c
	}
	return c.String()
}

// SaveDaily stores the summary of each date of the session (idempotent).
func (s *Service) SaveDaily(ctx context.Context, sessionID string) (int, error) {
	sess, days, err := s.DailySummaries(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	for _, d := range days {
		if err := s.d.SaveReport(ctx, "rpt_"+sess.ID+"_"+d.Date, sess.ID, "daily", d.Date, d, s.now()); err != nil {
			return 0, err
		}
	}
	return len(days), nil
}
