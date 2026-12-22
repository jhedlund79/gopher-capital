package longterm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// The paper portfolio (D-062) follows the monthly ranking forward with
// virtual money, next to the same money held in the benchmark. It has its
// own ledger: no broker, no orders, nothing shared with the trading session.
//
// Accounting: a position is its cost on the last rebalance day; its value on
// a later day is cost × adjusted close ÷ adjusted close on that rebalance
// day, both from the same download. Splits and dividends are therefore
// handled by the data, and revised history cannot distort the value.

// Position is one holding since the last rebalance.
type Position struct {
	Symbol string      `json:"symbol"`
	Cost   money.Cents `json:"cost_cents"`
	Value  money.Cents `json:"value_cents"`
	// Stale means the data provider has no prices for it any more (renamed
	// or delisted): it keeps its last value until the next rebalance sells it.
	Stale bool `json:"stale,omitempty"`
}

// PortfolioPoint is the value after one trading day.
type PortfolioPoint struct {
	Date      string      `json:"date"`
	Value     money.Cents `json:"value_cents"`
	Benchmark money.Cents `json:"benchmark_cents"`
}

// PortfolioTrade is one monthly change.
type PortfolioTrade struct {
	SignalDate string      `json:"signal_date"`
	TradeDate  string      `json:"trade_date"`
	Bought     []string    `json:"bought"`
	Sold       []string    `json:"sold"`
	Turnover   float64     `json:"turnover"` // sum of |weight change|, 0..2
	Cost       money.Cents `json:"cost_cents"`
	NewsErrors int         `json:"news_errors"` // picks chosen without an AI news read
}

// Pending is a ranking waiting for the next close to trade at.
type Pending struct {
	SignalDate  string    `json:"signal_date"`
	GeneratedAt time.Time `json:"generated_at"`
	Picks       []string  `json:"picks"`
	Slots       int       `json:"slots"` // equal-weight slots; empty ones stay in cash
	CostBps     float64   `json:"cost_bps"`
	NewsErrors  int       `json:"news_errors"`
}

// Portfolio is the saved state.
type Portfolio struct {
	Active         bool             `json:"active"`
	StartedAt      time.Time        `json:"started_at"`
	StoppedAt      *time.Time       `json:"stopped_at,omitempty"`
	Capital        money.Cents      `json:"capital_cents"`
	Benchmark      string           `json:"benchmark"`
	Cash           money.Cents      `json:"cash_cents"`
	Positions      []Position       `json:"positions"`
	BasisDate      string           `json:"basis_date,omitempty"` // last rebalance day
	BenchmarkCost  money.Cents      `json:"benchmark_cost_cents"`
	BenchmarkSince string           `json:"benchmark_since,omitempty"`
	Pending        *Pending         `json:"pending,omitempty"`
	LastDate       string           `json:"last_date,omitempty"` // last trading day processed
	Points         []PortfolioPoint `json:"points"`
	Trades         []PortfolioTrade `json:"trades"`
	Stats          PortfolioStats   `json:"stats"`
}

// PortfolioStats summarise the run so far.
type PortfolioStats struct {
	Value           money.Cents `json:"value_cents"`
	Return          float64     `json:"return"`
	BenchmarkValue  money.Cents `json:"benchmark_value_cents"`
	BenchmarkReturn float64     `json:"benchmark_return"`
	MaxDrawdown     float64     `json:"max_drawdown"`
	BenchmarkMaxDD  float64     `json:"benchmark_max_drawdown"`
	TradingDays     int         `json:"trading_days"`
	Costs           money.Cents `json:"costs_cents"`
}

// Errors returned by the portfolio controls.
var (
	ErrPortfolioExists = errors.New("a paper portfolio already exists; confirm replacing it to start again")
	ErrNoPortfolio     = errors.New("no paper portfolio is running")
)

