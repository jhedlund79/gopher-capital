package autoinvest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Plan is one thing the owner wants bought every month.
type Plan struct {
	ID      int             `json:"id"` // never used again after the plan is removed
	Name    string          `json:"name"`
	Targets []invest.Target `json:"holdings"`
	Amount  money.Cents     `json:"amount_cents"` // invested every month
	Day     int             `json:"day"`          // of the month, or the next trading day
	On      bool            `json:"on"`
}

// Plans is everything the owner saved. A change makes a new List, so a copy
// can be read without the lock.
type Plans struct {
	// Limit is the most that may be invested at one time by all plans together
	// (what was paid for the holdings plus open purchases).
	Limit money.Cents `json:"limit_cents"`
	Last  int         `json:"last_id"`
	List  []Plan      `json:"plans"`
}

func (a Plans) get(id int) (Plan, bool) {
	for _, p := range a.List {
		if p.ID == id {
			return p, true
		}
	}
	return Plan{}, false
}

// monthly is what all plans buy in a month, paused ones too: switching one on
// needs no new arming.
func (a Plans) monthly() (sum money.Cents) {
	for _, p := range a.List {
		sum += p.Amount
	}
	return sum
}

func (a Plans) with(p Plan) Plans {
	a.List = slices.Clone(a.List)
	if i := slices.IndexFunc(a.List, func(x Plan) bool { return x.ID == p.ID }); i >= 0 {
		a.List[i] = p
	} else {
		a.List = append(a.List, p)
	}
	a.Last = max(a.Last, p.ID)
	return a
}

func (a Plans) without(id int) Plans {
	a.List = slices.DeleteFunc(slices.Clone(a.List), func(x Plan) bool { return x.ID == id })
	return a
}

func (p Plan) mix() string {
	parts := make([]string, len(p.Targets))
	for i, t := range p.Targets {
		parts[i] = fmt.Sprintf("%s:%d", t.Symbol, t.WeightBps)
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// mixName is the name of the ready-made mix a plan buys.
func (p Plan) mixName(other string) string {
	for _, m := range invest.Mixes {
		if (Plan{Targets: m.Holdings}).mix() == p.mix() {
			return m.Name
		}
	}
	return other
}

// firstPlan is the number the only plan of an older version gets.
const firstPlan = 1

// loadPlans reads the saved plans, or the single plan of an older version.
func loadPlans(kv map[string]string) (a Plans, err error) {
	if raw := kv[keyPlans]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return a, fmt.Errorf("autoinvest: %s unreadable: %w", keyPlans, err)
		}
		return a, nil
	}
	var old *struct {
		Plan
		Limit money.Cents `json:"limit_cents"`
	}
	if raw := kv[keyOldPlan]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return a, fmt.Errorf("autoinvest: %s unreadable: %w", keyOldPlan, err)
		}
	}
	if old == nil {
		return a, nil
	}
	p := old.Plan
	p.ID, p.Name = firstPlan, p.mixName("My plan")
	a.Limit = old.Limit
	return a.with(p), nil
}

// putPlans saves and shows the plans. The single plan of an older version is
// emptied, so going back to that version buys nothing. Call with mu held.
func (s *Service) putPlans(ctx context.Context, a Plans) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := s.o.Store.PutSettings(ctx, map[string]string{keyPlans: string(b), keyOldPlan: "null"}, s.o.Now().UTC()); err != nil {
		return err
	}
	s.plans = a
	return nil
}

