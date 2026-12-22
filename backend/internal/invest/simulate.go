package invest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/longterm"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// Year is one calendar year of a simulation (the first and last are partial).
type Year struct {
	Label     string  `json:"label"`
	Return    float64 `json:"return"`
	Benchmark float64 `json:"benchmark"`
}

// Simulation is what a mix would have done in the past.
type Simulation struct {
	From           string         `json:"from"`
	To             string         `json:"to"`
	Capital        money.Cents    `json:"capital_cents"`
	Final          money.Cents    `json:"final_cents"`
	BenchmarkFinal money.Cents    `json:"benchmark_final_cents"`
	Stats          longterm.Stats `json:"stats"`
	BenchmarkStats longterm.Stats `json:"benchmark_stats"`
	Years          []Year         `json:"years"`
	Curve          []Point        `json:"curve"` // weekly
	Costs          money.Cents    `json:"costs_cents"`
	Note           string         `json:"note,omitempty"`
}

// minSimulated is the shortest useful simulation, in trading days.
const minSimulated = 60

// Simulate buys the mix on the first day all its stocks have prices and
// follows it to today, with the same ledger as the paper portfolios.
func (s *Service) Simulate(ctx context.Context, targets []Target, rebalance string, years int) (*Simulation, error) {
	if s.o.Data == nil {
		return nil, ErrUnavailable
	}
	targets, err := cleanTargets(targets)
	if err != nil {
		return nil, err
	}
	if err := checkRebalance(rebalance); err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, input("pick at least one stock")
	}
	if years < 1 || years > 10 {
		return nil, input("the period must be 1 to 10 years")
	}
	if !s.simulating.TryLock() {
		return nil, ErrBusy
	}
	defer s.simulating.Unlock()
	symbols := []string{Benchmark}
	for _, t := range targets {
		if t.Symbol != Benchmark {
			symbols = append(symbols, t.Symbol)
		}
	}
	now := s.o.Now()
	bars, _, _, err := s.o.Data.AdjustedDailyClosed(ctx, symbols, now.AddDate(-years, 0, 0), now)
	if err != nil {
		return nil, fmt.Errorf("daily prices: %w", err)
	}
	return simulate(bars, targets, rebalance)
}

func simulate(bars map[string][]market.Bar, targets []Target, rebalance string) (*Simulation, error) {
	px, err := buildPanel(bars)
	if err != nil {
		return nil, err
	}
	start, youngest := 0, ""
	for _, t := range targets {
		first := -1
		for i, c := range px.closes[t.Symbol] {
			if !math.IsNaN(c) {
				first = i
				break
			}
		}
		if first < 0 {
			return nil, input("no prices for " + t.Symbol + ". Check the ticker")
		}
		if first > start {
			start, youngest = first, t.Symbol
		}
	}
	if len(px.dates)-start < minSimulated {
		return nil, input(youngest + " has too few days of prices for a look back")
	}
	// Every stock must trade on the first day, or the mix starts incomplete.
	for ; start < len(px.dates); start++ {
		complete := true
		for _, t := range targets {
			complete = complete && !math.IsNaN(px.closes[t.Symbol][start])
		}
		if complete {
			break
		}
	}
	if len(px.dates)-start < minSimulated {
		return nil, input("these stocks have too few days of prices in common for a look back")
	}
	closing := func(date string) time.Time {
		d, _ := time.ParseInLocation(time.DateOnly, date, market.Exchange)
		return d.Add(16 * time.Hour)
	}
	const capital = money.Cents(1_000_000)
	p := newPortfolio("", capital, targets, rebalance, closing(px.dates[start]).Add(-time.Hour))
	if err := p.advance(px, closing); err != nil {
		return nil, err
	}
	if len(p.Points) == 0 {
		return nil, errors.New("nothing could be bought")
	}
	own, bench := p.curves()
	span := closing(px.dates[len(px.dates)-1]).Sub(p.CreatedAt).Hours() / 24 / 365.25
	last := p.Points[len(p.Points)-1]
	out := &Simulation{From: p.Points[0].Date, To: last.Date, Capital: capital, Final: last.Value, BenchmarkFinal: last.Benchmark,
		Stats: longterm.CurveStats(own, span), BenchmarkStats: longterm.CurveStats(bench, span), Costs: p.Costs}
	v0, b0 := capital, capital
	for i, x := range p.Points {
		if i%5 == 0 || i == len(p.Points)-1 {
			out.Curve = append(out.Curve, x)
		}
		if i+1 < len(p.Points) && p.Points[i+1].Date[:4] == x.Date[:4] {
			continue
		}
		out.Years = append(out.Years, Year{Label: x.Date[:4], Return: float64(x.Value)/float64(v0) - 1, Benchmark: float64(x.Benchmark)/float64(b0) - 1})
		v0, b0 = x.Value, x.Benchmark
	}
	if youngest != "" && start > 5 {
		out.Note = fmt.Sprintf("Starts on %s, because %s has no earlier prices.", out.From, youngest)
	}
	return out, nil
}
