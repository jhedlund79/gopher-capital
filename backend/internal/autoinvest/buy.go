package autoinvest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

const (
	// afterOpen and beforeClose keep scheduled purchases out of the wide
	// prices around the open and the close.
	afterOpen   = 30 * time.Minute
	beforeClose = 15 * time.Minute
	// catchUp is how many days late a scheduled purchase may be, for example
	// because the Mac was off. After that, or when the month ends, the month
	// is skipped.
	catchUp = 10
	// tries is how many trading days one part of a purchase gets.
	tries = 5
	// overAsk is how far above the ask the limit price is, in basis points.
	// An order costs at most its limit price, so never more than planned.
	overAsk     = 20.0
	maxQuoteAge = 5 * time.Minute
	maxSpread   = 0.01
	// lostAfter is when an order Alpaca does not know counts as never sent.
	lostAfter = 2 * time.Minute
	// idle is how often the account is read when nothing is going on.
	idle = 15 * time.Minute
	// qtySlack absorbs the rounding of Alpaca's nine decimals.
	qtySlack money.Shares = 2
)

// periodOf is the New York calendar month now is in. It is also the purchase
// that can be made now, scheduled or by hand, so a month is never bought twice.
func periodOf(now time.Time) string { return now.In(market.Exchange).Format("2006-01") }

func trades(d time.Time, cal *market.Calendar) bool {
	date := d.Format(time.DateOnly)
	if cal != nil && cal.Covers(date) {
		_, ok := cal.SessionOn(date)
		return ok
	}
	return d.Weekday()%6 != 0
}

// firstSession is the first trading day on or after d.
func firstSession(d time.Time, cal *market.Calendar) time.Time {
	for range 10 {
		if trades(d, cal) {
			break
		}
		d = d.AddDate(0, 0, 1)
	}
	return d
}

// slot is the trading day of a month's scheduled purchase, months after the
// month now is in: the planned day or the next trading day. When the month has
// none left, it is the last one before.
func slot(now time.Time, months, day int, cal *market.Calendar) (planned time.Time, date string) {
	t := now.In(market.Exchange)
	planned = time.Date(t.Year(), t.Month()+time.Month(months), day, 0, 0, 0, 0, market.Exchange)
	d := firstSession(planned, cal)
	if d.Month() != planned.Month() {
		for d = planned; d.Day() > 1 && !trades(d, cal); {
			d = d.AddDate(0, 0, -1)
		}
	}
	return planned, d.Format(time.DateOnly)
}

func (b *Book) purchase(plan int, period string) *Purchase {
	for _, p := range b.Purchases {
		if p.Plan == plan && p.Period == period {
			return p
		}
	}
	return nil
}

// of is what a plan holds.
func (b *Book) of(plan int) (out []*Holding) {
	for _, h := range b.Holdings {
		if h.Plan == plan {
			out = append(out, h)
		}
	}
	return out
}

// due tells whether the scheduled purchase of this month may start.
func (b *Book) due(p Plan, now time.Time, cal *market.Calendar) bool {
	planned, first := slot(now, 0, p.Day, cal)
	today := market.ExchangeDate(now)
	start := b.Starts[p.ID]
	return start != "" && first >= start && today >= first && today <= planned.AddDate(0, 0, catchUp).Format(time.DateOnly)
}

// next is the day of the next purchase.
func (b *Book) next(p Plan, now time.Time, cal *market.Calendar, dry bool) string {
	period := periodOf(now)
	cur := b.purchase(p.ID, period)
	made := cur != nil || dry && b.DryPeriods[p.ID] == period
	if cur != nil && !cur.Done || !made && b.due(p, now, cal) {
		day := now.In(market.Exchange)
		if cal != nil {
			if x, ok := cal.SessionOn(market.ExchangeDate(now)); ok && now.After(x.Close.Add(-beforeClose)) {
				day = day.AddDate(0, 0, 1)
			}
		}
		if d := firstSession(day, cal); periodOf(d) == period {
			return d.Format(time.DateOnly)
		}
	}
	if _, first := slot(now, 0, p.Day, cal); !made && first > market.ExchangeDate(now) && first >= b.Starts[p.ID] {
		return first
	}
	_, first := slot(now, 1, p.Day, cal)
	return first
}

// allocate splits the month's money. It goes to what is furthest below its
// share of the mix, so the mix is kept without selling anything.
func allocate(amount money.Cents, targets []invest.Target, held []*Holding) []Part {
	value := func(sym string) money.Cents {
		for _, h := range held {
			if h.Symbol == sym {
				return h.Value
			}
		}
		return 0
	}
	total, sum := amount, 0
	for _, t := range targets {
		total += value(t.Symbol)
		sum += t.WeightBps
	}
	short, all := make([]float64, len(targets)), 0.0
	for i, t := range targets {
		short[i] = math.Max(0, float64(total)*float64(t.WeightBps)/float64(sum)-float64(value(t.Symbol)))
		all += short[i]
	}
	if all <= 0 {
		return nil
	}
	parts, given, most := []Part{}, money.Cents(0), 0
	for i, t := range targets {
		a := money.Cents(float64(amount) * short[i] / all)
		if a < minOrder {
			continue
		}
		parts = append(parts, Part{Symbol: t.Symbol, Amount: a})
		given += a
		if a > parts[most].Amount {
			most = len(parts) - 1
		}
	}
	if len(parts) == 0 {
		return nil
	}
	parts[most].Amount += amount - given // cents left by rounding and tiny parts
	return parts
}