// adopt gives a book its own number, and what an older version bought to its
// only plan. Orders carry the number: an older copy of this book asks Alpaca
// for the same ids and is refused, and a book that was started over never
// meets the ids of the one before.
//
// The older version kept what a plan before the saved one had bought. That
// becomes a second plan, paused, so nothing is bought for it until the owner
// switches it on. changed is set when there was something to take over.
func (b *Book) adopt(plans Plans) (_ Plans, changed bool, err error) {
	if b.Starts == nil {
		b.Starts = map[int]string{}
	}
	if b.ID != "" {
		return plans, false, nil
	}
	var nb [4]byte
	if _, err := rand.Read(nb[:]); err != nil {
		return plans, false, err
	}
	b.ID = hex.EncodeToString(nb[:])
	if b.From != "" {
		b.Starts[firstPlan], b.From = b.From, ""
	}
	plans, rest := b.earlier(plans)
	owner := func(all bool) int {
		if all && rest != 0 {
			return rest
		}
		return firstPlan
	}
	saved, _ := plans.get(firstPlan)
	left := func(sym string) bool {
		return !slices.ContainsFunc(saved.Targets, func(t invest.Target) bool { return t.Symbol == sym })
	}
	for _, h := range b.Holdings {
		h.Plan = owner(left(h.Symbol))
	}
	months := map[string]int{}
	for _, p := range b.Purchases { // a purchase goes over whole, with its orders
		p.Plan = owner(!slices.ContainsFunc(p.Parts, func(x Part) bool { return !left(x.Symbol) }))
		if a, ok := plans.get(p.Plan); ok {
			p.Name = a.Name
		}
		months[p.Period] = p.Plan
	}
	for _, o := range b.Orders {
		if o.Plan = months[o.Period]; o.Plan == 0 {
			o.Plan = owner(left(o.Symbol))
		}
	}
	return plans, len(b.Holdings)+len(b.Purchases)+len(b.Orders) > 0, nil
}

// earlier adds the paused plan for holdings the saved plan does not buy, and
// returns its number; 0 when there are none.
func (b *Book) earlier(plans Plans) (Plans, int) {
	saved, ok := plans.get(firstPlan)
	if !ok {
		return plans, 0
	}
	p := Plan{ID: plans.Last + 1, Amount: saved.Amount, Day: saved.Day}
	var cost money.Cents
	var held []*Holding
	for _, h := range b.Holdings {
		if h.Cost > 0 && !slices.ContainsFunc(saved.Targets, func(t invest.Target) bool { return t.Symbol == h.Symbol }) {
			held, cost = append(held, h), cost+h.Cost
		}
	}
	if len(held) == 0 || len(held) > maxHoldings {
		return plans, 0
	}
	given := 0
	for i, h := range held {
		w := max(1, int(int64(h.Cost)*10_000/int64(cost)))
		if i == len(held)-1 {
			w = max(1, 10_000-given)
		}
		given += w
		p.Targets = append(p.Targets, invest.Target{Symbol: h.Symbol, WeightBps: w})
	}
	p.Name = p.mixName("Earlier holdings")
	return plans.with(p), p.ID
}

// takeOver saves what adopt made of an older version's plan and book.
func (s *Service) takeOver(ctx context.Context) error {
	a, err := json.Marshal(s.plans)
	if err != nil {
		return err
	}
	b, err := json.Marshal(s.book)
	if err != nil {
		return err
	}
	return s.o.Store.PutSettings(ctx, map[string]string{keyPlans: string(a), keyOldPlan: "null", keyBook + s.o.Mode: string(b)}, s.o.Now().UTC())
}

func (s *Service) currentPlans() Plans {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.plans
}

var symbolRE = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)

func (p *Plan) clean() error {
	p.Name = strings.Join(strings.Fields(p.Name), " ")
	if p.Name == "" || utf8.RuneCountInString(p.Name) > 40 {
		return refuse("give the plan a name of up to 40 characters")
	}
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
	case p.Day < 1 || p.Day > maxDay:
		return refuse("the day of the month must be 1 to %d", maxDay)
	}
	return nil
}

