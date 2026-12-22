package daily

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Data downloads adjusted daily bars, today's from the evening on
// (market.Service).
type Data interface {
	AdjustedDailyClosed(ctx context.Context, symbols []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error)
}

// Store keeps the paper run and the latest backtest across restarts.
type Store interface {
	LoadDaily(ctx context.Context, key string) ([]byte, bool, error)
	SaveDaily(ctx context.Context, key string, body []byte, now time.Time) error
}

// Paper is a rule followed forward with virtual money.
type Paper struct {
	Book
	Active    bool       `json:"active"`
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at,omitempty"`
}

// Status describes the running job.
type Status struct {
	Running   bool   `json:"running"`
	Kind      string `json:"kind,omitempty"` // backtest | paper
	LastError string `json:"last_error,omitempty"`
}

// View is GET /api/v1/daily.
type View struct {
	Available bool      `json:"available"`
	Rules     []Rule    `json:"rules"`
	Benchmark string    `json:"benchmark"`
	Status    Status    `json:"status"`
	Backtest  *Backtest `json:"backtest"`
	Paper     *Paper    `json:"paper"`
	// Symbols are the ones a backtest of the current strategy needs to count.
	Symbols []string `json:"symbols,omitempty"`
}

// Errors returned by the controls.
var (
	ErrBusy        = errors.New("a daily-strategy job is already running")
	ErrUnavailable = errors.New("Alpaca market data is not configured")
	ErrPaperExists = errors.New("a paper run already exists; confirm replacing it to start again")
	ErrNoPaper     = errors.New("no paper run is active")
)

const (
	keyBacktest = "backtest"
	keyPaper    = "paper"
)

// historyStart is before Alpaca's oldest daily bars.
var historyStart = time.Date(2015, 12, 1, 0, 0, 0, 0, time.UTC)

// Options builds a Service.
type Options struct {
	Base  context.Context
	Data  Data // nil without Alpaca keys
	Store Store
	Now   func() time.Time
	// Calendar tells which days traded (optional).
	Calendar func(ctx context.Context) (*market.Calendar, error)
	// Symbols are those of the current strategy, which its backtest needs.
	Symbols func() []string
	// Intraday returns the current strategy's longest saved backtest, or nil.
	Intraday func(ctx context.Context) (*Intraday, error)
	// MonthlyData is the price of the real-time feed the daily rules do without.
	MonthlyData money.Cents
	Logger      *slog.Logger
}

// Service runs the backtest and the paper run in the background, one at a time.
type Service struct {
	o Options

	mu       sync.Mutex
	status   Status
	backtest *Backtest
	// paper is replaced, never changed in place, so View can share it.
	paper   *Paper
	checked string // closingDay of the last successful paper update
}

// New builds a Service and loads saved state.
func New(ctx context.Context, o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Base == nil {
		o.Base = context.Background()
	}
	s := &Service{o: o}
	if o.Store != nil {
		load := func(key string, v any) bool {
			b, ok, err := o.Store.LoadDaily(ctx, key)
			if err == nil && ok {
				err = json.Unmarshal(b, v)
			}
			if err != nil {
				o.Logger.Warn("load daily-strategy state", "key", key, "err", err)
			}
			return ok && err == nil
		}
		var b Backtest
		if load(keyBacktest, &b) {
			s.backtest = &b
		}
		var p Paper
		if load(keyPaper, &p) {
			s.paper = &p
		}
	}
	return s
}

// View returns the current state.
func (s *Service) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := View{Available: s.o.Data != nil, Rules: PaperRules(), Benchmark: Benchmark, Status: s.status, Backtest: s.backtest, Paper: s.paper}
	if s.o.Symbols != nil {
		v.Symbols = s.o.Symbols()
	}
	return v
}

func (s *Service) save(ctx context.Context, key string, v any) error {
	if s.o.Store == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.o.Store.SaveDaily(ctx, key, b, s.o.Now())
}

