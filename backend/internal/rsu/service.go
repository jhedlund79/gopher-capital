package rsu

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// Data is the source of closing prices (market.Service).
type Data interface {
	RawDaily(ctx context.Context, symbols []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error)
}

// Store keeps the tracker. SaveBatch writes everything or nothing.
type Store interface {
	Settings(ctx context.Context) (Settings, Quote, bool, error)
	SaveSettings(ctx context.Context, s Settings, q Quote, now time.Time) error
	Vests(ctx context.Context) ([]Vest, error)
	Sales(ctx context.Context) ([]Sale, error)
	SaveBatch(ctx context.Context, vests []Vest, sales []Sale, now time.Time) error // ID 0 = new
	DeleteVest(ctx context.Context, id int64) (bool, error)                         // and its sales
	// DeleteSale also remembers the import key, for DeletedSales.
	DeleteSale(ctx context.Context, id int64) (bool, error)
	DeletedSales(ctx context.Context) (map[string]bool, error)
}

// DefaultSymbol is the stock tracked until the settings say otherwise.
const DefaultSymbol = "AXP"

// ErrNotFound means there is no such vest or sale.
var ErrNotFound = errors.New("not found")

// InputError is a problem with what was entered or uploaded.
type InputError struct{ Err error }

func (e InputError) Error() string { return e.Err.Error() }
func (e InputError) Unwrap() error { return e.Err }

func input(err error) error {
	if err == nil {
		return nil
	}
	return InputError{err}
}

// Service is the company stock tracker.
type Service struct {
	store Store
	data  Data // nil without Alpaca keys
	now   func() time.Time
	log   *slog.Logger
	// Splits looks up recent splits of the stock (optional).
	Splits func(ctx context.Context, symbols []string, from, to time.Time) ([]market.Split, error)

	mu       sync.Mutex // one change at a time: checks read before they write
	quoteErr string
	splits   []market.Split // of the stock, since the oldest vest
	retry    time.Time      // when to look up splits again after a failure
	splitErr string
	checked  string // symbol and New York date of the last price check
}

// New builds a Service. data may be nil.
func New(store Store, data Data, now func() time.Time, log *slog.Logger) *Service {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{store: store, data: data, now: now, log: log}
}

func (s *Service) settings(ctx context.Context) (Settings, Quote, error) {
	set, q, ok, err := s.store.Settings(ctx)
	if err == nil && !ok {
		set = Settings{Symbol: DefaultSymbol}
	}
	return set, q, err
}

// View returns everything, worked out for today.
func (s *Service) View(ctx context.Context) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set, q, err := s.settings(ctx)
	if err != nil {
		return View{}, err
	}
	vests, sales, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	v, err := Compute(set, q, vests, sales, market.ExchangeDate(s.now()))
	v.QuoteError, v.SplitNote = s.quoteErr, splitNote(s.splits, set.Symbol, v.Lots, cmp.Or(q.Date, v.Today)) // until the first close after a split, price and shares are both old
	if s.splitErr != "" && len(v.Lots) > 0 {
		v.SplitNote = strings.TrimSpace(v.SplitNote + " Stock splits could not be looked up, so the numbers here may miss a recent one. The app keeps trying. (" + s.splitErr + ")")
	}
	return v, err
}

// splitNote warns when the stock split after a vest that is still held, or
// after a later vest was entered in old shares: the price of day asOf is per
// new share, while the vests are what was entered. They are not changed here,
// because a later download may already have the new numbers.
func splitNote(splits []market.Split, symbol string, lots []Lot, asOf string) string {
	var notes []string
	for _, x := range splits {
		if x.Symbol != symbol || x.ExDate > asOf || x.Ratio() <= 0 {
			continue
		}
		if slices.ContainsFunc(lots, func(l Lot) bool {
			return (l.Date < x.ExDate || l.Saved != "" && l.Saved < x.ExDate) && (l.Held > 0 || l.Upcoming)
		}) {
			notes = append(notes, fmt.Sprintf("%s split on %s: every old share became %.4g. Values here are wrong for vests from before that date, or entered before it, until you change them: multiply their shares and the shares withheld by %.4g and divide the price by it. Delete sales made before the split and record them again with %.4g times the shares and the same proceeds. Ignore this once you have.",
				symbol, x.ExDate, x.Ratio(), x.Ratio(), x.Ratio()))
		}
	}
	return strings.Join(notes, " ")
}

func (s *Service) load(ctx context.Context) ([]Vest, []Sale, error) {
	vests, err := s.store.Vests(ctx)
	if err != nil {
		return nil, nil, err
	}
	sales, err := s.store.Sales(ctx)
	return vests, sales, err
}