func newPortfolio(capital money.Cents, benchmark string, now time.Time) *Portfolio {
	p := &Portfolio{Active: true, StartedAt: now.UTC(), Capital: capital, Cash: capital, Benchmark: benchmark,
		Positions: []Position{}, Points: []PortfolioPoint{}, Trades: []PortfolioTrade{}}
	p.stats()
	return p
}

func (p *Portfolio) clone() *Portfolio {
	if p == nil {
		return nil
	}
	c := *p
	c.Positions, c.Points, c.Trades = slices.Clone(p.Positions), slices.Clone(p.Points), slices.Clone(p.Trades)
	if p.Pending != nil {
		q := *p.Pending
		q.Picks = slices.Clone(q.Picks)
		c.Pending = &q
	}
	return &c
}

// tradableAfter reports whether the close of date lies after t, so a
// ranking made at t could really have been traded there. 13:00 New York is
// the earliest close of the year (half days).
func tradableAfter(date string, t time.Time) bool {
	d, err := time.ParseInLocation("2006-01-02 15:04", date+" 13:00", market.Exchange)
	return err == nil && d.After(t)
}

// symbolsNeeded are the holdings, pending picks and benchmark to price.
func (p *Portfolio) symbolsNeeded() []string {
	out := []string{p.Benchmark}
	add := func(s string) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, x := range p.Positions {
		add(x.Symbol)
	}
	if p.Pending != nil {
		for _, s := range p.Pending.Picks {
			add(s)
		}
	}
	return out
}

// historyFrom is the earliest day whose price is needed.
func (p *Portfolio) historyFrom() time.Time {
	from := p.StartedAt
	if p.BenchmarkSince != "" {
		if d, err := time.ParseInLocation("2006-01-02", p.BenchmarkSince, market.Exchange); err == nil {
			from = d
		}
	}
	return from.AddDate(0, 0, -10)
}

// staleDays is how many trading days in a row without a close mark a stock
// as no longer priced.
const staleDays = 5

// lastClose is the newest close among the n days ending at day i, or NaN.
func lastClose(c []float64, i, n int) float64 {
	for j := min(i, len(c)-1); j >= max(0, i-n+1); j-- {
		if !math.IsNaN(c[j]) {
			return c[j]
		}
	}
	return math.NaN()
}

// missingClose names a stock that has a close for the day before the newest
// one but not for the newest, or "". Without either it is halted or gone, and
// waiting would not help.
func missingClose(panel *Panel, symbols []string) string {
	i := len(panel.Dates) - 1
	for _, s := range symbols {
		c := panel.Closes[s]
		if math.IsNaN(lastClose(c, i, 1)) && !math.IsNaN(lastClose(c, i-1, 1)) {
			return s
		}
	}
	return ""
}

