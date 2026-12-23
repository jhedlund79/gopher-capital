package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/scoreboard"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

// shortRun is how many trading days an ended run needs to be on the
// scoreboard. Runs restarted after a day or two would only crowd it.
const shortRun = 5

// intradayCurve keeps the daily values of one saved backtest: its record is
// large and never changes.
type intradayCurve struct {
	mu     sync.Mutex
	id     string
	equity map[string]money.Cents // by exchange date
}

// Scoreboard compares every strategy with the S&P 500 (D-077). It only reads.
func (a *App) Scoreboard(ctx context.Context) (scoreboard.Board, error) {
	runs, leftOut, err := a.scoredRuns(ctx)
	if err != nil {
		return scoreboard.Board{}, err
	}
	tests, err := a.scoredTests(ctx)
	if err != nil {
		return scoreboard.Board{}, err
	}
	return scoreboard.Board{GeneratedAt: time.Now().UTC(), Benchmark: daily.Benchmark, MinReturns: scoreboard.MinReturns,
		Runs: scoreboard.NewSection(runs, leftOut), Tests: scoreboard.NewSection(tests, 0)}, nil
}

// scoredRuns are the runs that go or went forward day by day.
func (a *App) scoredRuns(ctx context.Context) (out []scoreboard.Entry, leftOut int, err error) {
	sessions, err := a.db.Insights().Sessions(ctx) // newest first
	if err != nil {
		return nil, 0, fmt.Errorf("trading runs: %w", err)
	}
	current := a.engine.SessionID(ctx)
	for _, x := range sessions {
		if x.EndedAt == nil && x.ID != current {
			continue
		}
		c, err := a.reports.RunCurve(ctx, x.ID)
		if err != nil {
			return nil, 0, fmt.Errorf("trading run: %w", err)
		}
		if x.EndedAt != nil && len(c.Points) < shortRun {
			leftOut++
			continue
		}
		e := scoreboard.Entry{ID: x.ID, Name: x.Name, Kind: "trading", Status: string(x.Status), Capital: float64(c.Capital), From: market.ExchangeDate(x.StartedAt)}
		if e.Name == "" {
			e.Name = "Trading run"
		}
		switch x.Status {
		case simulation.StatusCompleted:
			e.Status = "finished"
		case simulation.StatusAborted:
			e.Status = "stopped"
		}
		if x.EndedAt == nil && !x.Continuous {
			e.Ends = market.ExchangeDate(x.EndsAt)
		}
		for i, p := range c.Points {
			e.Points = append(e.Points, scoreboard.Point{Date: p.Date, Value: float64(p.Value), Benchmark: float64(p.Benchmark), DataCost: float64(c.DataCost[i])})
		}
		out = append(out, e)
	}
	add := func(e *scoreboard.Entry, date string, value, bench money.Cents) {
		if e.From == "" {
			e.From = date
		}
		e.Points = append(e.Points, scoreboard.Point{Date: date, Value: float64(value), Benchmark: float64(bench)})
	}
	status := func(active bool) string {
		if active {
			return "running"
		}
		return "stopped"
	}
	if a.invest != nil {
		for _, p := range a.invest.View().Portfolios {
			e := scoreboard.Entry{ID: fmt.Sprintf("portfolio-%d", p.ID), Name: p.Name, Kind: "portfolio", Status: "running", Ends: p.Ends, Capital: float64(p.Capital)}
			if p.Finished {
				e.Status, e.Ends = "finished", ""
			}
			for _, x := range p.Points {
				add(&e, x.Date, x.Value, x.Benchmark)
			}
			out = append(out, e)
		}
	}
	if p := a.daily.View().Paper; p != nil {
		e := scoreboard.Entry{ID: "daily", Name: "Daily strategy", Kind: "daily", Status: status(p.Active), Capital: float64(p.Capital)}
		if r, ok := daily.RuleByID(p.Rule); ok {
			e.Name = r.Name
		}
		for _, x := range p.Points {
			add(&e, x.Date, x.Value, x.Benchmark)
		}
		out = append(out, e)
	}
	if p := a.longterm.View().Portfolio; p != nil {
		e := scoreboard.Entry{ID: "longterm", Name: "Long-term picks", Kind: "longterm", Status: status(p.Active), Capital: float64(p.Capital)}
		for _, x := range p.Points {
			add(&e, x.Date, x.Value, x.Benchmark)
		}
		out = append(out, e)
	}
	return out, leftOut, nil
}

