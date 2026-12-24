// Package autoinvest buys funds, or mixes the owner chose, with a fixed amount
// every month in its own Alpaca account (D-077). There can be several plans;
// they share the account, the lock and one total limit (D-082). It holds what
// it buys; only the owner sells.
//
// It has nothing in common with the trading strategy's broker: its own
// account and keys, its own switch (AUTOINVEST_MODE), its own lock and its own
// spending limit. In live mode a purchase needs all of: AUTOINVEST_MODE=live,
// live keys in the Keychain, AUTOINVEST_DRY_RUN=false and the owner's typed
// phrase, which names the monthly amount of all plans and the total limit. Nothing in the app arms
// itself, and AI has no part in any of it.
//
// An order is saved before it is sent and has an id made from the book, the
// plan and the month, so a restart, a lost answer or an old database never
// buys twice.
package autoinvest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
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
	keyPlans   = "autoinvest.plans"
	keyOldPlan = "autoinvest.plan" // the single plan before D-082
	keyLock    = "autoinvest.lock"
	keyTests   = "autoinvest.tests"
	keyBook    = "autoinvest.book." // + mode
)

const (
	maxHoldings             = 10
	maxPlans                = 10
	maxDay                  = 28
	minOrder    money.Cents = 100
	maxLimit    money.Cents = 10_000_000 // $100,000
	keepPoints              = 2600       // ten years of trading days
)

