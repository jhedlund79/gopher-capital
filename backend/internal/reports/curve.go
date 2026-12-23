package reports

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

// RunCurve is a trading run's value at the end of each trading day, next to
// the same money in the benchmark (D-077).
type RunCurve struct {
	Session simulation.Session
	Capital money.Cents
	Points  []ValuePoint // Benchmark is 0 when its prices are not stored
	// DataCost is this run's share of the market-data cost so far, one for
	// each point. Value does not have it taken off.
	DataCost []money.Cents
}

// RunCurve builds the curve of one run. Like the profit check it starts the
// benchmark at the first stored price of the run, dividends left out.
func (s *Service) RunCurve(ctx context.Context, id string) (RunCurve, error) {
	sess, st, err := s.Performance(ctx, id)
	if err != nil {
		return RunCurve{}, err
	}
	end := s.now()
	if sess.EndedAt != nil {
		end = *sess.EndedAt
	}
	bench, err := s.benchmarkDays(ctx, sess.Feed, sess.StartedAt, end, st.StartingCapital)
	if err != nil {
		return RunCurve{}, err
	}
	c := RunCurve{Session: sess, Capital: st.StartingCapital}
	monthly := DataShare(s.dataCost, st.StartingCapital)
	for _, d := range st.Days {
		b, ok := bench[d.Date]
		if !ok && bench != nil { // a value from a day without trading
			continue
		}
		at := end
		if day, err := time.ParseInLocation(time.DateOnly, d.Date, market.Exchange); err == nil {
			at = maxTime(minTime(day.Add(16*time.Hour), end), sess.StartedAt)
		}
		c.Points = append(c.Points, ValuePoint{Date: d.Date, Value: d.EndEquity, Benchmark: b})
		c.DataCost = append(c.DataCost, money.Cents(math.Ceil(float64(monthly)*at.Sub(sess.StartedAt).Hours()/24/daysPerMonth)))
	}
	return c, nil
}

// benchmarkDays is what capital held in the benchmark from the first stored
// price after from is worth at the end of each day, or nil when no feed covers
// the run's start and end.
func (s *Service) benchmarkDays(ctx context.Context, runFeed string, from, to time.Time, capital money.Cents) (map[string]money.Cents, error) {
	const reach = 5 * 24 * time.Hour
	var tried []market.Feed
	for _, f := range []market.Feed{market.Feed(runFeed), market.FeedSIP, market.FeedIEX} {
		if f == "" || slices.Contains(tried, f) {
			continue
		}
		tried = append(tried, f)
		bars, err := s.d.StoredBarsFeed(ctx, f, ProfitBenchmark, s.timeframe, from, to)
		if err != nil {
			return nil, err
		}
		if len(bars) == 0 || bars[0].Open <= 0 || bars[0].Start.Sub(from) > reach || to.Sub(bars[len(bars)-1].Start) > reach {
			continue
		}
		out := map[string]money.Cents{}
		for _, b := range bars { // oldest first: the last of a day stays
			out[market.ExchangeDate(b.Start)] = money.Cents(math.Round(float64(capital) * b.Close / bars[0].Open))
		}
		return out, nil
	}
	return nil, nil
}