// SetSettings saves the ticker and the other savings.
func (s *Service) SetSettings(ctx context.Context, n Settings) error {
	if err := n.Validate(); err != nil {
		return input(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, q, err := s.settings(ctx)
	if err != nil {
		return err
	}
	if old.Symbol != n.Symbol {
		vests, err := s.store.Vests(ctx)
		if err != nil {
			return err
		}
		if len(vests) > 0 {
			return input(fmt.Errorf("the vests entered are for %s; delete them before tracking another stock", old.Symbol))
		}
		q, s.quoteErr, s.checked = Quote{}, "", ""
	}
	return s.store.SaveSettings(ctx, n, q, s.now())
}

// SaveVest adds (ID 0) or changes a vest typed in by hand.
func (s *Service) SaveVest(ctx context.Context, v Vest) error {
	if err := v.Validate(); err != nil {
		return input(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	vests, sales, err := s.load(ctx)
	if err != nil {
		return err
	}
	v.Source, v.Key = "manual", ""
	if v.ID != 0 {
		i := slices.IndexFunc(vests, func(x Vest) bool { return x.ID == v.ID })
		if i < 0 {
			return ErrNotFound
		}
		v.Key = vests[i].Key // still the same line of the file; "manual" protects it from the next import
		if err := checkSales(v, sales); err != nil {
			return input(err)
		}
	}
	return s.store.SaveBatch(ctx, []Vest{v}, nil, s.now())
}

// AddSale records shares sold from one vest.
func (s *Service) AddSale(ctx context.Context, x Sale) error {
	if err := x.Validate(); err != nil {
		return input(err)
	}
	if x.Date > market.ExchangeDate(s.now()) {
		return input(errors.New("the sale date is in the future"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	vests, sales, err := s.load(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(vests, func(v Vest) bool { return v.ID == x.VestID })
	if i < 0 {
		return ErrNotFound
	}
	x.ID, x.Source, x.Key = 0, "manual", ""
	if err := checkSales(vests[i], append(sales, x)); err != nil {
		return input(err)
	}
	return s.store.SaveBatch(ctx, nil, []Sale{x}, s.now())
}

// DeleteVest removes a vest and its sales.
func (s *Service) DeleteVest(ctx context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return found(s.store.DeleteVest(ctx, id))
}

// DeleteSale removes a sale.
func (s *Service) DeleteSale(ctx context.Context, id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return found(s.store.DeleteSale(ctx, id))
}

func found(ok bool, err error) error {
	if err == nil && !ok {
		return ErrNotFound
	}
	return err
}

// Import reads a downloaded file and returns what it would change; with
// apply it also saves that. The file itself is not kept.
func (s *Service) Import(ctx context.Context, data []byte, apply bool) (Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set, _, err := s.settings(ctx)
	if err != nil {
		return Plan{}, err
	}
	p, err := parse(data, set.Symbol)
	if err != nil {
		return Plan{}, input(err)
	}
	vests, sales, err := s.load(ctx)
	if err != nil {
		return Plan{}, err
	}
	if p.deleted, err = s.store.DeletedSales(ctx); err != nil {
		return Plan{}, err
	}
	p.asOf(market.ExchangeDate(s.now()))
	out := plan(p, vests, sales)
	if !apply {
		return out, nil
	}
	var nv []Vest
	var ns []Sale
	for _, c := range out.Changes {
		if c.Action != "add" && c.Action != "update" {
			continue
		}
		if c.Vest != nil {
			nv = append(nv, *c.Vest)
		} else if c.Sale != nil {
			ns = append(ns, *c.Sale)
		}
	}
	if err := s.store.SaveBatch(ctx, nv, ns, s.now()); err != nil {
		return Plan{}, err
	}
	out.Applied = true
	return out, nil
}

// Tick fetches the latest closing price once a day while there is something
// to value.
func (s *Service) Tick(ctx context.Context) {
	if s.data == nil {
		return
	}
	s.mu.Lock()
	set, q, err := s.settings(ctx)
	vests, verr := s.store.Vests(ctx)
	now := s.now()
	key := set.Symbol + " " + market.ExchangeDate(now)
	oldest := now.UTC().Truncate(24 * time.Hour)
	for _, v := range vests { // a coming vest counts from the day it was entered
		for _, day := range []string{v.Date, v.Saved} {
			if d, err := checkDate(day); err == nil && d.Before(oldest) {
				oldest = d
			}
		}
	}
	key += " " + oldest.Format(time.DateOnly) // an older vest needs older splits
	due := err == nil && verr == nil && len(vests) > 0 && s.checked != key && !now.Before(s.retry)
	s.mu.Unlock()
	if !due {
		return
	}
	bars, _, _, err := s.data.RawDaily(ctx, []string{set.Symbol}, now.AddDate(0, 0, -14), now)
	var splits []market.Split
	var splitErr error
	if err == nil && s.Splits != nil {
		splits, splitErr = s.Splits(ctx, []string{set.Symbol}, oldest, now)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil && len(bars[set.Symbol]) == 0 {
		err = fmt.Errorf("no recent prices for %s", set.Symbol)
	}
	if err != nil {
		s.quoteErr = err.Error()
		s.log.Warn("company stock price", "err", err)
		return
	}
	// Settings may have changed during the download.
	cur, _, err := s.settings(ctx)
	if err != nil || cur.Symbol != set.Symbol {
		return
	}
	last := slices.MaxFunc(bars[set.Symbol], func(a, b market.Bar) int { return a.Start.Compare(b.Start) })
	n := Quote{Price: PriceFromFloat(last.Close), Date: market.ExchangeDate(last.Start)}
	if n != q {
		if err := s.store.SaveSettings(ctx, cur, n, now); err != nil {
			s.quoteErr = err.Error()
			return
		}
	}
	s.quoteErr, s.splitErr = "", ""
	if splitErr != nil {
		s.log.Warn("company stock splits", "err", splitErr)
		s.splitErr, s.retry = splitErr.Error(), now.Add(30*time.Minute)
		return
	}
	s.splits, s.checked = splits, key
}