// advance processes every day of the panel after LastDate in order: it
// values the holdings and trades a pending ranking at the first close after
// it was made. It returns an error, leaving p partly updated, when a price
// it needs is missing: callers work on a clone.
func (p *Portfolio) advance(panel *Panel) error {
	idx := map[string]int{}
	dates := make([]string, len(panel.Dates))
	for i, d := range panel.Dates {
		dates[i] = market.ExchangeDate(d)
		idx[dates[i]] = i
	}
	// price is the last known adjusted close at or before day i.
	price := func(sym string, i int) float64 { return lastClose(panel.Closes[sym], i, i+1) }
	worth := func(sym string, cost money.Cents, since string, i int) (money.Cents, error) {
		b, ok := idx[since]
		if !ok {
			return 0, fmt.Errorf("no price history for %s", since)
		}
		base, now := price(sym, b), price(sym, i)
		if math.IsNaN(base) || math.IsNaN(now) || base <= 0 {
			return 0, fmt.Errorf("no price for %s on %s", sym, dates[i])
		}
		return money.Cents(math.Round(float64(cost) * now / base)), nil
	}
	// ended: no close for a while (delisted or acquired). The value then
	// stays at the last close.
	ended := func(sym string, i int) bool {
		return i >= staleDays && math.IsNaN(lastClose(panel.Closes[sym], i, staleDays))
	}
	// noPrice: nothing now, or nothing on the last rebalance day to compare
	// with (a reused ticker).
	noPrice := func(sym string) bool {
		b, ok := idx[p.BasisDate]
		return math.IsNaN(price(sym, len(dates)-1)) || ok && math.IsNaN(price(sym, b))
	}
	started := market.ExchangeDate(p.StartedAt)
	for i, date := range dates {
		if date <= p.LastDate || date < started {
			continue
		}
		total := p.Cash
		for k := range p.Positions {
			x := &p.Positions[k]
			x.Stale = noPrice(x.Symbol)
			if !x.Stale {
				v, err := worth(x.Symbol, x.Cost, p.BasisDate, i)
				if err != nil {
					return err
				}
				x.Value, x.Stale = v, ended(x.Symbol, i)
			}
			total += x.Value
		}
		if p.Pending != nil && tradableAfter(date, p.Pending.GeneratedAt) {
			bps := p.Pending.CostBps // the benchmark pays the same rate once
			total = p.rebalance(date, total, func(sym string) bool { return !math.IsNaN(price(sym, i)) })
			if p.BenchmarkSince == "" {
				p.BenchmarkSince = date
				p.BenchmarkCost = p.Capital - money.MulBpsUp(p.Capital, bps)
			}
		}
		if p.BenchmarkSince != "" {
			b, err := worth(p.Benchmark, p.BenchmarkCost, p.BenchmarkSince, i)
			if err != nil {
				return err
			}
			p.Points = append(p.Points, PortfolioPoint{Date: date, Value: total, Benchmark: b})
		}
		p.LastDate = date
	}
	p.stats()
	return nil
}

// rebalance moves to equal weights across the pending picks and returns the
// value after costs.
func (p *Portfolio) rebalance(date string, total money.Cents, priced func(string) bool) money.Cents {
	pd := p.Pending
	p.Pending = nil
	var picks []string
	for _, s := range pd.Picks {
		if priced(s) && len(picks) < pd.Slots {
			picks = append(picks, s)
		}
	}
	old := map[string]float64{}
	t := PortfolioTrade{SignalDate: pd.SignalDate, TradeDate: date, Bought: []string{}, Sold: []string{}, NewsErrors: pd.NewsErrors}
	for _, x := range p.Positions {
		if total > 0 {
			old[x.Symbol] = float64(x.Value) / float64(total)
		}
		if !slices.Contains(picks, x.Symbol) {
			t.Sold = append(t.Sold, x.Symbol)
			t.Turnover += old[x.Symbol]
		}
	}
	w := 1 / float64(pd.Slots)
	for _, s := range picks {
		if _, held := old[s]; !held {
			t.Bought = append(t.Bought, s)
		}
		t.Turnover += math.Abs(w - old[s])
	}
	t.Cost = money.MulBpsUp(total, t.Turnover*pd.CostBps)
	total -= t.Cost
	p.Positions, p.Cash, p.BasisDate = []Position{}, total, date
	for _, s := range picks {
		amt := money.Cents(math.Floor(float64(total) * w))
		p.Positions = append(p.Positions, Position{Symbol: s, Cost: amt, Value: amt})
		p.Cash -= amt
	}
	p.Trades = append(p.Trades, t)
	return total
}

func (p *Portfolio) stats() {
	s := PortfolioStats{Value: p.Capital, BenchmarkValue: p.Capital, TradingDays: len(p.Points)}
	peak, bpeak := p.Capital, p.Capital
	for _, x := range p.Points {
		peak, bpeak = max(peak, x.Value), max(bpeak, x.Benchmark)
		s.MaxDrawdown = math.Max(s.MaxDrawdown, float64(peak-x.Value)/float64(peak))
		s.BenchmarkMaxDD = math.Max(s.BenchmarkMaxDD, float64(bpeak-x.Benchmark)/float64(bpeak))
		s.Value, s.BenchmarkValue = x.Value, x.Benchmark
	}
	if p.Capital > 0 {
		s.Return = float64(s.Value)/float64(p.Capital) - 1
		s.BenchmarkReturn = float64(s.BenchmarkValue)/float64(p.Capital) - 1
	}
	for _, t := range p.Trades {
		s.Costs += t.Cost
	}
	p.Stats = s
}

