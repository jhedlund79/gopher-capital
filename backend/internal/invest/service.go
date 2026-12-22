package invest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/longterm"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// Data downloads split- and dividend-adjusted daily bars, today's from the
// evening on (market.Service).
type Data interface {
	AdjustedDailyClosed(ctx context.Context, symbols []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error)
}

// Store keeps the portfolios across restarts, one JSON document each.
type Store interface {
	Portfolios(ctx context.Context) (map[int64][]byte, error)
	SavePortfolio(ctx context.Context, id int64, body []byte, now time.Time) error
	DeletePortfolio(ctx context.Context, id int64) error
}

// InputError is a message about what the owner entered.
type InputError string

func (e InputError) Error() string { return string(e) }

func input(msg string) error { return InputError(msg) }

// Errors returned by the controls.
var (
	ErrUnavailable = errors.New("Alpaca market data is not configured")
	ErrNotFound    = errors.New("this portfolio or order does not exist any more")
	ErrBusy        = errors.New("another look back is still running; try again in a moment")
)

// Limits on what can be stored.
const (
	maxPortfolios = 20
	maxHoldings   = 30
	maxOrders     = 60
	maxName       = 60
)

// Options builds a Service.
type Options struct {
	Data  Data // nil without Alpaca keys
	Store Store
	Now   func() time.Time
	// Quotes reads current quotes, for buying during trading hours (optional).
	Quotes func(ctx context.Context, symbols []string) (map[string]market.QuoteResult, error)
	// Calendar returns the stored trading days of a range (optional).
	Calendar func(ctx context.Context, from, to time.Time) (*market.Calendar, error)
	// Sync refreshes the calendar around today and returns it (optional).
	Sync func(ctx context.Context) (*market.Calendar, error)
	// Picks are the current long-term picks, offered as a mix (optional).
	Picks  func() []string
	Logger *slog.Logger
}

// View is GET /api/v1/portfolios.
type View struct {
	Available  bool         `json:"available"`
	MarketOpen bool         `json:"market_open"` // Buy now works
	Benchmark  string       `json:"benchmark"`
	CostBps    float64      `json:"cost_bps"`
	Mixes      []Mix        `json:"mixes"`
	Portfolios []*Portfolio `json:"portfolios"` // oldest first
	LastError  string       `json:"last_error,omitempty"`
}

// Service keeps the portfolios up to date.
type Service struct {
	o Options

	mu sync.Mutex
	// all is oldest first. Portfolios are replaced, never changed in place,
	// so View can share them.
	all        []*Portfolio
	checked    string // closing day of the last complete update
	lastErr    string
	updating   sync.Mutex
	simulating sync.Mutex
}

// New builds a Service and loads the saved portfolios. It fails rather than
// start without them: a later save could otherwise overwrite one.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	s := &Service{o: o, all: []*Portfolio{}}
	saved, err := o.Store.Portfolios(ctx)
	if err != nil {
		return nil, fmt.Errorf("load paper portfolios: %w", err)
	}
	for id, body := range saved {
		var p Portfolio
		if err := json.Unmarshal(body, &p); err != nil {
			return nil, fmt.Errorf("load paper portfolio %d: %w", id, err)
		}
		p.ID = id
		s.all = append(s.all, &p)
	}
	slices.SortFunc(s.all, func(a, b *Portfolio) int { return cmp.Compare(a.ID, b.ID) })
	return s, nil
}

// View returns the current state.
func (s *Service) View() View {
	mixes := Mixes
	if s.o.Picks != nil {
		if top := s.o.Picks(); len(top) > 0 {
			mixes = append(slices.Clone(mixes), Mix{ID: "picks", Name: "Long-term picks", Horizon: "medium", Rebalance: "none",
				Description: "The current list of the Long-term picks page, in equal parts. The list changes over time; this portfolio keeps today's.", Holdings: equal(top...)})
		}
	}
	open := s.marketOpen()
	s.mu.Lock()
	defer s.mu.Unlock()
	return View{Available: s.o.Data != nil, MarketOpen: open, Benchmark: Benchmark, CostBps: CostBps, Mixes: mixes, Portfolios: slices.Clone(s.all), LastError: s.lastErr}
}