// final reports whether Alpaca is done with an order. "stopped" is not final (a
// fill is promised and still to come), nor is "suspended".
func final(status string) bool {
	switch status {
	case "filled", "canceled", "expired", "done_for_day", "replaced", "rejected":
		return true
	}
	return false
}

func (b *Book) holding(plan int, sym string) *Holding {
	for _, h := range b.Holdings {
		if h.Plan == plan && h.Symbol == sym {
			return h
		}
	}
	return nil
}

// apply books what Alpaca says about an order. Only what is new since the last
// time counts, so the same answer twice changes nothing.
func (b *Book) apply(o *Order, r alpacapaper.Order) error {
	qty, err := alpacapaper.ParseShares(r.FilledQty)
	if err != nil {
		return fmt.Errorf("order %s: %w", o.ClientID, err)
	}
	total := o.Total
	if qty > o.Filled {
		if r.FilledAvgPrice == nil {
			return fmt.Errorf("order %s: filled without a price", o.ClientID)
		}
		var avg alpacapaper.Decimal
		if err := avg.UnmarshalJSON([]byte(*r.FilledAvgPrice)); err != nil || !(avg > 0) {
			return fmt.Errorf("order %s: price %q", o.ClientID, *r.FilledAvgPrice)
		}
		total = money.Nearest(float64(avg) * qty.Float())
		dq, dc := qty-o.Filled, total-o.Total
		h := b.holding(o.Plan, o.Symbol)
		if o.Side == "buy" {
			if h == nil {
				h = &Holding{Plan: o.Plan, Symbol: o.Symbol}
				b.Holdings = append(b.Holdings, h)
			}
			h.Qty, h.Cost, h.Value = h.Qty+dq, h.Cost+dc, h.Value+dc
			if o.Symbol == invest.Benchmark {
				b.BenchShares += dq
				b.BenchPrice = money.Nearest(float64(avg))
			} else {
				b.BenchOwed += dc
			}
		} else if h != nil {
			before := b.totals().Cost
			gone := h.Cost
			if h.Qty-dq > qtySlack {
				gone = money.Prorate(h.Cost, dq, h.Qty)
				h.Value -= money.Prorate(h.Value, dq, h.Qty)
				h.Qty, h.Cost = h.Qty-dq, h.Cost-gone
			} else {
				b.Holdings = slices.DeleteFunc(b.Holdings, func(x *Holding) bool { return x == h })
			}
			b.Realized += dc - gone
			b.scaleBench(before-gone, before)
		}
		o.Filled, o.Total = qty, total
	}
	o.AlpacaID, o.Status = r.ID, r.Status
	o.Open = !final(r.Status)
	return nil
}

// scaleBench keeps the comparison on the money still invested.
func (b *Book) scaleBench(part, whole money.Cents) {
	if whole <= 0 || part <= 0 {
		b.BenchShares, b.BenchOwed = 0, 0
		return
	}
	f := float64(part) / float64(whole)
	b.BenchShares = money.Shares(float64(b.BenchShares) * f)
	b.BenchOwed = money.Cents(float64(b.BenchOwed) * f)
}

// settle looks up every open order.
func (s *Service) settle(ctx context.Context) error {
	for _, o := range s.book.Orders {
		if !o.Open {
			continue
		}
		r, err := s.o.API.OrderByClientID(ctx, o.ClientID)
		switch {
		case errors.Is(err, alpacapaper.ErrNotFound):
			if s.o.Now().Sub(o.CreatedAt) >= lostAfter {
				o.Open, o.Status, o.Note = false, "rejected", "it never reached Alpaca"
			}
		case err != nil:
			return err
		default:
			if err := s.book.apply(o, r); err != nil {
				return err
			}
		}
	}
	return nil
}

// refresh reads the account: open orders, holdings, cash. It compares them
// with the book and halts purchases when they differ twice in a row.
func (s *Service) refresh(ctx context.Context) error {
	if s.o.API == nil {
		return errors.New(s.connErr)
	}
	err := s.read(ctx)
	if err != nil {
		s.connected, s.connErr = false, err.Error()
		if errors.Is(err, alpacapaper.ErrUnauthorized) {
			s.connErr = "Alpaca refused the API keys"
		}
		return errors.New(s.connErr)
	}
	s.connected, s.connErr, s.refreshed = true, "", s.o.Now()
	return nil
}

func (s *Service) read(ctx context.Context) error {
	a, err := s.o.API.Account(ctx)
	if err != nil {
		return err
	}
	switch {
	case a.ID == "":
		return errors.New("Alpaca did not say which account this is")
	case a.AccountBlocked || a.TradingBlocked || a.TradeSuspendedByUser || a.Status != "" && a.Status != "ACTIVE":
		return errors.New("Alpaca does not allow trading in this account")
	}
	if s.o.OtherAccount != nil {
		other, err := s.o.OtherAccount(ctx)
		if err != nil {
			return fmt.Errorf("the trading strategy's account could not be compared: %w", err)
		}
		if other == a.ID {
			return errors.New("this is the account the trading strategy uses. Monthly investing needs its own Alpaca account and keys")
		}
	}
	// Money that can be spent without borrowing.
	s.cash = max(0, money.Min(a.Cash.Cents(), a.NonMarginableBuyingPower.Cents()))
	if err := s.settle(ctx); err != nil {
		return err
	}
	open, err := s.o.API.OpenOrders(ctx)
	if err != nil {
		return err
	}
	ps, err := s.o.API.Positions(ctx)
	if err != nil {
		return err
	}
	return s.compare(a.ID, open, ps)
}

