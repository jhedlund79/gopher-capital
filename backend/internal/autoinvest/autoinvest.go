// Package autoinvest buys a fund, or a mix the owner chose, with a fixed
// amount every month in its own Alpaca account (D-077). It holds what it buys;
// only the owner sells.
//
// It has nothing in common with the trading strategy's broker: its own
// account and keys, its own switch (AUTOINVEST_MODE), its own lock and its own
// spending limit. In live mode a purchase needs all of: AUTOINVEST_MODE=live,
// live keys in the Keychain, AUTOINVEST_DRY_RUN=false and the owner's typed
// phrase, which names the monthly amount and the limit. Nothing in the app arms
// itself, and AI has no part in any of it.
//
// An order is saved before it is sent and has an id made from the month, so a
// restart, a lost answer or an old database never buys twice.
package autoinvest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Modes (AUTOINVEST_MODE).
const (
	ModeOff   = "off"
	ModePaper = "paper"
	ModeLive  = "live"
)

// Settings keys. Paper and real purchases are never in the same book.
const (
	keyPlan = "autoinvest.plan"
	keyLock = "autoinvest.lock"
	keyTest = "autoinvest.test"
	keyBook = "autoinvest.book." // + mode
)

const (
	maxHoldings             = 10
	maxDay                  = 28
	minOrder    money.Cents = 100
	maxLimit    money.Cents = 10_000_000 // $100,000
	keepPoints              = 2600       // ten years of trading days
)

// Plan is what the owner wants bought.
type Plan struct {
	Targets []invest.Target `json:"holdings"`
	// Amount is invested every month, Limit is the most that may be invested
	// at one time (what was paid for the holdings plus open purchases).
	Amount money.Cents `json:"amount_cents"`
	Limit  money.Cents `json:"limit_cents"`
	Day    int         `json:"day"` // of the month, or the next trading day
	On     bool        `json:"on"`
}