var symbolRE = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)

func cleanSymbol(sym string) (string, error) {
	sym = strings.ToUpper(strings.TrimSpace(sym))
	if !symbolRE.MatchString(sym) {
		return "", input(fmt.Sprintf("%q is not a ticker", sym))
	}
	return sym, nil
}

func cleanTargets(in []Target) ([]Target, error) {
	if len(in) > maxHoldings {
		return nil, input(fmt.Sprintf("at most %d stocks", maxHoldings))
	}
	out, sum := []Target{}, 0
	for _, t := range in {
		sym, err := cleanSymbol(t.Symbol)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out, func(x Target) bool { return x.Symbol == sym }) {
			return nil, input(sym + " is in the list twice")
		}
		if t.WeightBps < 1 || t.WeightBps > 10_000 {
			return nil, input("give " + sym + " a share above 0% and up to 100%")
		}
		sum += t.WeightBps
		out = append(out, Target{Symbol: sym, WeightBps: t.WeightBps})
	}
	if sum > 10_000 {
		return nil, input(fmt.Sprintf("the shares add up to %.2f%%; the most is 100%%", float64(sum)/100))
	}
	return out, nil
}

func checkRebalance(r string) error {
	if r != "none" && r != "quarterly" && r != "yearly" {
		return input("rebalance must be none, quarterly or yearly")
	}
	return nil
}

// priced refuses symbols without a recent daily price and returns the latest
// closes of the others.
func (s *Service) priced(ctx context.Context, symbols []string) (map[string]float64, error) {
	if len(symbols) == 0 {
		return nil, nil
	}
	now := s.o.Now()
	bars, _, _, err := s.o.Data.AdjustedDailyClosed(ctx, symbols, now.AddDate(0, 0, -10), now) // as far back as historyFrom
	if err != nil {
		return nil, fmt.Errorf("daily prices: %w", err)
	}
	out := map[string]float64{}
	var missing []string
	for _, sym := range symbols {
		if b := bars[sym]; len(b) > 0 {
			out[sym] = slices.MaxFunc(b, func(a, b market.Bar) int { return a.Start.Compare(b.Start) }).Close
		} else {
			missing = append(missing, sym)
		}
	}
	if len(missing) > 0 {
		return nil, input("no recent prices for " + strings.Join(missing, ", ") + ". Check the ticker")
	}
	return out, nil
}

func (s *Service) save(ctx context.Context, p *Portfolio) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.o.Store.SavePortfolio(ctx, p.ID, b, s.o.Now())
}

// Create starts a portfolio. Its mix, which may be empty, is bought at the
// next close. It runs for a number of calendar days, or without end for 0.
func (s *Service) Create(ctx context.Context, name string, capital money.Cents, targets []Target, rebalance string, days int) (*Portfolio, error) {
	return s.create(ctx, name, capital, targets, rebalance, days, false)
}

// CreateNow is Create with the mix bought at current prices. Nothing is
// created when a stock of the mix has none.
func (s *Service) CreateNow(ctx context.Context, name string, capital money.Cents, targets []Target, rebalance string, days int) (*Portfolio, error) {
	return s.create(ctx, name, capital, targets, rebalance, days, true)
}