func (s *Service) compare(account string, open []alpacapaper.Order, ps []alpacapaper.Position) error {
	b := s.book
	if b.AccountID == "" {
		b.AccountID = account
	}
	var diff []string
	if b.AccountID != account {
		diff = append(diff, "This is a different Alpaca account from before.")
	}
	for _, o := range open {
		if !slices.ContainsFunc(b.Orders, func(x *Order) bool { return x.ClientID == o.ClientOrderID }) {
			diff = append(diff, fmt.Sprintf("There is an open %s order for %s that the app did not place.", o.Side, o.Symbol))
		}
	}
	// An order can fill between two answers, so only its own symbol is let off.
	busy := map[string]bool{}
	for _, o := range b.Orders {
		busy[o.Symbol] = busy[o.Symbol] || o.Open
	}
	seen := map[string]bool{}
	for _, p := range ps {
		qty, err := alpacapaper.ParseShares(p.Qty)
		if err != nil {
			return fmt.Errorf("position %s: %w", p.Symbol, err)
		}
		seen[p.Symbol] = true
		own := b.owners(p.Symbol)
		have := shares(own)
		value := p.MarketValue.Cents()
		for i, part := range split(value, own) {
			own[i].Value = part
		}
		if d := qty - have; !busy[p.Symbol] && (d > qtySlack || d < -qtySlack) {
			diff = append(diff, fmt.Sprintf("The account holds %s %s; the app bought %s.", qty, p.Symbol, have))
		}
	}
	for _, h := range b.Holdings {
		if !seen[h.Symbol] && !busy[h.Symbol] {
			diff = append(diff, fmt.Sprintf("The account holds no %s; the app bought %s.", h.Symbol, h.Qty))
		}
	}
	s.problems = diff
	if len(diff) == 0 {
		s.mismatch = 0
		return nil
	}
	if s.mismatch++; s.mismatch >= 2 && len(b.Halted) == 0 { // positions can lag a fill for a moment
		b.Halted = diff
		s.o.Alert(context.Background(), "Monthly investing halted", strings.Join(diff, " ")+" Nothing more is bought until you look at it.")
		s.o.Audit(context.Background(), "autoinvest_halted", map[string]any{"problems": diff})
	}
	return nil
}

// owners are the plans' holdings of one symbol.
func (b *Book) owners(sym string) (out []*Holding) {
	for _, h := range b.Holdings {
		if h.Symbol == sym {
			out = append(out, h)
		}
	}
	return out
}

func shares(own []*Holding) (sum money.Shares) {
	for _, h := range own {
		sum += h.Qty
	}
	return sum
}

// split divides an amount by the shares each one holds; the last gets the
// cents that rounding leaves.
func split(total money.Cents, own []*Holding) []money.Cents {
	out, left, all := make([]money.Cents, len(own)), total, shares(own)
	for i, h := range own {
		out[i] = money.Prorate(total, h.Qty, all)
		if i == len(own)-1 {
			out[i] = left
		}
		left -= out[i]
	}
	return out
}

// share divides a position the owner accepted over the plans that hold it, by
// their shares. What none holds goes to the first plan that buys it.
func (s *Service) share(sym string, qty money.Shares, cost, value money.Cents) []*Holding {
	return divide(s.currentPlans(), s.book.owners(sym), Holding{Symbol: sym, Qty: qty, Cost: cost, Value: value})
}

func divide(plans Plans, own []*Holding, x Holding) []*Holding {
	if len(own) == 0 {
		for _, p := range plans.List {
			if slices.ContainsFunc(p.Targets, func(t invest.Target) bool { return t.Symbol == x.Symbol }) {
				x.Plan = p.ID
				break
			}
		}
		return []*Holding{&x}
	}
	costs, values, all, left := split(x.Cost, own), split(x.Value, own), shares(own), x.Qty
	out := make([]*Holding, len(own))
	for i, h := range own {
		q := money.Shares(money.Prorate(money.Cents(x.Qty), h.Qty, all))
		if i == len(own)-1 {
			q = left
		}
		left -= q
		out[i] = &Holding{Plan: h.Plan, Symbol: x.Symbol, Qty: q, Cost: costs[i], Value: values[i]}
	}
	return out
}

// Accept takes the account as it is, after the owner looked at a difference
// (a stock split, a sale made at Alpaca, a new paper account).
func (s *Service) Accept(ctx context.Context) error {
	s.op.Lock()
	defer s.op.Unlock()
	if err := s.refresh(ctx); err != nil {
		return refuse("%v", err)
	}
	if slices.ContainsFunc(s.book.Orders, func(o *Order) bool { return o.Open }) {
		return refuse("an order is still open. Try again in a few minutes")
	}
	a, err := s.o.API.Account(ctx)
	if err != nil {
		return err
	}
	ps, err := s.o.API.Positions(ctx)
	if err != nil {
		return err
	}
	b, held, more := s.book, []*Holding{}, map[string]bool{}
	for _, p := range ps {
		qty, err := alpacapaper.ParseShares(p.Qty)
		if err != nil {
			return fmt.Errorf("position %s: %w", p.Symbol, err)
		}
		if qty <= 0 || p.Side == "short" {
			return refuse("the account has borrowed %s shares. Close that at Alpaca first", p.Symbol)
		}
		var known money.Cents
		for _, h := range b.owners(p.Symbol) {
			known += h.Cost
		}
		more[p.Symbol] = p.CostBasis.Cents() > known+minOrder
		held = append(held, s.share(p.Symbol, qty, p.CostBasis.Cents(), p.MarketValue.Cents())...)
	}
	before := b.totals().Cost
	b.AccountID, b.Holdings, b.Halted = a.ID, held, nil
	if after := b.totals().Cost; before > 0 {
		b.scaleBench(after, before)
	} else {
		b.BenchShares, b.BenchOwed = 0, after
	}
	s.closeMonth(more)
	s.problems, s.mismatch = nil, 0
	s.o.Audit(ctx, "autoinvest_accepted", map[string]any{"holdings": len(held)})
	return s.save(ctx)
}

