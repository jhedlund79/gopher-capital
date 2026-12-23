package autoinvest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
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

// loadPlans reads the saved plans, or the single plan of an older version (old).
func loadPlans(kv map[string]string) (a Plans, old bool, err error) {
	if raw := kv[keyPlans]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return a, false, fmt.Errorf("autoinvest: %s unreadable: %w", keyPlans, err)
		}
		return a, false, nil
	}
	var one *struct {
		Plan
		Limit money.Cents `json:"limit_cents"`
	}
	if raw := kv[keyOldPlan]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &one); err != nil {
			return a, true, fmt.Errorf("autoinvest: %s unreadable: %w", keyOldPlan, err)
		}
	}
	if one == nil {
		return a, true, nil
	}
	p := one.Plan
	p.ID, p.Name = firstPlan, p.mixName("My plan")
	a.Limit = one.Limit
	return a.with(p), true, nil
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
// only plan. Orders carry the number (see number): an older copy of this book
// asks Alpaca for the same ids and is refused, and a book that was started over
// never meets the ids of the one before.
//
// The older version kept what a plan before the saved one had bought. That
// becomes a second plan, paused, so nothing is bought for it until the owner
// switches it on. changed is set when there was something to take over.
//
// When several plans were saved already (old is false), the app went back to
// the older version in between, and recover sorts out what is whose.
func (b *Book) adopt(plans Plans, old bool, now time.Time) (_ Plans, changed bool, err error) {
	if b.Starts == nil {
		b.Starts = map[int]string{}
	}
	if b.ID != "" {
		return plans, false, nil
	}
	if b.ID, err = b.number(); err != nil {
		return plans, false, err
	}
	some := len(b.Holdings)+len(b.Purchases)+len(b.Orders) > 0
	if !old {
		b.From = ""
		if some {
			plans = b.recover(plans, now)
		}
		return plans, some, nil
	}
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
	return plans, some, nil
}

// number is the book's own number. For a book with a past it follows from that
// past, so an older copy of it gets the same one; a new book gets a random one.
func (b *Book) number() (string, error) {
	for _, o := range b.Orders {
		if m := orderID.FindStringSubmatch(o.ClientID); m != nil {
			return m[1], nil
		}
	}
	var nb [4]byte
	if b.AccountID == "" && len(b.Orders) == 0 {
		_, err := rand.Read(nb[:])
		return hex.EncodeToString(nb[:]), err
	}
	facts := b.AccountID
	if len(b.Orders) > 0 {
		facts += fmt.Sprintf("|%s|%d", b.Orders[0].ClientID, b.Orders[0].CreatedAt.Unix())
	}
	sum := sha256.Sum256([]byte(facts))
	return hex.EncodeToString(sum[:4]), nil
}

// orderID finds the book and the plan in an order's id.
var orderID = regexp.MustCompile(`^gc-monthly-([0-9a-f]{8})-(?:\d{4}-\d{2}|sell)-p(\d+)-`)

// recover puts the plan numbers back that an older version dropped when it
// saved the book. Orders still have theirs in their id; purchases follow their
// orders, and holdings what each plan's orders bought. What the older version
// bought itself goes to the plan it fits, or to none. Every plan is paused: the
// owner looks at it before anything is bought. When a purchase of this month has
// no number, the month counts as bought for every plan, because its plan can
// have got another mix since.
func (b *Book) recover(plans Plans, now time.Time) Plans {
	plans.List = slices.Clone(plans.List)
	for i := range plans.List {
		plans.List[i].On = false
	}
	const unknown = -1
	for _, o := range b.Orders {
		o.Plan = unknown
		if m := orderID.FindStringSubmatch(o.ClientID); m != nil {
			o.Plan, _ = strconv.Atoi(m[2])
		}
	}
	if b.recoverPurchases(plans, unknown, periodOf(now)) {
		b.closeMonth(plans, now, "counted as bought: an older version of the app ran in between")
	}

	net := map[string][]*Holding{} // what the orders left each plan with
	for _, o := range b.Orders {
		own := net[o.Symbol]
		if o.Side == "sell" {
			if o.Plan == unknown { // the older version sold all there was
				o.Plan = 0
				all := shares(own)
				for _, h := range own {
					if h.Qty > 0 {
						o.Plan = h.Plan
					}
					h.Qty = max(0, h.Qty-money.Shares(money.Prorate(money.Cents(o.Filled), h.Qty, all)))
				}
				continue
			}
		} else if o.Plan == unknown {
			o.Plan = 0
		}
		i := slices.IndexFunc(own, func(h *Holding) bool { return h.Plan == o.Plan })
		if i < 0 {
			own = append(own, &Holding{Plan: o.Plan, Symbol: o.Symbol})
			net[o.Symbol], i = own, len(own)-1
		}
		if o.Side == "sell" {
			own[i].Qty = max(0, own[i].Qty-o.Filled)
		} else {
			own[i].Qty += o.Filled
		}
	}
	var syms []string
	for _, h := range b.Holdings {
		if !slices.Contains(syms, h.Symbol) {
			syms = append(syms, h.Symbol)
		}
	}
	var held []*Holding
	for _, sym := range syms {
		own := slices.DeleteFunc(net[sym], func(h *Holding) bool { return h.Qty <= 0 })
		held = append(held, reassign(plans, own, b.owners(sym))...)
	}
	b.Holdings = held
	b.recount()
	return plans
}