func (s *Service) create(ctx context.Context, name string, capital money.Cents, targets []Target, rebalance string, days int, now bool) (*Portfolio, error) {
	if s.o.Data == nil {
		return nil, ErrUnavailable
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxName {
		return nil, input(fmt.Sprintf("give the portfolio a name of up to %d characters", maxName))
	}
	if capital < money.FromDollars(100) || capital > money.FromDollars(10_000_000) {
		return nil, input("the starting money must be $100 to $10,000,000")
	}
	targets, err := cleanTargets(targets)
	if err != nil {
		return nil, err
	}
	if err := checkRebalance(rebalance); err != nil {
		return nil, err
	}
	if days != 0 && (days < 7 || days > 3660) {
		return nil, input("a fixed length must be 7 to 3660 days")
	}
	if len(targets) == 0 {
		rebalance = "none"
	}
	symbols := make([]string, len(targets))
	for i, t := range targets {
		symbols[i] = t.Symbol
		if capital*money.Cents(t.WeightBps)/10_000 < minOrder {
			return nil, input("the part for " + t.Symbol + " is less than $1")
		}
	}
	var x *spot
	if now && len(symbols) > 0 {
		if x, err = s.spot(ctx, symbols); err == nil {
			err = x.check(symbols...)
		}
	} else {
		_, err = s.priced(ctx, symbols)
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.all) >= maxPortfolios {
		return nil, input(fmt.Sprintf("there are already %d portfolios; delete one first", maxPortfolios))
	}
	p := newPortfolio(name, capital, targets, rebalance, s.o.Now())
	if days > 0 {
		p.Ends = market.ExchangeDate(p.CreatedAt.In(market.Exchange).AddDate(0, 0, days))
	}
	for _, x := range s.all {
		if strings.EqualFold(x.Name, name) {
			return nil, input("there is already a portfolio called " + x.Name)
		}
		p.ID = max(p.ID, x.ID+1)
	}
	// Never the ID of a deleted one: a page still showing that would act on
	// the new portfolio.
	p.ID = max(p.ID, s.o.Now().UnixMilli())
	if x != nil {
		p.fillNow(x)
	}
	if err := s.save(ctx, p); err != nil {
		return nil, err
	}
	s.all, s.checked = append(slices.Clone(s.all), p), ""
	return p, nil
}

// Delete removes a portfolio and its history.
func (s *Service) Delete(ctx context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return ErrNotFound
	}
	if err := s.o.Store.DeletePortfolio(ctx, id); err != nil {
		return err
	}
	s.all = slices.Delete(slices.Clone(s.all), i, i+1)
	s.lastErr, s.checked = "", "" // it may have been about this one; the next update tells
	return nil
}

// find returns the index of a portfolio, or -1. s.mu is held.
func (s *Service) find(id int64) int {
	return slices.IndexFunc(s.all, func(p *Portfolio) bool { return p.ID == id })
}

// change saves an edited copy of a portfolio.
func (s *Service) change(ctx context.Context, id int64, edit func(p *Portfolio) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return ErrNotFound
	}
	p := s.all[i].clone()
	if err := edit(p); err != nil {
		return err
	}
	if err := s.save(ctx, p); err != nil {
		return err
	}
	s.all = slices.Clone(s.all)
	s.all[i] = p
	return nil
}

// selling is what the waiting sales of a stock bring in, before costs.
func (p *Portfolio) selling(sym string) money.Cents {
	x := p.position(sym)
	if x == nil {
		return 0
	}
	sum := money.Cents(0)
	for _, o := range p.Orders {
		if o.Symbol == sym && o.Side == "sell" {
			if o.All {
				return x.Value
			}
			sum += o.Amount
		}
	}
	return min(sum, x.Value)
}

// free is the money a new purchase can count on: the cash, what waiting sales
// bring in and less what waiting purchases take. Below 0 when prices moved.
func (p *Portfolio) free() money.Cents {
	free := p.Cash
	for _, x := range p.Positions {
		amt := p.selling(x.Symbol)
		free += amt - money.MulBpsUp(amt, CostBps)
	}
	for _, o := range p.Orders {
		if o.Side == "buy" {
			free -= o.Amount
		}
	}
	return free
}

// Place adds an order, carried out at the next close.
func (s *Service) Place(ctx context.Context, id int64, o Order) error {
	if s.o.Data == nil {
		return ErrUnavailable
	}
	sym, err := cleanSymbol(o.Symbol)
	if err != nil {
		return err
	}
	switch {
	case o.Side != "buy" && o.Side != "sell":
		return input("side must be buy or sell")
	case o.Side == "buy" && o.All:
		return input("enter how much to buy")
	case o.All:
		o.Amount = 0
	case o.Amount < minOrder:
		return input("the smallest order is $1")
	}
	if o.Side == "buy" {
		if _, err := s.priced(ctx, []string{sym}); err != nil {
			return err
		}
	}
	now := s.o.Now()
	cal := s.today(ctx, now)
	return s.change(ctx, id, func(p *Portfolio) error {
		if p.Finished || p.over(cal, now) {
			return input("this run is over")
		}
		if len(p.Orders) >= maxOrders {
			return input("too many waiting orders")
		}
		if o.Side == "sell" {
			x := p.position(sym)
			if x == nil {
				return input("this portfolio holds no " + sym)
			}
			if left := x.Value - p.selling(sym); left <= 0 || o.Amount > left {
				return input(fmt.Sprintf("only %s of %s is left to sell", left, sym))
			}
		} else {
			if free := max(p.free(), 0); o.Amount > free {
				return input(fmt.Sprintf("only %s is free to invest", free))
			}
			if p.position(sym) == nil && len(p.Positions) >= maxHoldings {
				return input(fmt.Sprintf("at most %d stocks", maxHoldings))
			}
		}
		p.add(Order{Symbol: sym, Side: o.Side, Amount: o.Amount, All: o.All}, s.o.Now())
		return nil
	})
}