// closeMonth counts this month as bought for the plans that buy a fund the
// account has paid more for than the book knew. After a backup was restored that
// can be this very month's purchase. A split does not change what was paid.
func (s *Service) closeMonth(more map[string]bool) {
	b, period := s.book, periodOf(s.o.Now())
	const note = "counted as bought: the account held more than the app knew"
	for _, plan := range s.currentPlans().List {
		if !slices.ContainsFunc(plan.Targets, func(t invest.Target) bool { return more[t.Symbol] }) {
			continue
		}
		if p := b.purchase(plan.ID, period); p == nil {
			b.Purchases = append(b.Purchases, &Purchase{Plan: plan.ID, Name: plan.Name, Period: period, Started: s.o.Now().UTC(), Amount: plan.Amount, Parts: []Part{}, Done: true, Note: note})
		} else if !p.Done {
			p.Done, p.Note = true, note
		}
	}
}

// Tick runs the plans. The app calls it every minute.
func (s *Service) Tick(ctx context.Context) {
	if s.o.Mode == ModeOff {
		return
	}
	s.testMixes(ctx)
	s.op.Lock()
	defer s.op.Unlock()
	if s.o.API == nil {
		return
	}
	now := s.o.Now()
	plans := s.currentPlans().List
	for _, p := range plans {
		if p.On && s.book.Starts[p.ID] == "" {
			s.book.Starts[p.ID] = s.today()
		}
	}
	cal := s.calendar(ctx)
	open := cal != nil && cal.IsOpen(now)
	busy := slices.ContainsFunc(s.book.Orders, func(o *Order) bool { return o.Open })
	evening := s.pointDue(now, cal)
	if !open && !busy && !evening && now.Sub(s.refreshed) < idle && s.mismatch == 0 {
		return
	}
	if err := s.refresh(ctx); err != nil {
		s.o.Logger.Warn("monthly investing: account", "err", err)
		s.publish()
		return
	}
	if why := s.blocked(ctx, len(s.book.Halted) > 0); why != "" {
		clear(s.waiting)
		s.cancelBuys(ctx, func(*Order) bool { return true })
	} else if x, in := session(cal, now); in && now.After(x.Open.Add(afterOpen)) && now.Before(x.Close.Add(-beforeClose)) {
		for _, p := range plans {
			if !p.On {
				continue
			}
			if err := s.buy(ctx, p, false); err != nil {
				s.waiting[p.ID] = err.Error()
				s.warn(ctx, p, now, err)
			}
		}
	}
	// Left over when cancelling a stopped purchase failed at the time.
	s.cancelBuys(ctx, func(o *Order) bool { p := s.book.purchase(o.Plan, o.Period); return p == nil || p.Done })
	s.finish(ctx)
	s.benchmark(ctx, open)
	if evening {
		s.point(ctx, now)
	}
	if err := s.save(ctx); err != nil {
		s.o.Logger.Error("monthly investing: save", "err", err)
	}
}

func session(cal *market.Calendar, now time.Time) (market.Session, bool) {
	if cal == nil {
		return market.Session{}, false
	}
	return cal.SessionAt(now)
}

// warn tells the owner once a month per plan and reason that a purchase is
// held up.
func (s *Service) warn(ctx context.Context, p Plan, now time.Time, err error) {
	var hold holdUp
	if !errors.As(err, &hold) {
		return
	}
	key := periodOf(now) + ":" + hold.kind
	if s.book.Warned[p.ID] == key {
		return
	}
	if s.book.Warned == nil {
		s.book.Warned = map[int]string{}
	}
	s.book.Warned[p.ID] = key
	s.o.Alert(ctx, "Monthly investing is waiting", p.Name+": "+hold.msg)
}

// holdUp is a reason that needs the owner, unlike a price that is missing for
// a moment.
type holdUp struct{ kind, msg string }

func (h holdUp) Error() string { return h.msg }

func (s *Service) label() string {
	if s.o.Mode == ModeLive {
		return "real money"
	}
	return "Alpaca paper, virtual money"
}