// needsRanking reports whether the month of the newest complete trading day
// has no ranking yet.
func (p *Portfolio) needsRanking(latest string) bool {
	if p.Pending != nil || latest == "" {
		return false
	}
	if len(p.Trades) == 0 {
		return true
	}
	return latest[:7] > p.Trades[len(p.Trades)-1].TradeDate[:7]
}

// StartPortfolio begins a new paper portfolio. An existing one is only
// replaced when replace is true.
func (s *Service) StartPortfolio(ctx context.Context, capital money.Cents, replace bool) error {
	if s.data == nil {
		return ErrUnavailable
	}
	if capital < money.FromDollars(100) || capital > money.FromDollars(1_000_000) {
		return errors.New("capital must be $100 to $1,000,000")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portfolio != nil && !replace {
		return ErrPortfolioExists
	}
	if s.status.Running {
		return ErrBusy
	}
	p := newPortfolio(capital, s.cfg.Benchmark, s.now())
	if err := s.save(ctx, keyPortfolio, p); err != nil {
		return err
	}
	s.portfolio, s.checked = p, ""
	return nil
}

// StopPortfolio ends it; its history stays.
func (s *Service) StopPortfolio(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portfolio == nil || !s.portfolio.Active {
		return ErrNoPortfolio
	}
	if s.status.Running {
		return ErrBusy
	}
	p := s.portfolio.clone()
	now := s.now().UTC()
	p.Active, p.StoppedAt, p.Pending = false, &now, nil
	if err := s.save(ctx, keyPortfolio, p); err != nil {
		return err
	}
	s.portfolio = p
	return nil
}

// Quiet reports whether now is well outside trading hours. It keeps the daily
// update, and above all its news reads on the local AI, away from the
// trading session.
func Quiet(now time.Time) bool {
	t := now.In(market.Exchange)
	if wd := t.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return true
	}
	m := t.Hour()*60 + t.Minute()
	return m < 8*60 || m >= 17*60
}

// Tick brings the portfolio up to date in the background: at most one
// successful check per New York date, outside trading hours. It also
// refreshes a ranking that is a week old. Failures are
// retried on the next call.
func (s *Service) Tick() {
	now := s.now()
	today := market.ExchangeDate(now)
	s.mu.Lock()
	due := s.data != nil && s.portfolio != nil && s.portfolio.Active && s.checked != today && Quiet(now) && !s.status.Running
	// Once Jason has made a first ranking, it is refreshed weekly so the
	// recommendations stay current.
	refresh := s.data != nil && s.ranking != nil && !s.cfg.NoAutoRefresh && Quiet(now) && !s.status.Running &&
		now.Sub(s.ranking.GeneratedAt) >= autoRefreshAfter
	// A test that failed after a refresh is tried again without waiting a week.
	retest := !refresh && s.data != nil && !s.cfg.NoAutoRefresh && Quiet(now) && !s.status.Running &&
		!s.retestAt.IsZero() && !now.Before(s.retestAt)
	if due && (refresh || retest) { // take turns, so one that keeps failing never blocks the other
		s.refreshTurn = !s.refreshTurn
		refresh, retest = refresh && s.refreshTurn, retest && s.refreshTurn
	}
	s.mu.Unlock()
	if refresh {
		_ = s.StartRanking()
		return
	}
	if retest {
		_ = s.start("backtest", s.testAndRecord)
		return
	}
	if !due {
		return
	}
	_ = s.start("portfolio", func(ctx context.Context, cfg Config) error {
		if err := s.updatePortfolio(ctx, cfg); err != nil {
			return fmt.Errorf("paper portfolio: %w", err)
		}
		s.mu.Lock()
		s.checked = today
		s.mu.Unlock()
		return nil
	})
}