// check looks at the plans together. p is the one being saved.
func (a Plans) check(p Plan) error {
	if len(a.List) > maxPlans {
		return refuse("at most %d plans", maxPlans)
	}
	var on money.Cents
	for _, x := range a.List {
		if x.ID != p.ID && strings.EqualFold(x.Name, p.Name) {
			return refuse("another plan is called %q already", x.Name)
		}
		if x.On {
			on += x.Amount
		}
	}
	switch {
	case a.Limit > maxLimit:
		return refuse("the limit can be at most %s", maxLimit)
	case p.Amount > a.Limit:
		return refuse("the monthly amount is higher than the total limit")
	case p.On && on > a.Limit:
		return refuse("all plans together buy for %s a month, more than the total limit of %s. Raise the limit or lower an amount", on, a.Limit)
	}
	return nil
}

// SavePlan saves one plan, a new one when its ID is 0, and the total limit of
// all plans. A new plan, a higher amount or limit, or another mix disarms.
// What is held is never sold. A purchase in progress stops when its plan
// changes, and every one stops when the limit is lowered.
func (s *Service) SavePlan(ctx context.Context, p Plan, limit money.Cents) error {
	if err := p.clean(); err != nil {
		return err
	}
	// The plans and the lock change first, so a purchase running right now
	// already meets them at its next order: a changed amount or mix stops it.
	s.mu.Lock()
	before := s.plans
	old, had := before.get(p.ID)
	if p.ID == 0 {
		p.ID = before.Last + 1
	} else if !had {
		s.mu.Unlock()
		return refuse("this plan was removed")
	}
	after := before.with(p)
	after.Limit = limit
	err := after.check(p)
	if err == nil && s.lock.Armed && !s.lock.covers(after) {
		err = s.disarm(ctx, "the plans changed; arm again with the new amounts", "api")
	}
	if err == nil {
		err = s.putPlans(ctx, after)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.o.Audit(ctx, "autoinvest_plan", map[string]any{"plan": p.ID, "name": p.Name, "mix": p.mix(), "amount_cents": int64(p.Amount), "limit_cents": int64(limit), "day": p.Day, "on": p.On})
	s.op.Lock()
	defer s.op.Unlock()
	if p.On && (!had || !old.On || old.Day != p.Day) {
		s.book.Starts[p.ID] = s.today()
	}
	switch {
	case limit < before.Limit:
		s.stopPurchases(ctx, "stopped: the total limit was lowered", nil)
	case had && (old.mix() != p.mix() || old.Amount != p.Amount || !p.On):
		s.stopPurchases(ctx, "stopped: the plan changed", &p.ID)
	}
	delete(s.waiting, p.ID)
	return s.save(ctx)
}

// RemovePlan removes a plan that holds nothing. Its past purchases stay.
func (s *Service) RemovePlan(ctx context.Context, id int) error {
	s.op.Lock()
	defer s.op.Unlock()
	p, ok := s.currentPlans().get(id)
	if !ok {
		return refuse("this plan was removed already")
	}
	holds := func() bool {
		return slices.ContainsFunc(s.book.Holdings, func(h *Holding) bool { return h.Plan == id })
	}
	if holds() {
		return refuse("%q still holds something. Pause it, or sell its holdings first", p.Name)
	}
	s.stopPurchases(ctx, "stopped: the plan was removed", &id)
	if holds() || slices.ContainsFunc(s.book.Orders, func(o *Order) bool { return o.Plan == id && o.Open }) {
		return errors.Join(refuse("%q still has an open order. Try again in a few minutes", p.Name), s.save(ctx))
	}
	s.mu.Lock()
	after := s.plans.without(id)
	var err error
	if s.lock.Armed && !s.lock.covers(after) {
		err = s.disarm(ctx, "the last plan was removed", "api")
	}
	if err == nil {
		err = s.putPlans(ctx, after)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	delete(s.waiting, id)
	delete(s.book.Starts, id)
	delete(s.book.Warned, id)
	delete(s.book.DryPeriods, id)
	s.o.Audit(ctx, "autoinvest_plan_removed", map[string]any{"plan": id, "name": p.Name})
	return s.save(ctx)
}