// buy starts a plan's purchase of the month when it is due and sends the orders it still
// needs. manual is the owner's Buy now.
func (s *Service) buy(ctx context.Context, plan Plan, manual bool) error {
	b, now := s.book, s.o.Now()
	if len(s.problems) > 0 {
		return errors.New("the holdings are being checked again")
	}
	period := periodOf(now)
	cur := b.purchase(plan.ID, period)
	dry := s.o.Mode == ModeLive && s.o.DryRun
	if cur == nil {
		if !manual && (!b.due(plan, now, s.calendar(ctx)) || dry && b.DryPeriods[plan.ID] == period) {
			delete(s.waiting, plan.ID)
			return nil
		}
		// What other plans still buy this month is spoken for.
		limit, open, unsent := s.currentPlans().Limit, money.Cents(0), money.Cents(0)
		for _, p := range b.Purchases {
			if !p.Done && p.Period == period {
				o, u := b.pending(p)
				open, unsent = open+o, unsent+u
			}
		}
		if in := b.totals().Cost + open + unsent; in+plan.Amount > limit {
			return holdUp{"limit", fmt.Sprintf("%s is invested or being bought. Another %s would pass your total limit of %s.", in, plan.Amount, limit)}
		}
		if free := max(0, s.cash-unsent); free < plan.Amount {
			return holdUp{"cash", fmt.Sprintf("The account has %s to invest and %s is needed. Move money to Alpaca.", free, plan.Amount)}
		}
		cur = &Purchase{Plan: plan.ID, Name: plan.Name, Period: period, Started: now.UTC(), Amount: plan.Amount, Manual: manual, Parts: allocate(plan.Amount, plan.Targets, b.of(plan.ID))}
		if len(cur.Parts) == 0 {
			return errors.New("the money could not be divided over the mix")
		}
		if dry {
			return s.logOnly(ctx, cur)
		}
		b.Purchases = append(b.Purchases, cur)
	}
	if cur.Done {
		delete(s.waiting, plan.ID)
		return nil
	}
	var errs []string
	for i := range cur.Parts {
		part := &cur.Parts[i]
		n, today, open := b.sent(cur, part.Symbol, s.today())
		left := part.Amount - b.spent(cur, part.Symbol)
		if open || today || n >= tries || enough(left, part.Amount) {
			continue
		}
		if err := s.buyPart(ctx, plan, cur, part.Symbol, left, n); err != nil {
			errs = append(errs, err.Error())
			if part.Note != err.Error() { // not every minute again
				s.o.Logger.Warn("monthly investing: not bought", "plan", plan.ID, "symbol", part.Symbol, "period", period, "reason", err)
			}
			part.Note = err.Error()
		} else {
			part.Note = ""
		}
	}
	if s.waiting[plan.ID] = strings.Join(errs, " "); len(errs) == 0 {
		delete(s.waiting, plan.ID)
	}
	return nil
}

// pending is what a running purchase can still cost: its open orders, and
// what was not sent yet.
func (b *Book) pending(p *Purchase) (open, unsent money.Cents) {
	for _, part := range p.Parts {
		left := part.Amount - b.spent(p, part.Symbol)
		for _, o := range b.Orders {
			if o.of(p) && o.Symbol == part.Symbol && o.Open {
				open += o.Amount - o.Total
				left -= o.Amount - o.Total
			}
		}
		if !enough(left, part.Amount) {
			unsent += left
		}
	}
	return open, unsent
}

// of tells whether the order belongs to a purchase.
func (o *Order) of(p *Purchase) bool {
	return o.Side == "buy" && o.Plan == p.Plan && o.Period == p.Period
}

// enough: a limit order leaves a little, which is not worth another order.
func enough(left, amount money.Cents) bool { return left < max(minOrder, amount/100) }

func (b *Book) sent(p *Purchase, sym, today string) (n int, onDay, open bool) {
	for _, o := range b.Orders {
		if o.of(p) && o.Symbol == sym {
			n++
			onDay = onDay || market.ExchangeDate(o.CreatedAt) == today
			open = open || o.Open
		}
	}
	return n, onDay, open
}

func (b *Book) spent(p *Purchase, sym string) (sum money.Cents) {
	for _, o := range b.Orders {
		if o.of(p) && (sym == "" || o.Symbol == sym) {
			sum += o.Total
		}
	}
	return sum
}

// price sizes an order: a limit a little above the ask, and as many shares as
// the amount pays at that limit.
func (s *Service) price(ctx context.Context, sym string, amount money.Cents) (money.Cents, money.Shares, error) {
	if s.o.Quotes == nil {
		return 0, 0, errors.New("no prices: Alpaca market data is not set up")
	}
	qs, err := s.o.Quotes(ctx, []string{sym})
	if err != nil {
		return 0, 0, fmt.Errorf("no current price for %s", sym)
	}
	q := qs[sym].Quote
	q.Symbol = sym
	mid := (q.BidPrice + q.AskPrice) / 2
	if len(market.ValidateQuote(q, s.o.Now(), maxQuoteAge)) > 0 || q.AskPrice < 1 || q.AskPrice-q.BidPrice > maxSpread*mid {
		return 0, 0, fmt.Errorf("waiting for a reliable price for %s", sym)
	}
	limit := money.Up(q.AskPrice * (1 + overAsk/10_000))
	qty := money.SharesFor(amount, limit)
	if qty <= 0 {
		return 0, 0, fmt.Errorf("%s buys no %s", amount, sym)
	}
	return limit, qty, nil
}

// logOnly is a month's purchase in dry run.
func (s *Service) logOnly(ctx context.Context, p *Purchase) error {
	var orders []DryOrder
	for _, part := range p.Parts {
		limit, qty, err := s.price(ctx, part.Symbol, part.Amount)
		if err != nil {
			return err
		}
		orders = append(orders, DryOrder{At: s.o.Now().UTC(), Plan: p.Plan, Symbol: part.Symbol, Qty: qty.String(), Limit: limit})
	}
	for _, o := range orders {
		s.o.Audit(ctx, "autoinvest_dry_run_order", map[string]any{"plan": p.Plan, "symbol": o.Symbol, "qty": o.Qty, "limit_cents": int64(o.Limit)})
	}
	b := s.book
	if b.DryPeriods == nil {
		b.DryPeriods = map[int]string{}
	}
	b.DryRuns, b.DryPeriods[p.Plan] = append(b.DryRuns, orders...), p.Period
	b.DryRuns = b.DryRuns[max(0, len(b.DryRuns)-100):]
	delete(s.waiting, p.Plan)
	return nil
}