func (s *Service) start(kind string, run func(ctx context.Context) error) error {
	if s.o.Data == nil {
		return ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Running {
		return ErrBusy
	}
	s.status = Status{Running: true, Kind: kind}
	go func() {
		ctx, cancel := context.WithTimeout(s.o.Base, 10*time.Minute)
		defer cancel()
		err := run(ctx)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.status.Running = false
		if err != nil {
			s.status.LastError = err.Error()
			s.o.Logger.Warn("daily-strategy job failed", "kind", kind, "err", err)
		}
	}()
	return nil
}

// StartBacktest tests every rule on all daily history Alpaca has.
func (s *Service) StartBacktest() error {
	return s.start("backtest", func(ctx context.Context) error {
		res, err := s.runBacktest(ctx)
		if err != nil {
			return fmt.Errorf("backtest: %w", err)
		}
		if err := s.save(ctx, keyBacktest, res); err != nil {
			return err
		}
		s.mu.Lock()
		s.backtest = &res
		s.mu.Unlock()
		return nil
	})
}

func (s *Service) runBacktest(ctx context.Context) (Backtest, error) {
	bars, feed, note, err := s.o.Data.AdjustedDailyClosed(ctx, AllSymbols(), historyStart, s.o.Now())
	if err != nil {
		return Backtest{}, err
	}
	p, err := BuildPanel(bars)
	if err != nil {
		return Backtest{}, err
	}
	for _, sym := range AllSymbols() {
		if p.Closes[sym] == nil { // the rules would quietly choose from fewer funds
			return Backtest{}, fmt.Errorf("no prices for %s; try again later", sym)
		}
	}
	res, err := RunBacktest(p)
	if err != nil {
		return Backtest{}, err
	}
	res.RanAt, res.Feed, res.Note, res.MonthlyData = s.o.Now().UTC(), feed, note, s.o.MonthlyData
	if s.o.Intraday != nil {
		in, err := s.o.Intraday(ctx)
		if err != nil {
			return Backtest{}, err
		}
		if in != nil {
			if err := res.CompareIntraday(p, *in); err != nil {
				return Backtest{}, err
			}
		}
	}
	return res, nil
}

// StartPaper begins following a rule forward. An existing run is only
// replaced when replace is true.
func (s *Service) StartPaper(ctx context.Context, rule string, capital money.Cents, replace bool) error {
	if s.o.Data == nil {
		return ErrUnavailable
	}
	if _, ok := RuleByID(rule); !ok {
		return fmt.Errorf("unknown rule %q", rule)
	}
	if capital < money.FromDollars(100) || capital > money.FromDollars(1_000_000) {
		return errors.New("capital must be $100 to $1,000,000")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Running {
		return ErrBusy
	}
	if s.paper != nil && !replace {
		return ErrPaperExists
	}
	p := &Paper{Book: *newBook(rule, capital), Active: true, StartedAt: s.o.Now().UTC()}
	if err := s.save(ctx, keyPaper, p); err != nil {
		return err
	}
	s.paper, s.checked = p, ""
	return nil
}

// StopPaper ends the run; its history stays.
func (s *Service) StopPaper(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paper == nil || !s.paper.Active {
		return ErrNoPaper
	}
	if s.status.Running {
		return ErrBusy
	}
	now := s.o.Now().UTC()
	p := &Paper{Book: *s.paper.Book.clone(), StartedAt: s.paper.StartedAt, StoppedAt: &now}
	p.Pending = nil
	if err := s.save(ctx, keyPaper, p); err != nil {
		return err
	}
	s.paper = p
	return nil
}

// Tick brings the paper run up to date in the background: at most one
// successful check per closing day, outside trading hours: in the evening
// after the close or, if the app was off then, before the next open. Failures
// are retried on the next call.
func (s *Service) Tick() {
	now := s.o.Now()
	today := closingDay(now)
	s.mu.Lock()
	due := s.o.Data != nil && s.paper != nil && s.paper.Active && s.checked != today && longterm.Quiet(now) && !s.status.Running
	s.mu.Unlock()
	if !due {
		return
	}
	_ = s.start("paper", func(ctx context.Context) error {
		if err := s.updatePaper(ctx); err != nil {
			return fmt.Errorf("paper run: %w", err)
		}
		s.mu.Lock()
		s.checked = today
		s.mu.Unlock()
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

func (s *Service) updatePaper(ctx context.Context) error {
	s.mu.Lock()
	cur := s.paper
	s.mu.Unlock()
	if cur == nil || !cur.Active { // stopped since it was due
		return nil
	}
	rule, ok := RuleByID(cur.Rule)
	if !ok {
		return fmt.Errorf("unknown rule %q", cur.Rule)
	}
	next := *cur
	next.Book = *cur.Book.clone()
	symbols := slices.Clone(rule.Symbols)
	if !slices.Contains(symbols, Benchmark) {
		symbols = append(symbols, Benchmark)
	}
	now := s.o.Now()
	bars, _, _, err := s.o.Data.AdjustedDailyClosed(ctx, symbols, next.historyFrom(now), now)
	if err != nil {
		return err
	}
	panel, err := BuildPanel(bars)
	if err != nil {
		return err
	}
	// The days come from the benchmark, so its own missing close shows only
	// against the calendar. Deciding on the day before would come too late.
	d, err := s.lastTradingDay(ctx)
	if err != nil {
		return err
	}
	if d > panel.Dates[len(panel.Dates)-1] {
		return fmt.Errorf("the %s closing prices are not in yet; trying again later", d)
	}
	// Each day is processed once, so the newest one waits until every fund
	// that traded the day before has its close.
	if late := missingClose(panel, symbols); late != "" {
		return fmt.Errorf("the newest closing price of %s is not in yet; trying again later", late)
	}
	if err := next.advance(panel, rule, now); err != nil {
		return err
	}
	if err := s.save(ctx, keyPaper, next); err != nil {
		return err
	}
	s.mu.Lock()
	s.paper = &next
	s.mu.Unlock()
	return nil
}

// advance processes the days after LastDate. Only the newest gets a decision:
// on days the app was off, nothing could have been decided in time. A new run
// starts with the newest day.
func (b *Book) advance(p *Panel, rule Rule, now time.Time) error {
	last := len(p.Dates) - 1
	if last < warmup-1 {
		return fmt.Errorf("need %d days of prices, have %d", warmup, last+1)
	}
	for i := range p.Dates {
		if p.Dates[i] <= b.LastDate || b.LastDate == "" && i < last {
			continue
		}
		var at *time.Time
		if i == last {
			at = &now
		} else {
			b.Missed++
		}
		if err := b.step(p, i, rule, at); err != nil {
			return err
		}
	}
	return nil
}

// historyFrom covers the warm-up and every purchase still being valued.
func (b *Book) historyFrom(now time.Time) time.Time {
	from := now.AddDate(-1, -3, 0)
	for _, d := range append([]string{b.BenchSince, b.LastDate}, sinces(b.Positions)...) {
		if t, err := time.ParseInLocation(time.DateOnly, d, market.Exchange); err == nil && t.AddDate(0, 0, -10).Before(from) {
			from = t.AddDate(0, 0, -10)
		}
	}
	return from
}

func sinces(xs []Position) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = x.Since
	}
	return out
}

// missingClose names a fund whose newest close is late, or that the download
// left out.
func missingClose(p *Panel, symbols []string) string {
	i := len(p.Dates) - 1
	for _, s := range symbols {
		if c := p.Closes[s]; c == nil || i > 0 && math.IsNaN(c[i]) && !math.IsNaN(c[i-1]) {
			return s
		}
	}
	return ""
}

// lastTradingDay is the newest trading day that is over, or "" without a
// calendar.
func (s *Service) lastTradingDay(ctx context.Context) (string, error) {
	if s.o.Calendar == nil {
		return "", nil
	}
	cal, err := s.o.Calendar(ctx)
	if err != nil {
		return "", fmt.Errorf("trading calendar: %w", err)
	}
	return longterm.LastSessionBefore(cal, closingDay(s.o.Now())), nil
}