// Cancel removes a waiting order, until the close that carries it out.
func (s *Service) Cancel(ctx context.Context, id, order int64) error {
	now := s.o.Now()
	cal := s.today(ctx, now)
	return s.change(ctx, id, func(p *Portfolio) error {
		i := slices.IndexFunc(p.Orders, func(o Order) bool { return o.ID == order })
		if i < 0 {
			return ErrNotFound
		}
		o := p.Orders[i]
		if closedSince(cal, o.PlacedAt, max(p.LastDate, o.NoClose), now) {
			return input("the market has closed since this order was placed, so it is carried out at that closing price")
		}
		p.Orders = slices.Delete(p.Orders, i, i+1)
		if o.Side == "sell" && p.free() < 0 {
			return input("a waiting purchase is paid for by this sale; cancel the purchase first")
		}
		if o.Start { // or the next return to the mix would buy it after all
			p.Targets = slices.DeleteFunc(p.Targets, func(t Target) bool { return t.Symbol == o.Symbol })
			if len(p.Targets) == 0 {
				p.Rebalance = "none"
			}
		}
		return nil
	})
}

// over tells whether a run with a fixed length has no close left after t.
func (p *Portfolio) over(cal *market.Calendar, t time.Time) bool {
	if p.Ends == "" {
		return false
	}
	for d := t.In(market.Exchange); market.ExchangeDate(d) <= p.Ends; d = d.AddDate(0, 0, 1) {
		if end, ok := sessionClose(cal, market.ExchangeDate(d)); ok && end.After(t) {
			return false
		}
	}
	return true
}

// closedSince tells whether trading ended between placed and now on a day
// after last, the newest day already processed.
func closedSince(cal *market.Calendar, placed time.Time, last string, now time.Time) bool {
	for d := placed.In(market.Exchange); market.ExchangeDate(d) <= market.ExchangeDate(now); d = d.AddDate(0, 0, 1) {
		date := market.ExchangeDate(d)
		if end, ok := sessionClose(cal, date); ok && date > last && end.After(placed) && !end.After(now) {
			return true
		}
	}
	return false
}

// closingDay is the New York date before which every trading day is over.
func closingDay(now time.Time) string {
	t := now.In(market.Exchange)
	if t.Hour() >= market.EveningHour {
		t = t.AddDate(0, 0, 1)
	}
	return t.Format(time.DateOnly)
}