// buyPart sends one order, after checking everything once more against the
// account itself.
func (s *Service) buyPart(ctx context.Context, plan Plan, p *Purchase, sym string, amount money.Cents, n int) error {
	// Alpaca refuses to buy what is being sold.
	if slices.ContainsFunc(s.book.Orders, func(o *Order) bool { return o.Open && o.Side == "sell" && o.Symbol == sym }) {
		return fmt.Errorf("waiting until the sale of %s is done", sym)
	}
	limit, qty, err := s.price(ctx, sym, amount)
	if err != nil {
		return err
	}
	most := money.ValueUp(limit, qty)
	if err := s.room(ctx, most); err != nil {
		return err
	}
	o := &Order{ClientID: fmt.Sprintf("gc-monthly-%s-%s-p%d-%s-%d", s.book.ID, p.Period, p.Plan, sym, n+1), Plan: p.Plan, Period: p.Period, Symbol: sym, Side: "buy", Qty: qty.String(),
		Limit: limit, Amount: most, CreatedAt: s.o.Now().UTC(), Open: true, Status: "sending"}
	s.book.Orders = append(s.book.Orders, o)
	if err := s.save(ctx); err != nil { // never send what is not written down
		s.book.Orders = s.book.Orders[:len(s.book.Orders)-1]
		return fmt.Errorf("the order could not be saved, so it was not sent: %w", err)
	}
	// Asked last, so disarming, the kill switch or a new plan still stops this one.
	why := s.blocked(ctx, len(s.book.Halted) > 0)
	if cur, ok := s.currentPlans().get(p.Plan); why == "" && (!ok || !cur.On || cur.mix() != plan.mix() || cur.Amount != p.Amount) {
		why = "the plan changed"
	}
	if why != "" || ctx.Err() != nil {
		s.book.Orders = s.book.Orders[:len(s.book.Orders)-1]
		return errors.Join(errors.New("not sent: "+why), s.save(ctx))
	}
	return s.send(ctx, o)
}

// room checks the total limit of all plans and the cash with what Alpaca says
// now.
func (s *Service) room(ctx context.Context, cost money.Cents) error {
	// An order sent a moment ago may have filled. Booking that first keeps it
	// from being counted twice: as a holding and as an open order.
	if err := s.settle(ctx); err != nil {
		return errors.New("the open orders could not be read")
	}
	ps, err := s.o.API.Positions(ctx)
	if err != nil {
		return errors.New("the account could not be read")
	}
	a, err := s.o.API.Account(ctx)
	if err != nil {
		return errors.New("the account could not be read")
	}
	// Of each holding the higher cost counts, Alpaca's or the book's, because
	// Alpaca's positions can be a moment behind a fill.
	held := map[string]money.Cents{}
	for _, h := range s.book.Holdings {
		held[h.Symbol] += h.Cost
	}
	for _, p := range ps {
		c := p.CostBasis.Cents()
		held[p.Symbol] = max(held[p.Symbol], c, -c)
	}
	var in, open money.Cents
	for _, c := range held {
		in += c
	}
	for _, o := range s.book.Orders {
		if o.Open && o.Side == "buy" {
			open += o.Amount - o.Total // the rest is in the holdings
		}
	}
	if limit := s.currentPlans().Limit; in+open+cost > limit {
		return fmt.Errorf("%s is invested or on order; %s more would pass your total limit of %s", in+open, cost, limit)
	}
	// Alpaca already takes open orders off the buying power, not off the cash.
	if free := money.Min(a.Cash.Cents()-open, a.NonMarginableBuyingPower.Cents()); free < cost {
		return fmt.Errorf("the account has %s to invest and %s is needed", max(free, 0), cost)
	}
	return nil
}

func (s *Service) send(ctx context.Context, o *Order) error {
	req := alpacapaper.OrderRequest{Symbol: o.Symbol, Qty: o.Qty, Side: o.Side, Type: "market", TimeInForce: "day", ClientOrderID: o.ClientID}
	if o.Limit > 0 {
		req.Type, req.LimitPrice = "limit", fmt.Sprintf("%d.%02d", o.Limit/100, o.Limit%100)
	}
	s.o.Logger.Info("monthly investing: sending order", "mode", s.o.Mode, "symbol", o.Symbol, "side", o.Side, "qty", o.Qty, "client_order_id", o.ClientID)
	s.o.Audit(ctx, "autoinvest_order", map[string]any{"mode": s.o.Mode, "symbol": o.Symbol, "side": o.Side, "qty": o.Qty, "limit_cents": int64(o.Limit), "client_order_id": o.ClientID})
	r, err := s.o.API.PlaceOrder(ctx, req)
	if err != nil {
		// Alpaca also refuses an id it has seen before (an older database):
		// then that order is the one that counts.
		found, lerr := s.o.API.OrderByClientID(ctx, o.ClientID)
		var rej *alpacapaper.RejectedError
		switch {
		case lerr == nil:
			r, err = found, nil
		case errors.Is(lerr, alpacapaper.ErrNotFound) && errors.As(err, &rej):
			o.Open, o.Status, o.Note = false, "rejected", rej.Message
			s.o.Alert(ctx, "Alpaca refused an order", fmt.Sprintf("%s %s (%s): %s", o.Side, o.Symbol, s.label(), rej.Message))
			return errors.Join(refuse("Alpaca refused %s: %s", o.Symbol, rej.Message), s.save(ctx))
		default:
			return s.save(ctx) // unknown: settle finds out, nothing is sent again
		}
	}
	if err = s.book.apply(o, r); err != nil {
		s.o.Logger.Error("monthly investing: order", "err", err)
	}
	if o.Side == "buy" { // the next plan must not count on this money
		s.cash = max(0, s.cash-max(o.Amount, o.Total))
	}
	return s.save(ctx)
}