func (p Plan) mix() string {
	parts := make([]string, len(p.Targets))
	for i, t := range p.Targets {
		parts[i] = fmt.Sprintf("%s:%d", t.Symbol, t.WeightBps)
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// Order is one order at Alpaca. It is saved before it is sent.
type Order struct {
	ClientID  string       `json:"client_id"`
	Period    string       `json:"period,omitempty"` // of a purchase
	Symbol    string       `json:"symbol"`
	Side      string       `json:"side"`
	Qty       string       `json:"qty"`
	Limit     money.Cents  `json:"limit_price_cents,omitempty"`
	Amount    money.Cents  `json:"amount_cents,omitempty"` // the most it can cost
	CreatedAt time.Time    `json:"created_at"`
	Open      bool         `json:"open"`
	Status    string       `json:"status"` // sending, then Alpaca's
	Note      string       `json:"note,omitempty"`
	AlpacaID  string       `json:"alpaca_id,omitempty"`
	Filled    money.Shares `json:"filled_qty"`
	Total     money.Cents  `json:"filled_cents"`
}

// Part is one holding's share of a month's purchase.
type Part struct {
	Symbol string      `json:"symbol"`
	Amount money.Cents `json:"amount_cents"`
	Spent  money.Cents `json:"spent_cents"`
	Note   string      `json:"note,omitempty"` // why nothing was bought at the last try
}

// Purchase is one month's.
type Purchase struct {
	Period  string      `json:"period"` // YYYY-MM
	Started time.Time   `json:"started_at"`
	Amount  money.Cents `json:"amount_cents"`
	Manual  bool        `json:"manual,omitempty"` // the owner pressed Buy now
	Parts   []Part      `json:"parts"`
	Done    bool        `json:"done"`
	Spent   money.Cents `json:"spent_cents"`
	Note    string      `json:"note,omitempty"`
}

// Holding is one position of the account.
type Holding struct {
	Symbol string       `json:"symbol"`
	Qty    money.Shares `json:"qty"`
	Cost   money.Cents  `json:"cost_cents"`
	Value  money.Cents  `json:"value_cents"`
}

// Point is the state after one trading day.
type Point struct {
	Date      string      `json:"date"`
	Value     money.Cents `json:"value_cents"`
	Cost      money.Cents `json:"cost_cents"`
	Benchmark money.Cents `json:"benchmark_cents"`
}

// DryOrder is an order dry run logged instead of sending.
type DryOrder struct {
	At     time.Time   `json:"at"`
	Symbol string      `json:"symbol"`
	Qty    string      `json:"qty"`
	Limit  money.Cents `json:"limit_price_cents"`
}

// Book is everything that happened in one account.
type Book struct {
	AccountID string `json:"account_id,omitempty"`
	// From is the first day a scheduled purchase may belong to: switching the
	// plan on or arming never makes up for an earlier day.
	From      string      `json:"from,omitempty"`
	Holdings  []*Holding  `json:"holdings"`
	Purchases []*Purchase `json:"purchases"` // oldest first
	Orders    []*Order    `json:"orders"`    // oldest first
	Points    []Point     `json:"points"`
	// Realized is the result of everything sold.
	Realized money.Cents `json:"realized_cents"`
	// BenchShares is what the same money would have bought of SPY, BenchOwed
	// the part not converted yet because SPY had no price at that moment.
	BenchShares money.Shares `json:"benchmark_shares"`
	BenchOwed   money.Cents  `json:"benchmark_owed_cents"`
	BenchPrice  money.Cents  `json:"benchmark_price_cents"`
	// Halted is set when the account does not hold what this book says; only
	// the owner clears it.
	Halted    []string   `json:"halted,omitempty"`
	DryRuns   []DryOrder `json:"dry_runs,omitempty"`
	DryPeriod string     `json:"dry_period,omitempty"`
	// Warned is the last hold-up the owner was told about.
	Warned string `json:"warned,omitempty"`
}

// Test is what the mix did in the past, next to SPY.
type Test struct {
	Mix          string    `json:"mix"`
	At           time.Time `json:"at"`
	From         string    `json:"from"`
	To           string    `json:"to"`
	PerYear      float64   `json:"per_year"`
	Drop         float64   `json:"worst_drop"`
	BenchPerYear float64   `json:"benchmark_per_year"`
	BenchDrop    float64   `json:"benchmark_worst_drop"`
}

// Item is one requirement for arming.
type Item struct {
	Title  string `json:"title"`
	Met    bool   `json:"met"`
	Detail string `json:"detail"`
}

// Store is the settings key/value table.
type Store interface {
	Settings(ctx context.Context) (map[string]string, error)
	PutSettings(ctx context.Context, kv map[string]string, now time.Time) error
}

// Options builds a Service.
type Options struct {
	Store Store
	Mode  string
	// DryRun (live only) logs orders and sends none.
	DryRun bool
	// API is this feature's own Alpaca account; nil with APIError set when it
	// could not be set up.
	API      alpacapaper.API
	APIError string
	// OtherAccount is the id of the account the trading strategy uses ("" when
	// it uses none). Both in one account would halt each other.
	OtherAccount func(ctx context.Context) (string, error)
	Quotes       func(ctx context.Context, symbols []string) (map[string]market.QuoteResult, error)
	Calendar     func(ctx context.Context) (*market.Calendar, error)
	Data         invest.Data
	Simulate     func(ctx context.Context, targets []invest.Target) (*invest.Simulation, error)
	// Kill returns why the kill switch blocks purchases, or "".
	Kill func(ctx context.Context) (string, error)
	// Shared are the requirements that are not about this feature alone:
	// kill switch tested, alerts on the phone, backups and so on.
	Shared func(ctx context.Context) ([]Item, error)
	// MarkerPath is the arming marker file, outside the database.
	MarkerPath string
	Alert      func(ctx context.Context, title, body string)
	Audit      func(ctx context.Context, action string, details map[string]any)
	Now        func() time.Time
	Logger     *slog.Logger
}

// Service runs the plan.
type Service struct {
	o Options
	// op lets one operation with network calls run at a time. book, cash and
	// the other fields up to mu belong to it.
	op        sync.Mutex
	book      *Book
	connected bool
	connErr   string
	cash      money.Cents
	problems  []string // the last comparison with the account
	mismatch  int      // comparisons in a row that found a difference
	refreshed time.Time
	waiting   string
	testAfter time.Time

	// mu guards the plan, the lock and the snapshot the dashboard reads. It is
	// never held during a network call, so disarming does not wait.
	mu   sync.Mutex
	plan *Plan
	lock Lock
	test *Test
	snap snapshot
}

type snapshot struct {
	Book      Book
	Connected bool
	Error     string
	Cash      money.Cents
	Problems  []string
	Checked   *time.Time
	Waiting   string
}

// InputError is a message about what the owner asked for.
type InputError string

func (e InputError) Error() string { return string(e) }

func refuse(format string, a ...any) error { return InputError(fmt.Sprintf(format, a...)) }

// New loads the saved state. A live lock that does not match the plan or this
// installation is taken off.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.Store == nil {
		return nil, errors.New("autoinvest: store required")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Alert == nil {
		o.Alert = func(context.Context, string, string) {}
	}
	if o.Audit == nil {
		o.Audit = func(context.Context, string, map[string]any) {}
	}
	s := &Service{o: o, book: &Book{}, connErr: o.APIError}
	kv, err := o.Store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	for key, into := range map[string]any{keyPlan: &s.plan, keyLock: &s.lock, keyTest: &s.test, keyBook + o.Mode: s.book} {
		if raw := kv[key]; raw != "" {
			if err := json.Unmarshal([]byte(raw), into); err != nil {
				return nil, fmt.Errorf("autoinvest: %s unreadable: %w", key, err)
			}
		}
	}
	if s.lock.Armed {
		why := ""
		switch {
		case o.Mode != ModeLive:
			why = "monthly investing no longer uses real money"
		case s.plan == nil || !s.lock.covers(*s.plan):
			why = "the plan changed; arm again"
		case !s.markerMatches():
			why = "the arming record does not match this installation (database restored or copied?); arm again"
		}
		if why != "" {
			if err := s.disarm(ctx, why, "startup"); err != nil {
				return nil, err
			}
		}
	}
	s.publish()
	return s, nil
}

func (s *Service) today() string { return market.ExchangeDate(s.o.Now()) }

func (s *Service) put(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.o.Store.PutSettings(ctx, map[string]string{key: string(b)}, s.o.Now().UTC())
}

// save stores the book and shows it. Call with op held.
func (s *Service) save(ctx context.Context) error {
	s.publish()
	return s.put(context.WithoutCancel(ctx), keyBook+s.o.Mode, s.book)
}

// publish copies the state for the dashboard.
func (s *Service) publish() {
	b, _ := json.Marshal(s.book)
	x := snapshot{Connected: s.connected, Error: s.connErr, Cash: s.cash, Problems: slices.Clone(s.problems), Waiting: s.waiting}
	_ = json.Unmarshal(b, &x.Book)
	if !s.refreshed.IsZero() {
		t := s.refreshed.UTC()
		x.Checked = &t
	}
	s.mu.Lock()
	s.snap = x
	s.mu.Unlock()
}

func (s *Service) currentPlan() (Plan, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plan == nil {
		return Plan{}, false
	}
	return *s.plan, true
}

var symbolRE = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)

