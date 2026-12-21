package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
)

// splitBlockDays is how many calendar days after a split's ex-date new
// entries stay blocked: stored bars are unadjusted (adjustment=raw), so
// indicators that look back across the ex-date see a fake price jump.
const splitBlockDays = 5

// haltAfter is how long an exit may work unfilled, with no fresh quote,
// before it is reported as a possible trading halt.
const (
	haltAfter      = 3 * time.Minute
	haltQuoteStale = 2 * time.Minute
)

// corpActions tracks splits for the traded symbols and exits that look
// stuck on a halted stock (D-052).
type corpActions struct {
	mu        sync.Mutex
	splits    []market.Split
	day       string
	fetchedAt time.Time
	err       error
	haltSent  map[string]bool // order ids already alerted
}

// refreshSplits loads splits for the universe and open positions once per
// exchange day (retrying after 30 minutes on an error).
func (a *App) refreshSplits(ctx context.Context) {
	sp, ok := a.market.Splits()
	if !ok || !a.cfg.AlpacaConfigured() {
		return
	}
	now := a.market.Now()
	day := market.ExchangeDate(now)
	c := &a.corp
	c.mu.Lock()
	fresh := c.day == day && (c.err == nil || now.Sub(c.fetchedAt) < 30*time.Minute)
	c.mu.Unlock()
	if fresh {
		return
	}
	syms := append(a.symbols(), a.engine.OpenSymbols(ctx)...)
	seen := map[string]bool{}
	var uniq []string
	for _, s := range syms {
		if !seen[s] {
			seen[s] = true
			uniq = append(uniq, s)
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := sp.Splits(cctx, uniq, now.AddDate(0, 0, -splitBlockDays-2), now.AddDate(0, 0, 14))
	c.mu.Lock()
	c.day, c.fetchedAt, c.err = day, now, err
	if err == nil {
		c.splits = list
	}
	c.mu.Unlock()
	if err != nil {
		a.log.Warn("split lookup failed", "err", err)
		return
	}
	// Warn about a split before it happens for anything held (positions
	// normally close at the end of the day, so this should be rare).
	held := map[string]bool{}
	for _, s := range a.engine.OpenSymbols(ctx) {
		held[s] = true
	}
	for _, s := range list {
		if held[s.Symbol] && s.ExDate > day {
			a.alerts.Send(ctx, "health", "Stock split ahead on "+s.Symbol,
				fmt.Sprintf("%s splits %g-for-%g on %s while a position is open.", s.Symbol, s.NewRate, s.OldRate, s.ExDate))
		}
	}
}

// splitGate blocks entries on a symbol from its split's ex-date for
// splitBlockDays calendar days.
func (a *App) splitGate(symbol string, now time.Time) *risk.Gate {
	c := &a.corp
	c.mu.Lock()
	defer c.mu.Unlock()
	today := market.ExchangeDate(now)
	for _, s := range c.splits {
		if s.Symbol != symbol || s.ExDate > today {
			continue
		}
		ex, err := time.Parse("2006-01-02", s.ExDate)
		if err != nil {
			continue
		}
		t, _ := time.Parse("2006-01-02", today)
		if t.Sub(ex) <= splitBlockDays*24*time.Hour {
			kind := "split"
			if s.Reverse {
				kind = "reverse split"
			}
			return &risk.Gate{Check: risk.Check{Name: "stock_split", Passed: false, Blocking: true,
				Detail: fmt.Sprintf("%s %g-for-%g on %s: bars before it are unadjusted, so entries wait %d days", kind, s.NewRate, s.OldRate, s.ExDate, splitBlockDays)}}
		}
	}
	return nil
}

// UpcomingSplits lists the splits known for the traded symbols.
func (a *App) UpcomingSplits() []market.Split {
	a.corp.mu.Lock()
	defer a.corp.mu.Unlock()
	return append([]market.Split{}, a.corp.splits...)
}

// checkHalts alerts once per exit order that has worked for haltAfter
// while the symbol's quote has gone stale: the usual sign of a trading
// halt. Nothing else can be done until trading resumes.
func (a *App) checkHalts(ctx context.Context, now time.Time) {
	cal, err := a.market.CachedCalendar(ctx)
	if err != nil || !cal.IsOpen(now) {
		return
	}
	orders, err := a.engine.Orders(ctx, broker.OrderFilter{OpenOnly: true, Limit: 100})
	if err != nil {
		return
	}
	c := &a.corp
	for _, o := range orders {
		if o.Side != broker.Sell {
			continue
		}
		c.mu.Lock()
		if c.haltSent == nil {
			c.haltSent = map[string]bool{}
		}
		sent := c.haltSent[o.ID]
		c.mu.Unlock()
		if sent {
			continue
		}
		q, ok, err := a.market.StoredQuote(ctx, o.Symbol)
		if err != nil {
			continue
		}
		var qt time.Time
		if ok {
			qt = q.Quote.Time
		}
		if !haltSuspect(o, now, qt) {
			continue
		}
		age := now.Sub(qt)
		c.mu.Lock()
		c.haltSent[o.ID] = true
		c.mu.Unlock()
		quote := "no quote"
		if ok {
			quote = fmt.Sprintf("last quote %s ago", age.Round(time.Second))
		}
		msg := fmt.Sprintf("Exit for %s has not filled for %s and %s: the stock may be halted. The order keeps working; check the symbol in the Alpaca app.",
			o.Symbol, now.Sub(o.CreatedAt).Round(time.Minute), quote)
		a.log.Warn("possible trading halt", "symbol", o.Symbol, "order", o.ID)
		a.audit(ctx, "possible_halt", map[string]any{"symbol": o.Symbol, "order": o.ID})
		a.alerts.Send(ctx, "health", "Possible trading halt: "+o.Symbol, msg)
	}
}

// haltSuspect: a sell that has worked for haltAfter while the newest quote
// (zero time = none) is older than haltQuoteStale.
func haltSuspect(o broker.Order, now, quoteAt time.Time) bool {
	if o.Side != broker.Sell || o.Status.Final() || now.Sub(o.CreatedAt) < haltAfter {
		return false
	}
	return quoteAt.IsZero() || now.Sub(quoteAt) >= haltQuoteStale
}

// onTradeUpdate is called by the trade stream for every order event. It
// only schedules a REST refresh of open orders (never books from the
// event itself), so duplicates and gaps are harmless.
func (a *App) onTradeUpdate(u alpacapaper.TradeUpdate) {
	switch u.Event {
	case "new", "accepted", "pending_new", "pending_cancel", "pending_replace", "calculated":
		return // nothing to book
	}
	select {
	case a.kickCh() <- struct{}{}:
	default: // a refresh is already queued
	}
}

func (a *App) kickCh() chan struct{} {
	a.corp.mu.Lock()
	defer a.corp.mu.Unlock()
	if a.orderKick == nil {
		a.orderKick = make(chan struct{}, 1)
	}
	return a.orderKick
}

// orderLoop books order progress shortly after a stream event, batching
// bursts (a partial fill is often followed by the fill).
func (a *App) orderLoop(ctx context.Context) {
	ch := a.kickCh()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
		if err := a.engine.ProcessOrders(ctx); err != nil {
			a.log.Warn("process orders after trade update", "err", err)
		}
		a.kickLive()
	}
}