func (b *Book) recount() {
	for _, p := range b.Purchases {
		p.Spent = b.spent(p, "")
		for i := range p.Parts {
			p.Parts[i].Spent = b.spent(p, p.Parts[i].Symbol)
		}
	}
}

// finish closes the purchases that have nothing left to do.
func (s *Service) finish(ctx context.Context) {
	b := s.book
	b.recount()
	for _, p := range b.Purchases {
		if p.Done {
			continue
		}
		done, short := true, []string{}
		for _, part := range p.Parts {
			n, today, open := b.sent(p, part.Symbol, s.today())
			if enough(part.Amount-b.spent(p, part.Symbol), part.Amount) && !open {
				continue
			}
			if open || today || n < tries {
				done = false
			} else {
				short = append(short, part.Symbol)
			}
		}
		if !done && periodOf(s.o.Now()) != p.Period && !b.openBuy(p.Plan) {
			done, short = true, []string{"the month ended"}
		}
		if !done {
			continue
		}
		p.Done = true
		body := fmt.Sprintf("%s: %s invested for %s (%s).", p.name(), p.Spent, p.Period, s.label())
		if len(short) > 0 {
			p.Note = "not everything could be bought: " + strings.Join(short, ", ")
			body += " " + strings.ToUpper(p.Note[:1]) + p.Note[1:] + "."
		}
		s.o.Alert(ctx, "Monthly purchase", body)
	}
}

func (p *Purchase) name() string { return cmp.Or(p.Name, "Your plan") }

func (b *Book) openBuy(plan int) bool {
	return slices.ContainsFunc(b.Orders, func(o *Order) bool { return o.Open && o.Side == "buy" && o.Plan == plan })
}

// cancelBuys cancels the open purchases that match.
func (s *Service) cancelBuys(ctx context.Context, match func(*Order) bool) {
	if s.o.API == nil {
		return
	}
	for _, o := range s.book.Orders {
		if !o.Open || o.Side != "buy" || !match(o) {
			continue
		}
		r, err := s.o.API.OrderByClientID(ctx, o.ClientID)
		if err == nil && !final(r.Status) {
			if err = s.o.API.CancelOrder(ctx, r.ID); err == nil {
				r, err = s.o.API.OrderByClientID(ctx, o.ClientID)
			}
		}
		if err == nil {
			err = s.book.apply(o, r)
		}
		if err != nil { // tried again every minute while purchases are blocked
			s.o.Logger.Warn("monthly investing: cancel", "client_order_id", o.ClientID, "err", err)
		}
	}
}

// stopPurchases ends the purchases in progress, of one plan or of all (nil),
// because the owner changed their mind. One that bought nothing is forgotten,
// so Buy now works again.
func (s *Service) stopPurchases(ctx context.Context, note string, plan *int) {
	b, hit := s.book, func(id int) bool { return plan == nil || *plan == id }
	s.cancelBuys(ctx, func(o *Order) bool { return hit(o.Plan) })
	b.Purchases = slices.DeleteFunc(b.Purchases, func(p *Purchase) bool {
		return hit(p.Plan) && !p.Done && !slices.ContainsFunc(b.Orders, func(o *Order) bool { return o.of(p) })
	})
	for _, p := range b.Purchases {
		if hit(p.Plan) && !p.Done {
			p.Done, p.Note, p.Spent = true, note, b.spent(p, "")
		}
	}
}

// BuyNow makes one plan's purchase of this calendar month right away, in place
// of the scheduled one. A plan buys once a month. seen is the mix and the amount the
// owner was shown for the plan with its ID: if another plan is saved by now, nothing is bought.
func (s *Service) BuyNow(ctx context.Context, seen Plan) error {
	s.op.Lock()
	defer s.op.Unlock()
	if why := s.blocked(ctx, len(s.book.Halted) > 0); why != "" {
		return refuse("nothing was bought: %s", why)
	}
	now := s.o.Now()
	if _, open := session(s.calendar(ctx), now); !open {
		return refuse("the market is closed. Buy now works on trading days from 9:30 AM to 4 PM New York time")
	}
	if err := s.refresh(ctx); err != nil {
		return refuse("%v", err)
	}
	plan, ok := s.currentPlans().get(seen.ID)
	if !ok {
		return refuse("nothing was bought: this plan was removed")
	}
	if !plan.On {
		return refuse("nothing was bought: %q is paused", plan.Name)
	}
	if plan.mix() != seen.mix() || plan.Amount != seen.Amount {
		return refuse("nothing was bought: the saved plan is not the one you were shown. Check it and try again")
	}
	period := periodOf(now)
	if p := s.book.purchase(plan.ID, period); p != nil {
		return refuse("the purchase for %s was already made. Next: %s", period, s.book.next(plan, now, s.calendar(ctx), false))
	}
	err := s.buy(ctx, plan, true)
	msg := s.waiting[plan.ID]
	s.finish(ctx)
	if serr := s.save(ctx); serr != nil {
		return serr
	}
	if err != nil {
		return refuse("%v", err)
	}
	if p := s.book.purchase(plan.ID, period); msg != "" && p != nil && p.Spent == 0 && !s.book.openBuy(plan.ID) {
		return refuse("nothing is bought yet: %s. The app keeps trying", msg)
	}
	return nil
}