// scoredTests are the saved tests on past prices.
func (a *App) scoredTests(ctx context.Context) (out []scoreboard.Entry, err error) {
	if b := a.daily.View().Backtest; b != nil {
		if b.Intraday != nil {
			equity, err := a.intradayEquity(ctx, b.Intraday.RunID)
			if err != nil {
				return nil, err
			}
			out = append(out, intradayEntry(*b, equity))
		}
		for _, r := range b.Rules {
			e := scoreboard.Entry{ID: "test-" + r.ID, Name: r.Name, Kind: "daily", Status: "test", From: b.From, Capital: float64(b.Capital)}
			for i, p := range r.Curve { // same dates as the benchmark's
				if i < len(b.BenchCurve) {
					e.Points = append(e.Points, scoreboard.Point{Date: p.Date, Value: float64(p.Value), Benchmark: float64(b.BenchCurve[i].Value)})
				}
			}
			out = append(out, e)
		}
	}
	if b := a.longterm.View().Backtest; b != nil && len(b.Curve) > 1 {
		out = append(out, longtermEntry(*b))
	}
	return out, nil
}

func longtermEntry(b longterm.BacktestResult) scoreboard.Entry {
	first := b.Curve[0]
	e := scoreboard.Entry{ID: "test-longterm", Name: "Long-term picks", Kind: "longterm", Status: "test", From: first.Date, Capital: first.Strategy,
		Flattered: "Looks better than it was: it picks from today's large companies, which are the ones that did well."}
	for _, p := range b.Curve[1:] {
		e.Points = append(e.Points, scoreboard.Point{Date: p.Date, Value: p.Strategy, Benchmark: p.Benchmark * first.Strategy / first.Benchmark})
	}
	return e
}

// intradayEntry lines the current strategy's backtest up with the weekly
// benchmark values of the daily backtest. Start and end are exact; the weeks
// in between only serve to measure luck and count from the last weekly value
// before the start.
func intradayEntry(b daily.Backtest, equity map[string]money.Cents) scoreboard.Entry {
	in := *b.Intraday
	e := scoreboard.Entry{ID: "test-trading", Name: "Current trading strategy", Kind: "trading", Status: "test", From: in.From, Capital: float64(in.Capital)}
	end := scoreboard.Point{Date: in.To, Value: float64(in.Capital + in.NetPnL), DataCost: float64(in.DataCost)}
	from, err1 := time.Parse(time.DateOnly, in.From)
	to, err2 := time.Parse(time.DateOnly, in.To)
	if in.Benchmark == nil || err1 != nil || err2 != nil {
		e.Points = []scoreboard.Point{end}
		return e
	}
	end.Benchmark = e.Capital * (1 + *in.Benchmark)
	base := 0.0
	for _, p := range b.BenchCurve {
		if p.Date < in.From {
			base = float64(p.Value)
			continue
		}
		v, ok := equity[p.Date]
		at, err := time.Parse(time.DateOnly, p.Date)
		if p.Date >= in.To || base <= 0 || !ok || err != nil {
			continue
		}
		part := (at.Sub(from).Hours() + 24) / (to.Sub(from).Hours() + 24)
		e.Points = append(e.Points, scoreboard.Point{Date: p.Date, Value: float64(v), Benchmark: e.Capital * float64(p.Value) / base, DataCost: end.DataCost * part})
	}
	e.Points = append(e.Points, end)
	return e
}

// intradayEquity is the value of a saved backtest at the end of each day, or
// nil when it has been deleted.
func (a *App) intradayEquity(ctx context.Context, id string) (map[string]money.Cents, error) {
	c := &a.scoreCurve
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.id == id {
		return c.equity, nil
	}
	raw, err := a.db.Backtests().Get(ctx, id)
	if errors.Is(err, storage.ErrBacktestNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("saved backtest: %w", err)
	}
	var run struct {
		Equity []backtest.EquityPoint `json:"equity"`
	}
	if err := json.Unmarshal(raw, &run); err != nil {
		return nil, fmt.Errorf("saved backtest: %w", err)
	}
	equity := map[string]money.Cents{}
	for _, p := range run.Equity { // oldest first
		equity[market.ExchangeDate(p.Time)] = p.Equity
	}
	c.id, c.equity = id, equity
	return equity, nil
}
