package invest

import (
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
	slices.SortFunc(s.all, func(a, b *Portfolio) int { return int(a.ID - b.ID) })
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
	s.mu.Lock()
	defer s.mu.Unlock()
	return View{Available: s.o.Data != nil, Benchmark: Benchmark, CostBps: CostBps, Mixes: mixes, Portfolios: slices.Clone(s.all), LastError: s.lastErr}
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
	bars, _, _, err := s.o.Data.AdjustedDailyClosed(ctx, symbols, now.AddDate(0, 0, -14), now)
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
// next close.
func (s *Service) Create(ctx context.Context, name string, capital money.Cents, targets []Target, rebalance string) (*Portfolio, error) {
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
	if _, err := s.priced(ctx, symbols); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.all) >= maxPortfolios {
		return nil, input(fmt.Sprintf("there are already %d portfolios; delete one first", maxPortfolios))
	}
	p := newPortfolio(name, capital, targets, rebalance, s.o.Now())
	for _, x := range s.all {
		if strings.EqualFold(x.Name, name) {
			return nil, input("there is already a portfolio called " + x.Name)
		}
		p.ID = max(p.ID, x.ID)
	}
	p.ID++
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

// free is the money a new purchase can count on: the cash, what waiting sales
// bring in and less what waiting purchases take.
func (p *Portfolio) free() money.Cents {
	free := p.Cash
	for _, o := range p.Orders {
		switch {
		case o.Side == "buy":
			free -= o.Amount
		default:
			if x := p.position(o.Symbol); x != nil {
				amt := o.Amount
				if o.All {
					amt = x.Value
				}
				free += amt - money.MulBpsUp(amt, CostBps)
			}
		}
	}
	return max(free, 0)
}

// Place adds an order, carried out at the next close. Trading by hand ends
// the automatic return to the starting mix, which would undo it.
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
	return s.change(ctx, id, func(p *Portfolio) error {
		if len(p.Orders) >= maxOrders {
			return input("too many waiting orders")
		}
		if o.Side == "sell" {
			x := p.position(sym)
			if x == nil {
				return input("this portfolio holds no " + sym)
			}
			left := x.Value
			for _, w := range p.Orders {
				if w.Symbol == sym && w.Side == "sell" {
					if left -= w.Amount; w.All {
						left = 0
					}
				}
			}
			if left <= 0 || o.Amount > left {
				return input(fmt.Sprintf("only %s of %s is left to sell", max(left, 0), sym))
			}
		} else {
			if free := p.free(); o.Amount > free {
				return input(fmt.Sprintf("only %s is free to invest", free))
			}
			if p.position(sym) == nil && len(p.Positions) >= maxHoldings {
				return input(fmt.Sprintf("at most %d stocks", maxHoldings))
			}
		}
		p.Rebalance = "none"
		p.add(Order{Symbol: sym, Side: o.Side, Amount: o.Amount, All: o.All}, s.o.Now())
		return nil
	})
}

// Cancel removes a waiting order.
func (s *Service) Cancel(ctx context.Context, id, order int64) error {
	return s.change(ctx, id, func(p *Portfolio) error {
		n := len(p.Orders)
		p.Orders = slices.DeleteFunc(p.Orders, func(o Order) bool { return o.ID == order })
		if len(p.Orders) == n {
			return ErrNotFound
		}
		return nil
	})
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
	all := s.all
	s.mu.Unlock()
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
	closing := s.closing(ctx, from, now)
	var errs []error
	for _, seen := range all {
		err := s.change(ctx, seen.ID, func(p *Portfolio) error {
			view, need := px, p.symbols()
			for _, sym := range need {
				if !slices.Contains(symbols, sym) { // ordered during the download
					return fmt.Errorf("%s: %s was just added; trying again later", p.Name, sym)
				}
			}
			// A day is processed once, so the newest one waits until every
			// stock that still trades has its close.
			late := px.late(need)
			if late != "" {
				view = px.without(1)
			}
			if err := p.advance(view, closing); err != nil {
				return fmt.Errorf("%s: %w", p.Name, err)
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
	if s.o.Sync != nil {
		cal, err := s.o.Sync(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("trading calendar: %w", err))
		} else if d := longterm.LastSessionBefore(cal, closingDay(now)); d > px.dates[len(px.dates)-1] {
			errs = append(errs, fmt.Errorf("the %s closing prices are not in yet; trying again later", d))
		}
	}
	return errors.Join(errs...)
}

// closing tells when trading ended on a day. Days the calendar does not have
// count as half days (1 PM), so no order is carried out at a close it may
// have missed.
func (s *Service) closing(ctx context.Context, from, to time.Time) func(string) time.Time {
	var cal *market.Calendar
	if s.o.Calendar != nil {
		c, err := s.o.Calendar(ctx, from, to)
		if err != nil {
			s.o.Logger.Warn("paper portfolios: trading calendar", "err", err)
		} else {
			cal = c
		}
	}
	return func(date string) time.Time {
		if cal != nil {
			if x, ok := cal.SessionOn(date); ok {
				return x.Close
			}
		}
		d, err := time.ParseInLocation(time.DateOnly, date, market.Exchange)
		if err != nil {
			return time.Time{}
		}
		return time.Date(d.Year(), d.Month(), d.Day(), 13, 0, 0, 0, market.Exchange)
	}
}
