package reports

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Profit check (D-061): did a finished forward run make money after every
// cost, and more than simply holding SPY? The readiness checklist needs it
// before real money can be armed. It only reads; it changes nothing.

const (
	// ProfitMinDays is the shortest run that counts.
	ProfitMinDays = 30
	// ProfitMinTrades is the fewest closed trades that count as evidence.
	ProfitMinTrades = 30
	// ProfitBenchmark is what the same money would have been held in.
	ProfitBenchmark = "SPY"
	// ProfitFullCostCapital is the capital that carries the whole market-data
	// cost. A smaller run (such as the first live one, at a $100 cap) carries
	// its share, so every run faces the same percentage to beat.
	ProfitFullCostCapital money.Cents = 100_000
	daysPerMonth                      = 365.25 / 12
)

// ProfitItem is one line of the check.
type ProfitItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // met | not_met | info
	Detail string `json:"detail"`
}

// ProfitCheck is GET /api/v1/performance/profit-check.
type ProfitCheck struct {
	SessionID string `json:"session_id,omitempty"`
	// Interim is true while no run has finished: the numbers come from the
	// run in progress and can never pass.
	Interim         bool         `json:"interim"`
	Passed          bool         `json:"passed"`
	Summary         string       `json:"summary"`
	Days            int          `json:"days"`
	Trades          int          `json:"trades"`
	StartingCapital money.Cents  `json:"starting_capital_cents"`
	NetPnL          money.Cents  `json:"net_pnl_cents"`
	DataCost        money.Cents  `json:"data_cost_cents"`
	NetAfterCosts   money.Cents  `json:"net_after_costs_cents"`
	Benchmark       string       `json:"benchmark"`
	BenchmarkPnL    *money.Cents `json:"benchmark_pnl_cents,omitempty"`
	// BreakEvenPct is the monthly return that only pays for market data.
	BreakEvenPct float64      `json:"break_even_monthly_pct"`
	Items        []ProfitItem `json:"items"`
}

// SetMonthlyDataCost sets the market-data subscription charged against
// results. Call it before the service is used.
func (s *Service) SetMonthlyDataCost(c money.Cents) { s.dataCost = c }

// ProfitCheck judges the most recent run of at least ProfitMinDays days (not
// the best one, so a later losing run counts): completed, stopped by hand, or
// a continuous one still going, which never completes by itself. Runs
// that never closed a trade are left out: a live dry run sends no orders and
// says nothing either way. With no such run it reports on the current one as
// interim.
func (s *Service) ProfitCheck(ctx context.Context) (ProfitCheck, error) {
	ss, err := s.d.Sessions(ctx)
	if err != nil {
		return ProfitCheck{}, err
	}
	now := s.now()
	ended := func(x simulation.Session) (time.Time, bool) {
		switch {
		case x.EndedAt != nil:
			return *x.EndedAt, true
		case x.Continuous:
			return now, true
		}
		return time.Time{}, false
	}
	var pick *simulation.Session
	var pickEnd time.Time
	for i := range ss {
		if at, ok := ended(ss[i]); ok && elapsedDays(ss[i].StartedAt, at) >= ProfitMinDays && (pick == nil || at.After(pickEnd)) {
			acct, err := s.d.AccountForSession(ctx, ss[i].ID)
			if err != nil {
				return ProfitCheck{}, err
			}
			trades, err := s.d.AllTrades(ctx, acct.ID)
			if err != nil {
				return ProfitCheck{}, err
			}
			if len(trades) == 0 {
				continue
			}
			pick, pickEnd = &ss[i], at
		}
	}
	interim := pick == nil
	id := ""
	if pick != nil {
		id = pick.ID
	}
	sess, st, err := s.Performance(ctx, id)
	if err != nil {
		return ProfitCheck{}, err
	}
	acct, err := s.d.AccountForSession(ctx, sess.ID)
	if err != nil {
		return ProfitCheck{}, err
	}
	trades, err := s.d.AllTrades(ctx, acct.ID)
	if err != nil {
		return ProfitCheck{}, err
	}
	end := now
	if sess.EndedAt != nil {
		end = *sess.EndedAt
	}
	in := profitInput{interim: interim, days: elapsedDays(sess.StartedAt, end), length: end.Sub(sess.StartedAt),
		capital: st.StartingCapital, net: st.NetPnL, trades: trades, monthlyData: s.dataCost}
	if in.bench, err = s.benchmarkPnL(ctx, sess.Feed, sess.StartedAt, end, false, st.StartingCapital); err != nil {
		return ProfitCheck{}, err
	}
	sigs, err := s.d.SignalsSince(ctx, sess.StartedAt)
	if err != nil {
		return ProfitCheck{}, err
	}
	seen := map[string]bool{}
	for _, sg := range sigs {
		if sg.Action == strategy.ActionEnterLong && !sg.GeneratedAt.After(end) {
			seen[fmt.Sprintf("%s@%d/%s", sg.StrategyID, sg.StrategyVersion, sg.ParamsHash)] = true
		}
	}
	in.variants = len(seen)
	out := evaluateProfit(in)
	out.SessionID = sess.ID
	return out, nil
}