// Order is one order at Alpaca. It is saved before it is sent.
type Order struct {
	ClientID  string       `json:"client_id"`
	Plan      int          `json:"plan"`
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

// Purchase is one plan's in one month.
type Purchase struct {
	Plan    int         `json:"plan"`
	Name    string      `json:"plan_name"` // at the time
	Period  string      `json:"period"`    // YYYY-MM
	Started time.Time   `json:"started_at"`
	Amount  money.Cents `json:"amount_cents"`
	Manual  bool        `json:"manual,omitempty"` // the owner pressed Buy now
	Parts   []Part      `json:"parts"`
	Done    bool        `json:"done"`
	Spent   money.Cents `json:"spent_cents"`
	Note    string      `json:"note,omitempty"`
}

// Holding is what one plan bought of a symbol. Two plans can hold the same
// one; the account has them as one position. Plan is 0 for something the owner
// accepted that no plan buys.
type Holding struct {
	Plan   int          `json:"plan"`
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
	Plan   int         `json:"plan"`
	Symbol string      `json:"symbol"`
	Qty    string      `json:"qty"`
	Limit  money.Cents `json:"limit_price_cents"`
}

// Book is everything that happened in one account.
type Book struct {
	// ID is random and part of every order's id (adopt).
	ID        string `json:"id,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	// Starts is, per plan, the first day a scheduled purchase may belong to:
	// switching a plan on or arming never makes up for an earlier day.
	Starts    map[int]string `json:"starts,omitempty"`
	From      string         `json:"from,omitempty"` // the same, from before there were several plans
	Holdings  []*Holding     `json:"holdings"`
	Purchases []*Purchase    `json:"purchases"` // oldest first
	Orders    []*Order       `json:"orders"`    // oldest first
	Points    []Point        `json:"points"`
	// Realized is the result of everything sold.
	Realized money.Cents `json:"realized_cents"`
	// BenchShares is what the same money would have bought of SPY, BenchOwed
	// the part not converted yet because SPY had no price at that moment.
	BenchShares money.Shares `json:"benchmark_shares"`
	BenchOwed   money.Cents  `json:"benchmark_owed_cents"`
	BenchPrice  money.Cents  `json:"benchmark_price_cents"`
	// Halted is set when the account does not hold what this book says; only
	// the owner clears it.
	Halted  []string   `json:"halted,omitempty"`
	DryRuns []DryOrder `json:"dry_runs,omitempty"`
	// DryPeriods is, per plan, the last month logged in dry run.
	DryPeriods map[int]string `json:"dry_periods,omitempty"`
	// Warned is, per plan, the last hold-up the owner was told about.
	Warned map[int]string `json:"warned_plans,omitempty"`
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
	waiting   map[int]string // per plan
	testAfter time.Time

	// mu guards the plans, the lock and the snapshot the dashboard reads. It is
	// never held during a network call, so disarming does not wait.
	mu    sync.Mutex
	plans Plans
	lock  Lock
	tests map[string]Test // by mix
	snap  snapshot
}

type snapshot struct {
	Book      Book
	Connected bool
	Error     string
	Cash      money.Cents
	Problems  []string
	Checked   *time.Time
	Waiting   map[int]string
}

// InputError is a message about what the owner asked for.
type InputError string

func (e InputError) Error() string { return string(e) }

func refuse(format string, a ...any) error { return InputError(fmt.Sprintf(format, a...)) }

// New loads the saved state. A live lock that does not match the plans or this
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
	s := &Service{o: o, book: &Book{}, connErr: o.APIError, waiting: map[int]string{}, tests: map[string]Test{}}
	kv, err := o.Store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	for key, into := range map[string]any{keyLock: &s.lock, keyTests: &s.tests, keyBook + o.Mode: s.book} {
		if raw := kv[key]; raw != "" {
			if err := json.Unmarshal([]byte(raw), into); err != nil {
				return nil, fmt.Errorf("autoinvest: %s unreadable: %w", key, err)
			}
		}
	}
	var old bool
	if s.plans, old, err = loadPlans(kv); err != nil {
		return nil, err
	}
	plans, changed, err := s.book.adopt(s.plans, old, o.Now())
	if err != nil {
		return nil, err
	}
	if s.plans = plans; changed { // plans and book in one go: they name each other
		if err := s.takeOver(ctx); err != nil {
			return nil, err
		}
		if !old && len(plans.List) > 0 {
			go s.o.Alert(context.WithoutCancel(ctx), "Monthly investing paused", "An older version of the app ran in between. Check the plans on the Monthly investing page and switch them on again.")
		}
	}
	if s.lock.Armed {
		why := ""
		switch {
		case o.Mode != ModeLive:
			why = "monthly investing no longer uses real money"
		case !s.lock.covers(s.plans):
			why = "the plans changed; arm again"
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
	x := snapshot{Connected: s.connected, Error: s.connErr, Cash: s.cash, Problems: slices.Clone(s.problems), Waiting: maps.Clone(s.waiting)}
	_ = json.Unmarshal(b, &x.Book)
	if !s.refreshed.IsZero() {
		t := s.refreshed.UTC()
		x.Checked = &t
	}
	s.mu.Lock()
	s.snap = x
	s.mu.Unlock()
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

// PlanView is a plan with what it holds and does next.
type PlanView struct {
	Plan
	Value       money.Cents `json:"value_cents"`
	Cost        money.Cents `json:"cost_cents"`
	Test        *Test       `json:"test"`
	Waiting     string      `json:"waiting,omitempty"` // what a due purchase waits for
	NextDate    string      `json:"next_date,omitempty"`
	NextParts   []Part      `json:"next_parts"`   // what Buy now or the next purchase buys, at today's values
	MonthBought bool        `json:"month_bought"` // this month's purchase was made or is running
}

// View is GET /api/v1/autoinvest.
type View struct {
	Mode         string       `json:"mode"`
	DryRun       bool         `json:"dry_run"`
	Connected    bool         `json:"connected"`
	Error        string       `json:"error,omitempty"`
	CheckedAt    *time.Time   `json:"checked_at,omitempty"`
	Cash         money.Cents  `json:"cash_cents"`
	Plans        []PlanView   `json:"plans"`
	Limit        money.Cents  `json:"limit_cents"`   // of all plans together
	Monthly      money.Cents  `json:"monthly_cents"` // of all plans, paused ones too
	Lock         Lock         `json:"lock"`
	Phrase       string       `json:"phrase,omitempty"`
	CanArm       bool         `json:"can_arm"`
	Requirements []Item       `json:"requirements"`
	Blocked      string       `json:"blocked,omitempty"` // why nothing is bought now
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
	x, plans, lock, tests := s.snap, s.plans, s.lock, s.tests
	s.mu.Unlock()
	lock.Nonce = ""
	now := s.o.Now()
	v := View{Mode: s.o.Mode, DryRun: s.o.Mode == ModeLive && s.o.DryRun, Connected: x.Connected, Error: x.Error, CheckedAt: x.Checked, Cash: x.Cash,
		Plans: []PlanView{}, Limit: plans.Limit, Monthly: plans.monthly(), Lock: lock, Problems: x.Problems, Halted: len(x.Book.Halted) > 0, Totals: x.Book.totals(),
		Holdings: x.Book.Holdings, Points: x.Book.Points, Benchmark: invest.Benchmark, Requirements: []Item{}}
	if v.Halted {
		v.Problems = x.Book.Halted
	}
	v.Purchases, v.Orders, v.DryRuns = newest(x.Book.Purchases, 60), newest(x.Book.Orders, 24), newest(x.Book.DryRuns, 24)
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
	cal := s.calendar(ctx)
	v.MarketOpen = cal != nil && cal.IsOpen(now)
	for _, p := range plans.List {
		held := x.Book.of(p.ID)
		pv := PlanView{Plan: p, Waiting: x.Waiting[p.ID], NextParts: allocate(p.Amount, p.Targets, held), MonthBought: x.Book.purchase(p.ID, periodOf(now)) != nil}
		for _, h := range held {
			pv.Value += h.Value
			pv.Cost += h.Cost
		}
		if t, ok := tests[p.mix()]; ok {
			pv.Test = &t
		}
		if pv.NextParts == nil {
			pv.NextParts = []Part{}
		}
		if p.On {
			pv.NextDate = x.Book.next(p, now, cal, v.DryRun)
		}
		v.Plans = append(v.Plans, pv)
	}
	v.Blocked = s.blocked(ctx, len(x.Book.Halted) > 0)
	if s.o.Mode == ModeLive {
		v.Requirements = s.requirements(ctx, x)
		if len(plans.List) > 0 {
			v.Phrase = Phrase(plans)
		}
		v.CanArm = len(plans.List) > 0 && !lock.Armed && !s.o.DryRun && len(unmet(v.Requirements)) == 0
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

// testMixes looks every plan's mix up on past prices once, and again after a
// change.
func (s *Service) testMixes(ctx context.Context) {
	now := s.o.Now()
	s.mu.Lock()
	plans, have := s.plans, maps.Clone(s.tests)
	s.mu.Unlock()
	if s.o.Simulate == nil || now.Before(s.testAfter) {
		return
	}
	tests, added := map[string]Test{}, false
	for _, p := range plans.List {
		mix := p.mix()
		if t, ok := have[mix]; ok {
			tests[mix] = t
			continue
		}
		r, err := s.o.Simulate(ctx, p.Targets)
		if err != nil {
			s.o.Logger.Warn("monthly investing: test on past prices", "plan", p.ID, "err", err)
			s.testAfter = now.Add(15 * time.Minute)
			continue
		}
		tests[mix] = Test{Mix: mix, At: now.UTC(), From: r.From, To: r.To, PerYear: finite(r.Stats.CAGR), Drop: finite(r.Stats.MaxDrawdown),
			BenchPerYear: finite(r.BenchmarkStats.CAGR), BenchDrop: finite(r.BenchmarkStats.MaxDrawdown)}
		added = true
	}
	if !added {
		return
	}
	if err := s.put(ctx, keyTests, tests); err != nil {
		s.testAfter = now.Add(15 * time.Minute)
		s.o.Logger.Warn("monthly investing: test on past prices", "err", err)
		return
	}
	s.mu.Lock()
	s.tests = tests
	s.mu.Unlock()
}

func finite(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return x
}