func (p *Plan) clean() error {
	if len(p.Targets) == 0 {
		return refuse("pick at least one fund or stock")
	}
	if len(p.Targets) > maxHoldings {
		return refuse("at most %d funds or stocks", maxHoldings)
	}
	sum, out := 0, []invest.Target{}
	for _, t := range p.Targets {
		t.Symbol = strings.ToUpper(strings.TrimSpace(t.Symbol))
		if !symbolRE.MatchString(t.Symbol) {
			return refuse("%q is not a ticker", t.Symbol)
		}
		if slices.ContainsFunc(out, func(x invest.Target) bool { return x.Symbol == t.Symbol }) {
			return refuse("%s is in the list twice", t.Symbol)
		}
		if t.WeightBps < 1 || t.WeightBps > 10_000 {
			return refuse("give %s a share above 0%% and up to 100%%", t.Symbol)
		}
		sum += t.WeightBps
		out = append(out, t)
	}
	// Equal thirds add up to 99.99%.
	if sum < 9_950 || sum > 10_000 {
		return refuse("the shares add up to %.2f%%; they must add up to 100%%", float64(sum)/100)
	}
	p.Targets = out
	switch {
	case p.Amount < minOrder*money.Cents(len(out)):
		return refuse("invest at least $1 a month for each fund or stock")
	case p.Limit > maxLimit:
		return refuse("the limit can be at most %s", maxLimit)
	case p.Amount > p.Limit:
		return refuse("the monthly amount is higher than the limit")
	case p.Day < 1 || p.Day > maxDay:
		return refuse("the day of the month must be 1 to %d", maxDay)
	}
	return nil
}