// reassign gives a symbol's holdings back to the plans. Untouched ones are
// exactly what a plan's orders left. Otherwise the sum is divided by shares, at
// its average price.
func reassign(plans Plans, own, held []*Holding) []*Holding {
	rest, whole := slices.Clone(own), Holding{Symbol: held[0].Symbol}
	exact := make([]*Holding, 0, len(held))
	for _, h := range held {
		whole.Qty, whole.Cost, whole.Value = whole.Qty+h.Qty, whole.Cost+h.Cost, whole.Value+h.Value
		if i := slices.IndexFunc(rest, func(x *Holding) bool { return x.Qty == h.Qty }); i >= 0 {
			exact = append(exact, &Holding{Plan: rest[i].Plan, Symbol: h.Symbol, Qty: h.Qty, Cost: h.Cost, Value: h.Value})
			rest = slices.Delete(rest, i, i+1)
		}
	}
	if len(exact) == len(held) && len(rest) == 0 {
		return exact
	}
	return divide(plans, own, whole)
}

// recoverPurchases tells whether one of this month had no number.
func (b *Book) recoverPurchases(plans Plans, unknown int, period string) (guessed bool) {
	has := func(p *Purchase, sym string) bool {
		return slices.ContainsFunc(p.Parts, func(x Part) bool { return x.Symbol == sym })
	}
	for _, p := range b.Purchases {
		p.Plan = unknown
	}
	// Orders with a number: each plan's orders of a month belong to the
	// purchase with those funds and the closest amounts.
	type key struct {
		plan   int
		period string
	}
	groups, seen := []key{}, map[key]bool{}
	for _, o := range b.Orders {
		if k := (key{o.Plan, o.Period}); o.Side == "buy" && o.Plan != unknown && !seen[k] {
			groups, seen[k] = append(groups, k), true
		}
	}
	for _, k := range groups {
		var best *Purchase
		var off money.Cents
		for _, p := range b.Purchases {
			if p.Plan != unknown || p.Period != k.period {
				continue
			}
			d, fits := money.Cents(0), true
			first := map[string]bool{}
			for _, o := range b.Orders {
				if o.Side != "buy" || o.Plan != k.plan || o.Period != k.period || first[o.Symbol] {
					continue
				}
				first[o.Symbol] = true
				fits = fits && has(p, o.Symbol)
				for _, x := range p.Parts {
					if x.Symbol == o.Symbol {
						d += max(x.Amount-o.Amount, o.Amount-x.Amount)
					}
				}
			}
			d += p.Amount / 1000 * money.Cents(len(p.Parts)-len(first)) // of two alike, the one without other funds
			if fits && (best == nil || d < off) {
				best, off = p, d
			}
		}
		if best != nil {
			best.Plan = k.plan
		}
	}
	// The rest was bought by a version without numbers: to the plan with the
	// same funds, or one that buys them all too.
	for _, p := range b.Purchases {
		if p.Plan == unknown {
			guessed = guessed || p.Period == period
			best, off := 0, money.Cents(0)
			for exact := range 2 {
				for _, a := range plans.List {
					taken := slices.ContainsFunc(b.Purchases, func(x *Purchase) bool { return x.Plan == a.ID && x.Period == p.Period })
					fits := !slices.ContainsFunc(p.Parts, func(x Part) bool {
						return !slices.ContainsFunc(a.Targets, func(t invest.Target) bool { return t.Symbol == x.Symbol })
					})
					if d := max(a.Amount-p.Amount, p.Amount-a.Amount); !taken && fits && (exact == 1 || len(a.Targets) == len(p.Parts)) && (best == 0 || d < off) {
						best, off = a.ID, d
					}
				}
				if best != 0 {
					break
				}
			}
			p.Plan = best
			for _, o := range b.Orders {
				if o.Side == "buy" && o.Plan == unknown && o.Period == p.Period && has(p, o.Symbol) {
					o.Plan = best
				}
			}
		}
		if a, ok := plans.get(p.Plan); ok {
			p.Name = a.Name
		}
	}
	return guessed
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