func (s *Service) updatePortfolio(ctx context.Context, cfg Config) error {
	s.mu.Lock()
	p := s.portfolio.clone()
	s.mu.Unlock()
	if p == nil || !p.Active {
		return nil
	}
	s.step("valuing the paper portfolio")
	bars, _, _, err := s.data.AdjustedDaily(ctx, p.symbolsNeeded(), p.historyFrom(), s.now())
	if err != nil {
		return err
	}
	panel, err := BuildPanel(bars, p.Benchmark)
	if err != nil {
		return err
	}
	// A day is valued and traded once, so the newest one waits until every
	// stock that still trades has its close (when one is halted, until the
	// next day has closed).
	late := missingClose(panel, p.symbolsNeeded())
	if late != "" {
		panel.Dates = panel.Dates[:len(panel.Dates)-1]
	}
	if err := p.advance(panel); err != nil {
		return err
	}
	if err := s.commit(ctx, p); err != nil {
		return err
	}
	if late != "" {
		return fmt.Errorf("the newest closing price of %s is not in yet; trying again later", late)
	}
	// The days come from the benchmark, so its own missing close shows only
	// against the calendar.
	if d := s.lastTradingDay(ctx); d > market.ExchangeDate(panel.Dates[len(panel.Dates)-1]) {
		return fmt.Errorf("the %s closing price of %s is not in yet; trying again later", d, p.Benchmark)
	}
	if !p.needsRanking(market.ExchangeDate(panel.Dates[len(panel.Dates)-1])) {
		return nil
	}
	shared := cfg
	cfg.Benchmark = p.Benchmark
	r, panel, err := s.rank(ctx, cfg)
	if err != nil {
		return err
	}
	pd := &Pending{SignalDate: r.AsOf, GeneratedAt: r.GeneratedAt.UTC(), Picks: []string{}, Slots: cfg.TopN, CostBps: cfg.CostBps}
	for _, c := range r.Top {
		pd.Picks = append(pd.Picks, c.Symbol)
		if r.NewsUsed && c.News != nil && c.News.Error != "" {
			pd.NewsErrors++
		}
	}
	p.Pending = pd
	if err := s.commit(ctx, p); err != nil {
		return err
	}
	// The page shows this ranking too, unless it was made against another
	// benchmark than the settings ask for. Problems here are not the
	// portfolio's: its month is done.
	if cfg.Benchmark == shared.Benchmark {
		if err := s.setRanking(ctx, r, panel); err != nil {
			s.log.Warn("save the monthly ranking", "err", err)
		}
		if err := s.testAndRecord(ctx, cfg); err != nil {
			s.log.Warn("recommendations after the monthly ranking", "err", err)
		}
	}
	return nil
}

// lastTradingDay is the newest trading day before today (its daily prices are
// final then), or "" when the calendar does not say.
func (s *Service) lastTradingDay(ctx context.Context) string {
	if s.calendar == nil {
		return ""
	}
	cal, err := s.calendar(ctx)
	if err != nil {
		s.log.Warn("trading calendar", "err", err)
		return ""
	}
	return LastSessionBefore(cal, market.ExchangeDate(s.now()))
}

// LastSessionBefore is the newest trading day before the New York date today.
func LastSessionBefore(cal *market.Calendar, today string) string {
	last := ""
	for _, x := range cal.Sessions() {
		if d := market.ExchangeDate(x.Open); d < today {
			last = d
		}
	}
	return last
}

func (s *Service) commit(ctx context.Context, p *Portfolio) error {
	if err := s.save(ctx, keyPortfolio, p); err != nil {
		return err
	}
	s.mu.Lock()
	s.portfolio = p.clone()
	s.mu.Unlock()
	return nil
}