// SavePlan saves the plan. Raising the amount or the limit, or another mix,
// disarms. What is held is never sold, and a purchase in progress stops.
func (s *Service) SavePlan(ctx context.Context, p Plan) error {
	if err := p.clean(); err != nil {
		return err
	}
	// The plan and the lock change first, so a purchase running right now
	// already meets them at its next order: a changed amount or mix stops it.
	s.mu.Lock()
	old := s.plan
	changed := old == nil || old.mix() != p.mix() || old.Amount != p.Amount || old.Limit != p.Limit
	var err error
	if s.lock.Armed && !s.lock.covers(p) {
		err = s.disarm(ctx, "the plan changed; arm again with the new amounts", "api")
	}
	if err == nil {
		err = s.put(ctx, keyPlan, p)
	}
	if err == nil {
		s.plan = &p
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.o.Audit(ctx, "autoinvest_plan", map[string]any{"mix": p.mix(), "amount_cents": int64(p.Amount), "limit_cents": int64(p.Limit), "day": p.Day, "on": p.On})
	s.op.Lock()
	defer s.op.Unlock()
	if p.On && (old == nil || !old.On || old.Day != p.Day) {
		s.book.From = s.today()
	}
	if old != nil && (changed || !p.On) {
		s.stopPurchase(ctx, "stopped: the plan changed")
	}
	s.waiting = ""
	return s.save(ctx)
}

// Totals of the account.
type Totals struct {
	Value     money.Cents `json:"value_cents"`
	Cost      money.Cents `json:"cost_cents"`
	Gain      money.Cents `json:"gain_cents"`
	Return    float64     `json:"return"`
	Benchmark money.Cents `json:"benchmark_cents"`
	BenchRet  float64     `json:"benchmark_return"`
	Realized  money.Cents `json:"realized_cents"`
}

func (b *Book) totals() (t Totals) {
	for _, h := range b.Holdings {
		t.Value += h.Value
		t.Cost += h.Cost
	}
	t.Gain, t.Realized = t.Value-t.Cost, b.Realized
	t.Benchmark = money.ValueDown(b.BenchPrice, b.BenchShares) + b.BenchOwed
	if t.Cost > 0 {
		t.Return = float64(t.Value)/float64(t.Cost) - 1
		t.BenchRet = float64(t.Benchmark)/float64(t.Cost) - 1
	}
	return t
}

// View is GET /api/v1/autoinvest.
type View struct {
	Mode         string       `json:"mode"`
	DryRun       bool         `json:"dry_run"`
	Connected    bool         `json:"connected"`
	Error        string       `json:"error,omitempty"`
	CheckedAt    *time.Time   `json:"checked_at,omitempty"`
	Cash         money.Cents  `json:"cash_cents"`
	Plan         *Plan        `json:"plan"`
	Lock         Lock         `json:"lock"`
	Phrase       string       `json:"phrase,omitempty"`
	CanArm       bool         `json:"can_arm"`
	Requirements []Item       `json:"requirements"`
	Test         *Test        `json:"test"`
	Blocked      string       `json:"blocked,omitempty"` // why nothing is bought now
	Waiting      string       `json:"waiting,omitempty"` // what a due purchase waits for
	NextDate     string       `json:"next_date,omitempty"`
	NextParts    []Part       `json:"next_parts"`   // what Buy now or the next purchase buys, at today's values
	MonthBought  bool         `json:"month_bought"` // this month's purchase was made or is running
	Problems     []string     `json:"problems"`
	Halted       bool         `json:"halted"`
	Totals       Totals       `json:"totals"`
	Holdings     []*Holding   `json:"holdings"`
	Purchases    []*Purchase  `json:"purchases"` // newest first
	Orders       []*Order     `json:"orders"`    // newest first
	Points       []Point      `json:"points"`
	DryRuns      []DryOrder   `json:"dry_runs"` // newest first
	MarketOpen   bool         `json:"market_open"`
	Benchmark    string       `json:"benchmark"`
	Mixes        []invest.Mix `json:"mixes"`
}

// View builds the dashboard view. It sends nothing to Alpaca.
func (s *Service) View(ctx context.Context) View {
	s.mu.Lock()
	x, plan, lock, test := s.snap, s.plan, s.lock, s.test
	s.mu.Unlock()
	lock.Nonce = ""
	now := s.o.Now()
	v := View{Mode: s.o.Mode, DryRun: s.o.Mode == ModeLive && s.o.DryRun, Connected: x.Connected, Error: x.Error, CheckedAt: x.Checked, Cash: x.Cash,
		Plan: plan, Lock: lock, Test: test, Waiting: x.Waiting, Problems: x.Problems, Halted: len(x.Book.Halted) > 0, Totals: x.Book.totals(),
		Holdings: x.Book.Holdings, Points: x.Book.Points, Benchmark: invest.Benchmark, Requirements: []Item{}, NextParts: []Part{}, MonthBought: x.Book.purchase(periodOf(now)) != nil}
	if v.Halted {
		v.Problems = x.Book.Halted
	}
	v.Purchases, v.Orders, v.DryRuns = newest(x.Book.Purchases, 24), newest(x.Book.Orders, 24), newest(x.Book.DryRuns, 24)
	if v.Holdings == nil {
		v.Holdings = []*Holding{}
	}
	if v.Points == nil {
		v.Points = []Point{}
	}
	if v.Problems == nil {
		v.Problems = []string{}
	}
	for _, m := range invest.Mixes {
		if len(m.Holdings) <= maxHoldings {
			v.Mixes = append(v.Mixes, m)
		}
	}
	if plan != nil {
		if test != nil && test.Mix != plan.mix() {
			v.Test = nil
		}
		if parts := allocate(plan.Amount, plan.Targets, x.Book.Holdings); parts != nil {
			v.NextParts = parts
		}
		cal := s.calendar(ctx)
		v.MarketOpen = cal != nil && cal.IsOpen(now)
		if plan.On {
			v.NextDate = x.Book.next(*plan, now, cal, v.DryRun)
		}
	}
	v.Blocked = s.blocked(ctx, len(x.Book.Halted) > 0)
	if s.o.Mode == ModeLive {
		v.Requirements = s.requirements(ctx, x)
		if plan != nil {
			v.Phrase = Phrase(*plan)
		}
		v.CanArm = plan != nil && !lock.Armed && !s.o.DryRun && len(unmet(v.Requirements)) == 0
	}
	return v
}

func newest[T any](in []T, n int) []T {
	out := slices.Clone(in[max(0, len(in)-n):])
	slices.Reverse(out)
	if out == nil {
		out = []T{}
	}
	return out
}

// Running returns the days and mode for the daily summary; ok is false
// before the first purchase.
func (s *Service) Running() (live bool, pts []Point, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.o.Mode == ModeLive, s.snap.Book.Points, s.o.Mode != ModeOff && len(s.snap.Book.Points) > 0 && len(s.snap.Book.Holdings) > 0
}

func (s *Service) calendar(ctx context.Context) *market.Calendar {
	if s.o.Calendar == nil {
		return nil
	}
	cal, err := s.o.Calendar(ctx)
	if err != nil {
		s.o.Logger.Warn("monthly investing: trading calendar", "err", err)
		return nil
	}
	return cal
}

// testMix looks the mix up on past prices once, and again after a change.
func (s *Service) testMix(ctx context.Context) {
	p, ok := s.currentPlan()
	now := s.o.Now()
	s.mu.Lock()
	have := s.test != nil && ok && s.test.Mix == p.mix()
	s.mu.Unlock()
	if !ok || have || s.o.Simulate == nil || now.Before(s.testAfter) {
		return
	}
	s.testAfter = now.Add(15 * time.Minute)
	r, err := s.o.Simulate(ctx, p.Targets)
	if err != nil {
		s.o.Logger.Warn("monthly investing: test on past prices", "err", err)
		return
	}
	t := &Test{Mix: p.mix(), At: now.UTC(), From: r.From, To: r.To, PerYear: finite(r.Stats.CAGR), Drop: finite(r.Stats.MaxDrawdown),
		BenchPerYear: finite(r.BenchmarkStats.CAGR), BenchDrop: finite(r.BenchmarkStats.MaxDrawdown)}
	if err := s.put(ctx, keyTest, t); err != nil {
		s.o.Logger.Warn("monthly investing: test on past prices", "err", err)
		return
	}
	s.mu.Lock()
	s.test = t
	s.mu.Unlock()
}

func finite(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return x
}