// Sell sells everything one plan holds of a symbol at the market price and
// pauses that plan. It needs no arming: a lock must not trap what is held.
func (s *Service) Sell(ctx context.Context, plan int, sym string) error {
	sym = strings.ToUpper(strings.TrimSpace(sym))
	if s.o.API == nil || s.o.Mode == ModeOff {
		return refuse("the Alpaca account is not connected")
	}
	if s.o.Mode == ModeLive && s.o.DryRun {
		return refuse("AUTOINVEST_DRY_RUN=true: nothing is sent to Alpaca. Sell in the Alpaca app, or switch dry run off")
	}
	s.op.Lock()
	defer s.op.Unlock()
	if _, open := session(s.calendar(ctx), s.o.Now()); !open {
		return refuse("the market is closed. Selling works on trading days from 9:30 AM to 4 PM New York time")
	}
	if err := s.refresh(ctx); err != nil {
		return refuse("%v", err)
	}
	b := s.book
	if b.holding(plan, sym) == nil {
		return refuse("this plan holds no %s", sym)
	}
	for _, o := range b.Orders {
		switch {
		case !o.Open || o.Symbol != sym:
		case o.Side == "sell" && o.Plan == plan:
			return nil // already on its way
		case o.Plan != plan: // Alpaca refuses both ways at once
			return refuse("another plan has an open order for %s. Try again in a few minutes", sym)
		}
	}
	if err := s.pause(ctx, plan); err != nil {
		return err
	}
	s.stopPurchases(ctx, "stopped: "+sym+" was sold", &plan)
	if b.openBuy(plan) {
		return errors.Join(refuse("a purchase is still being cancelled. The plan is paused; try again in a minute"), s.save(ctx))
	}
	ps, err := s.o.API.Positions(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(ps, func(p alpacapaper.Position) bool { return p.Symbol == sym })
	if i < 0 || ps[i].Side == "short" {
		return refuse("the account holds no %s", sym)
	}
	// Alone, all of the position goes, down to its last decimal. Otherwise the
	// other plans keep theirs.
	h, qty := b.holding(plan, sym), ps[i].Qty
	if h == nil {
		return errors.Join(refuse("this plan holds no %s", sym), s.save(ctx))
	}
	has, err := alpacapaper.ParseShares(ps[i].Qty)
	if err != nil {
		return err
	}
	// The position can also still show what another plan just sold.
	if d := has - h.Qty; len(b.owners(sym)) > 1 || len(b.Halted) == 0 && (d > qtySlack || d < -qtySlack) {
		qty = min(h.Qty, has).String()
	}
	o := &Order{ClientID: fmt.Sprintf("gc-monthly-%s-sell-p%d-%s-%d", b.ID, plan, sym, s.o.Now().Unix()), Plan: plan, Symbol: sym, Side: "sell", Qty: qty,
		CreatedAt: s.o.Now().UTC(), Open: true, Status: "sending"}
	b.Orders = append(b.Orders, o)
	if err := s.save(ctx); err != nil {
		b.Orders = b.Orders[:len(b.Orders)-1]
		return err
	}
	return s.send(ctx, o)
}

func (s *Service) pause(ctx context.Context, plan int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.plans.get(plan)
	if !ok || !p.On {
		return nil
	}
	p.On = false
	return s.putPlans(ctx, s.plans.with(p))
}

// benchmark turns the money spent into SPY shares at the price of the moment.
func (s *Service) benchmark(ctx context.Context, open bool) {
	b := s.book
	if len(b.Holdings) == 0 && b.BenchOwed == 0 || !open || s.o.Quotes == nil {
		return
	}
	qs, err := s.o.Quotes(ctx, []string{invest.Benchmark})
	if err != nil {
		return
	}
	q := qs[invest.Benchmark].Quote
	q.Symbol = invest.Benchmark
	if mid := (q.BidPrice + q.AskPrice) / 2; len(market.ValidateQuote(q, s.o.Now(), maxQuoteAge)) == 0 && q.AskPrice-q.BidPrice <= maxSpread*mid {
		b.BenchPrice = money.Nearest(mid)
		b.BenchShares += money.SharesFor(b.BenchOwed, b.BenchPrice)
		b.BenchOwed = 0
	}
}

// pointDue: the evening of a trading day that has no point yet.
func (s *Service) pointDue(now time.Time, cal *market.Calendar) bool {
	date := market.ExchangeDate(now)
	if cal == nil || len(s.book.Holdings) == 0 || now.In(market.Exchange).Hour() < market.EveningHour {
		return false
	}
	_, ok := cal.SessionOn(date)
	n := len(s.book.Points)
	return ok && (n == 0 || s.book.Points[n-1].Date < date)
}

// point records the day, with SPY at its close.
func (s *Service) point(ctx context.Context, now time.Time) {
	b, date := s.book, market.ExchangeDate(now)
	if len(b.Holdings) == 0 || s.o.Data == nil {
		return
	}
	bars, _, _, err := s.o.Data.AdjustedDailyClosed(ctx, []string{invest.Benchmark}, now.AddDate(0, 0, -7), now)
	if err != nil {
		s.o.Logger.Warn("monthly investing: SPY close", "err", err)
		return
	}
	for _, x := range bars[invest.Benchmark] {
		if market.ExchangeDate(x.Start) == date && x.Close > 0 {
			b.BenchPrice = money.Nearest(x.Close)
			t := b.totals()
			b.Points = append(b.Points, Point{Date: date, Value: t.Value, Cost: t.Cost, Benchmark: t.Benchmark})
			b.Points = b.Points[max(0, len(b.Points)-keepPoints):]
			return
		}
	}
}