func elapsedDays(from, to time.Time) int { return int(to.Sub(from).Hours() / 24) }

// benchmarkPnL is the result of putting the same capital into the
// benchmark at the first stored bar of the run and holding to the last. It
// uses stored bars only (no download) and is nil when they do not cover the
// run's start and end. The feed the run traded on comes first: bars are kept
// per feed, and the app may have switched since (real money needs SIP).
func (s *Service) benchmarkPnL(ctx context.Context, runFeed string, from, to time.Time, carried bool, capital money.Cents) (*money.Cents, error) {
	var tried []market.Feed
	for _, f := range []market.Feed{market.Feed(runFeed), market.FeedSIP, market.FeedIEX} {
		if f == "" || slices.Contains(tried, f) {
			continue
		}
		tried = append(tried, f)
		if pnl, err := s.benchmarkOn(ctx, f, from, to, carried, capital); pnl != nil || err != nil {
			return pnl, err
		}
	}
	return nil, nil
}

// benchmarkOn starts from the first price after from or, when carried, from the
// last close before it, as a run does that began earlier.
func (s *Service) benchmarkOn(ctx context.Context, feed market.Feed, from, to time.Time, carried bool, capital money.Cents) (*money.Cents, error) {
	const reach = 5 * 24 * time.Hour // a long weekend at either end
	first, err := s.d.StoredBarsFeed(ctx, feed, ProfitBenchmark, s.timeframe, from, minTime(from.Add(reach), to))
	if err != nil {
		return nil, err
	}
	last, err := s.d.StoredBarsFeed(ctx, feed, ProfitBenchmark, s.timeframe, maxTime(to.Add(-reach), from), to)
	if err != nil {
		return nil, err
	}
	if len(first) == 0 || len(last) == 0 || first[0].Open <= 0 {
		return nil, nil
	}
	base := first[0].Open
	if carried {
		before, err := s.d.StoredBarsFeed(ctx, feed, ProfitBenchmark, s.timeframe, from.Add(-reach), from)
		if err != nil {
			return nil, err
		}
		if len(before) > 0 && before[len(before)-1].Close > 0 {
			base = before[len(before)-1].Close
		}
	}
	pnl := money.Cents(math.Round(float64(capital) * (last[len(last)-1].Close/base - 1)))
	return &pnl, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

type profitInput struct {
	interim     bool
	days        int
	length      time.Duration
	capital     money.Cents
	net         money.Cents // already includes spread, slippage and fees
	trades      []broker.Trade
	monthlyData money.Cents
	bench       *money.Cents
	variants    int
}

// DataShare is the part of the monthly market-data cost that a run with this
// capital carries.
func DataShare(monthly, capital money.Cents) money.Cents {
	if capital > 0 && capital < ProfitFullCostCapital {
		return money.Cents(math.Ceil(float64(monthly) * float64(capital) / float64(ProfitFullCostCapital)))
	}
	return monthly
}

func evaluateProfit(in profitInput) ProfitCheck {
	months := in.length.Hours() / 24 / daysPerMonth
	monthly := DataShare(in.monthlyData, in.capital)
	cost := money.Cents(math.Ceil(float64(monthly) * months))
	c := ProfitCheck{Interim: in.interim, Days: in.days, Trades: len(in.trades), StartingCapital: in.capital,
		NetPnL: in.net, DataCost: cost, NetAfterCosts: in.net - cost, Benchmark: ProfitBenchmark, BenchmarkPnL: in.bench}
	if in.capital > 0 {
		c.BreakEvenPct = float64(monthly) / float64(in.capital) * 100
	}
	passed := true
	add := func(id, title string, ok bool, detail string) {
		st := "met"
		if !ok {
			st, passed = "not_met", false
		}
		c.Items = append(c.Items, ProfitItem{ID: id, Title: title, Status: st, Detail: detail})
	}
	info := func(id, title, detail string) {
		c.Items = append(c.Items, ProfitItem{ID: id, Title: title, Status: "info", Detail: detail})
	}

	finished := fmt.Sprintf("The latest run lasted %d days.", in.days)
	if in.interim {
		finished = fmt.Sprintf("No run of %d days with trades has finished yet. These are interim numbers after %d days.", ProfitMinDays, in.days)
	}
	add("finished", fmt.Sprintf("A run of at least %d days", ProfitMinDays), !in.interim && in.days >= ProfitMinDays, finished)
	add("enough_trades", fmt.Sprintf("At least %d closed trades", ProfitMinTrades), len(in.trades) >= ProfitMinTrades,
		fmt.Sprintf("%d closed trades. Fewer than %d says little about whether the strategy works.", len(in.trades), ProfitMinTrades))
	share := ""
	if monthly != in.monthlyData {
		share = fmt.Sprintf(", this run's share of %s for a %s account", in.monthlyData, ProfitFullCostCapital)
	}
	add("profit", "Profit after trading costs and market data", c.NetAfterCosts > 0,
		fmt.Sprintf("%s after spread, slippage and fees, less %s of market data (%s a month%s) = %s.", in.net, cost, monthly, share, c.NetAfterCosts))
	switch {
	case in.bench == nil:
		add("beats_benchmark", "Better than holding "+ProfitBenchmark, false, "No stored "+ProfitBenchmark+" prices for this run, so it cannot be compared. Keep "+ProfitBenchmark+" on the watchlist.")
	default:
		add("beats_benchmark", "Better than holding "+ProfitBenchmark, c.NetAfterCosts > *in.bench,
			fmt.Sprintf("%s after costs, against %s from holding %s over the same days (dividends left out).", c.NetAfterCosts, *in.bench, ProfitBenchmark))
	}

	for _, t := range in.trades {
		if why, ok := strategy.Retired(t.Strategy); ok {
			add("not_retired", "Made by a strategy still in use", false, "The run traded "+t.Strategy+", which can never use real money, so its result does not count. "+why)
			break
		}
	}

	if p, ok := luckPct(in.trades); ok {
		info("luck", "Could it be luck?", fmt.Sprintf("A strategy with no edge would average this much per trade or more about %.0f%% of the time. Below 5%% is good evidence; most 30-day runs cannot show that.", p))
	}
	var best, sum money.Cents
	for _, t := range in.trades {
		best, sum = max(best, t.NetPnL), sum+t.NetPnL
	}
	if sum > 0 && best > 0 {
		info("one_trade", "Without the best trade", fmt.Sprintf("Closed trades made %s; without the single best one, %s.", sum, sum-best))
	}
	if in.variants > 1 {
		info("changed_settings", "Settings changed during the run", fmt.Sprintf("Signals came from %d different strategy settings, so this result does not describe any single one.", in.variants))
	}

	c.Passed = passed
	switch {
	case passed:
		c.Summary = "The latest run made money after all costs and beat holding " + ProfitBenchmark + ". That is encouraging, not proof."
	case in.interim:
		c.Summary = "Not proven yet: the run has to finish first."
	default:
		c.Summary = "Not proven: the latest run does not justify real money."
	}
	return c
}

// luckPct is the one-sided chance (normal approximation, percent) of an
// average trade at least this good when the true average is zero.
func luckPct(trades []broker.Trade) (float64, bool) {
	n := float64(len(trades))
	if n < 10 {
		return 0, false
	}
	var mean, ss float64
	for _, t := range trades {
		mean += float64(t.NetPnL)
	}
	mean /= n
	for _, t := range trades {
		d := float64(t.NetPnL) - mean
		ss += d * d
	}
	sd := math.Sqrt(ss / (n - 1))
	if sd == 0 {
		return 0, false
	}
	return 50 * math.Erfc(mean/(sd/math.Sqrt(n))/math.Sqrt2), true
}