// Tick values the portfolios and carries out their orders, once per trading
// day outside trading hours. Failures are retried on the next call.
func (s *Service) Tick(ctx context.Context) {
	now := s.o.Now()
	today := closingDay(now)
	s.mu.Lock()
	due := s.o.Data != nil && len(s.all) > 0 && s.checked != today && longterm.Quiet(now)
	s.mu.Unlock()
	if !due {
		return
	}
	err := s.update(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastErr = ""; err != nil {
		s.lastErr = err.Error()
		s.o.Logger.Warn("paper portfolios", "err", err)
		return
	}
	s.checked = today
}

func (s *Service) update(ctx context.Context) error {
	s.updating.Lock()
	defer s.updating.Unlock()
	s.mu.Lock()
	all := slices.DeleteFunc(slices.Clone(s.all), func(p *Portfolio) bool { return p.Finished })
	s.mu.Unlock()
	if len(all) == 0 {
		return nil
	}
	now := s.o.Now()
	from, symbols := now, []string{Benchmark}
	for _, p := range all {
		if f := p.historyFrom(); f.Before(from) {
			from = f
		}
		for _, sym := range p.symbols() {
			if !slices.Contains(symbols, sym) {
				symbols = append(symbols, sym)
			}
		}
	}
	bars, _, _, err := s.o.Data.AdjustedDailyClosed(ctx, symbols, from, now)
	if err != nil {
		return fmt.Errorf("daily prices: %w", err)
	}
	px, err := buildPanel(bars)
	if err != nil {
		return err
	}
	// First, so orders are held to the real closing times.
	var synced *market.Calendar
	if s.o.Sync != nil {
		if synced, err = s.o.Sync(ctx); err != nil {
			return fmt.Errorf("trading calendar: %w", err)
		}
	}
	cal := s.calendar(ctx, from, now)
	closing := func(date string) time.Time {
		end, _ := sessionClose(cal, date)
		return end
	}
	var errs []error
	for _, seen := range all {
		err := s.change(ctx, seen.ID, func(p *Portfolio) error {
			view, need := px, p.symbols()
			for _, sym := range need {
				if !slices.Contains(symbols, sym) { // ordered during the download
					return fmt.Errorf("%s: %s was just added; trying again later", p.Name, sym)
				}
			}
			if sym := p.missing(px); sym != "" {
				errs = append(errs, fmt.Errorf("%s: the download has no prices for %s; trying again later", p.Name, sym))
				p.noClose(px)
				return nil // saves since when
			}
			// A day is processed once, so the newest one waits until every
			// stock that still trades has its close.
			late := px.late(need)
			if late != "" {
				view = px.without(1)
				p.noClose(px)
			}
			if err := p.advance(view, closing); err != nil {
				return fmt.Errorf("%s: %w", p.Name, err)
			}
			if p.LastDate != "" && p.over(cal, closing(p.LastDate)) {
				p.finish()
			}
			if late != "" {
				errs = append(errs, fmt.Errorf("the newest closing price of %s is not in yet; trying again later", late))
			}
			return nil
		})
		if err != nil && !errors.Is(err, ErrNotFound) { // deleted meanwhile
			errs = append(errs, err)
		}
	}
	if synced != nil {
		if d := longterm.LastSessionBefore(synced, closingDay(now)); d > px.dates[len(px.dates)-1] {
			errs = append(errs, fmt.Errorf("the %s closing prices are not in yet; trying again later", d))
		}
	}
	return errors.Join(errs...)
}

// today returns the recent trading days, downloaded when today is not stored.
func (s *Service) today(ctx context.Context, now time.Time) *market.Calendar {
	from := now.AddDate(0, 0, -30)
	cal := s.calendar(ctx, from, now)
	if s.o.Sync == nil || cal != nil && cal.Covers(market.ExchangeDate(now)) {
		return cal
	}
	if _, err := s.o.Sync(ctx); err != nil {
		s.o.Logger.Warn("paper portfolios: trading calendar", "err", err)
		return cal
	}
	return s.calendar(ctx, from, now)
}

// calendar returns the stored trading days, or nil.
func (s *Service) calendar(ctx context.Context, from, to time.Time) *market.Calendar {
	if s.o.Calendar == nil {
		return nil
	}
	cal, err := s.o.Calendar(ctx, from, to)
	if err != nil {
		s.o.Logger.Warn("paper portfolios: trading calendar", "err", err)
		return nil
	}
	return cal
}

// sessionClose is when trading ends on a date; false when the market is
// closed that day. Weekdays the calendar does not cover count as half days
// (1 PM), so no order is carried out at a close it may have missed.
func sessionClose(cal *market.Calendar, date string) (time.Time, bool) {
	d, err := time.ParseInLocation(time.DateOnly, date, market.Exchange)
	if err != nil {
		return time.Time{}, false
	}
	if cal != nil {
		if x, ok := cal.SessionOn(date); ok {
			return x.Close, true
		}
		if cal.Covers(date) {
			return time.Time{}, false
		}
	}
	return time.Date(d.Year(), d.Month(), d.Day(), 13, 0, 0, 0, market.Exchange), d.Weekday()%6 != 0
}
