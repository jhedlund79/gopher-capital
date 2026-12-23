package autoinvest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

type memStore struct {
	kv   map[string]string
	fail bool
}

func (m *memStore) Settings(context.Context) (map[string]string, error) { return maps.Clone(m.kv), nil }
func (m *memStore) PutSettings(_ context.Context, kv map[string]string, _ time.Time) error {
	if m.fail {
		return errors.New("disk full")
	}
	maps.Copy(m.kv, kv)
	return nil
}

// fakeAlpaca fills limit orders at the ask when fill is set.
type fakeAlpaca struct {
	id     string
	cash   float64
	ask    map[string]float64
	fill   bool
	orders map[string]*alpacapaper.Order
	sent   []alpacapaper.OrderRequest
	held   map[string]*pos
	// onPlace runs instead of the normal answer when set.
	onPlace func(r alpacapaper.OrderRequest) error
}

func writeMarker(r *rig, nonce string) error {
	return os.WriteFile(r.o.MarkerPath, []byte(nonce), 0o600)
}

type pos struct{ qty, cost float64 }

func amount(d float64) alpacapaper.Amount { return alpacapaper.Amount(money.Nearest(d)) }

func (f *fakeAlpaca) Account(context.Context) (alpacapaper.Account, error) {
	return alpacapaper.Account{ID: f.id, Status: "ACTIVE", Cash: amount(f.cash), NonMarginableBuyingPower: amount(f.cash)}, nil
}
func (f *fakeAlpaca) Positions(context.Context) (out []alpacapaper.Position, _ error) {
	for s, p := range f.held {
		out = append(out, alpacapaper.Position{Symbol: s, Qty: fmt.Sprintf("%.6f", p.qty), Side: "long", CostBasis: amount(p.cost), MarketValue: amount(p.qty * f.ask[s])})
	}
	return out, nil
}
func (f *fakeAlpaca) OpenOrders(context.Context) (out []alpacapaper.Order, _ error) {
	for _, o := range f.orders {
		if !final(o.Status) {
			out = append(out, *o)
		}
	}
	return out, nil
}
func (f *fakeAlpaca) OrderByClientID(_ context.Context, id string) (alpacapaper.Order, error) {
	if o, ok := f.orders[id]; ok {
		return *o, nil
	}
	return alpacapaper.Order{}, alpacapaper.ErrNotFound
}
func (f *fakeAlpaca) accept(r alpacapaper.OrderRequest) alpacapaper.Order {
	o := &alpacapaper.Order{ID: "A" + r.ClientOrderID, ClientOrderID: r.ClientOrderID, Symbol: r.Symbol, Side: r.Side, Qty: r.Qty, FilledQty: "0", Status: "new"}
	f.orders[r.ClientOrderID] = o
	if f.fill {
		f.execute(o, 1)
	}
	return *o
}
func (f *fakeAlpaca) execute(o *alpacapaper.Order, part float64) {
	q, _ := alpacapaper.ParseShares(o.Qty)
	qty, px := q.Float()*part, f.ask[o.Symbol]
	avg := fmt.Sprintf("%.4f", px)
	o.FilledQty, o.FilledAvgPrice, o.Status = fmt.Sprintf("%.6f", qty), &avg, "filled"
	if part < 1 {
		o.Status = "partially_filled"
	}
	p := f.held[o.Symbol]
	if o.Side == "sell" {
		f.cash += qty * px
		p.cost -= p.cost * qty / p.qty
		if p.qty -= qty; p.qty < 1e-6 {
			delete(f.held, o.Symbol)
		}
		return
	}
	if p == nil {
		p = &pos{}
		f.held[o.Symbol] = p
	}
	p.qty, p.cost, f.cash = p.qty+qty, p.cost+qty*px, f.cash-qty*px
}
func (f *fakeAlpaca) PlaceOrder(_ context.Context, r alpacapaper.OrderRequest) (alpacapaper.Order, error) {
	f.sent = append(f.sent, r)
	if f.onPlace != nil {
		if err := f.onPlace(r); err != nil {
			return alpacapaper.Order{}, err
		}
	}
	if _, dup := f.orders[r.ClientOrderID]; dup {
		return alpacapaper.Order{}, &alpacapaper.RejectedError{Status: 422, Message: "client_order_id must be unique"}
	}
	return f.accept(r), nil
}
func (f *fakeAlpaca) CancelOrder(_ context.Context, id string) error {
	for _, o := range f.orders {
		if o.ID == id {
			o.Status = "canceled"
		}
	}
	return nil
}

type rig struct {
	t      *testing.T
	s      *Service
	api    *fakeAlpaca
	store  *memStore
	now    time.Time
	kill   string
	mu     sync.Mutex // alerts about the lock come from their own goroutine
	alerts []string
	o      Options
	limit  money.Cents // saved with every plan
}

func et(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, market.Exchange)
	if err != nil {
		panic(err)
	}
	return t
}

type closes struct{ r *rig }

func (c closes) AdjustedDailyClosed(_ context.Context, syms []string, _, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	out := map[string][]market.Bar{}
	for _, s := range syms {
		out[s] = []market.Bar{{Symbol: s, Start: to.Truncate(time.Hour), Close: c.r.api.ask[s]}}
	}
	return out, "", "", nil
}

func newRig(t *testing.T, mode string, edit func(*Options)) *rig {
	t.Helper()
	r := &rig{t: t, limit: 100_000, now: et("2027-01-04 11:00"), store: &memStore{kv: map[string]string{}},
		api: &fakeAlpaca{id: "acct-1", cash: 1000, fill: true, ask: map[string]float64{"SPY": 500, "VXUS": 50, "BND": 70},
			orders: map[string]*alpacapaper.Order{}, held: map[string]*pos{}}}
	r.o = Options{Store: r.store, Mode: mode, API: r.api, Now: func() time.Time { return r.now }, MarkerPath: filepath.Join(t.TempDir(), "armed"),
		Quotes: func(_ context.Context, syms []string) (map[string]market.QuoteResult, error) {
			out := map[string]market.QuoteResult{}
			for _, s := range syms {
				out[s] = market.QuoteResult{Quote: market.Quote{Symbol: s, Time: r.now, BidPrice: r.api.ask[s] - 0.01, AskPrice: r.api.ask[s], BidSize: 1, AskSize: 1}}
			}
			return out, nil
		},
		Calendar: func(context.Context) (*market.Calendar, error) {
			var ss []market.Session
			from, to := r.now.AddDate(0, 0, -14), r.now.AddDate(0, 0, 30)
			for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
				if date := d.In(market.Exchange).Format(time.DateOnly); d.In(market.Exchange).Weekday()%6 != 0 && date != "2027-01-01" {
					ss = append(ss, market.Session{Date: date, Open: et(date + " 09:30"), Close: et(date + " 16:00")})
				}
			}
			return market.NewCalendar(ss, market.ExchangeDate(from), market.ExchangeDate(to)), nil
		},
		Data: closes{r},
		Simulate: func(context.Context, []invest.Target) (*invest.Simulation, error) {
			return &invest.Simulation{From: "2017-01-03", To: "2026-12-31", Stats: longterm.Stats{CAGR: .1, MaxDrawdown: .3}, BenchmarkStats: longterm.Stats{CAGR: .14, MaxDrawdown: .34}}, nil
		},
		Kill:   func(context.Context) (string, error) { return r.kill, nil },
		Shared: func(context.Context) ([]Item, error) { return []Item{{Title: "Backups", Met: true}}, nil },
		Alert: func(_ context.Context, title, body string) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.alerts = append(r.alerts, title+": "+body)
		}}
	if edit != nil {
		edit(&r.o)
	}
	r.start()
	return r
}

func (r *rig) start() {
	r.t.Helper()
	s, err := New(context.Background(), r.o)
	if err != nil {
		r.t.Fatal(err)
	}
	r.s = s
}

var spy = Plan{Name: "S&P 500", Targets: []invest.Target{{Symbol: "SPY", WeightBps: 10_000}}, Amount: 10_000, Day: 4, On: true}

// save saves the first plan, or changes it; add saves one more.
func (r *rig) save(p Plan) {
	r.t.Helper()
	if len(r.s.currentPlans().List) > 0 {
		p.ID = 1
	}
	r.put(p)
}
func (r *rig) add(p Plan) Plan {
	r.t.Helper()
	p.ID = 0
	r.put(p)
	list := r.s.currentPlans().List
	return list[len(list)-1]
}
func (r *rig) put(p Plan) {
	r.t.Helper()
	if err := r.s.SavePlan(context.Background(), p, r.limit); err != nil {
		r.t.Fatal(err)
	}
}
func (r *rig) plan() Plan { p, _ := r.s.currentPlans().get(1); return p }

// id is the id of an order of the first plan in January 2027.
func (r *rig) id(sym string, n int) string {
	return fmt.Sprintf("gc-monthly-%s-2027-01-p1-%s-%d", r.s.book.ID, sym, n)
}
func (r *rig) phrase() string { return Phrase(r.s.currentPlans()) }
func (r *rig) arm() error {
	return r.s.Arm(context.Background(), r.phrase(), r.s.currentPlans().List)
}
func (r *rig) tick()       { r.s.Tick(context.Background()) }
func (r *rig) at(s string) { r.now = et(s); r.tick() }
func (r *rig) view() View  { return r.s.View(context.Background()) }
func (r *rig) sent(n int) {
	r.t.Helper()
	if len(r.api.sent) != n {
		r.t.Fatalf("orders sent: %d, want %d: %+v", len(r.api.sent), n, r.api.sent)
	}
}

func TestBuysOnceAMonth(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.at("2027-01-04 09:45") // too close to the open
	r.sent(0)
	r.at("2027-01-04 11:00")
	r.sent(1)
	o := r.api.sent[0]
	if o.Type != "limit" || o.TimeInForce != "day" || o.LimitPrice != "501.00" || o.Symbol != "SPY" || o.ClientOrderID != r.id("SPY", 1) {
		t.Fatalf("%+v", o)
	}
	for range 5 {
		r.now = r.now.Add(time.Minute)
		r.tick()
	}
	r.start() // a restart
	r.tick()
	r.at("2027-01-05 11:00")
	r.at("2027-02-03 11:00")
	r.sent(1)
	v := r.view()
	if p := v.Purchases[0]; !p.Done || p.Note != "" || p.Spent > 10_000 || p.Spent < 9_900 {
		t.Fatalf("%+v", p)
	}
	if v.Plans[0].NextDate != "2027-02-04" || v.Halted || v.Totals.Cost != v.Purchases[0].Spent {
		t.Fatalf("%+v", v)
	}
	r.at("2027-02-04 11:00")
	r.sent(2)
	if v := r.view(); len(v.Purchases) != 2 || v.Totals.Cost > 20_000 {
		t.Fatalf("%+v", v.Totals)
	}
}

func TestSchedule(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	p := spy
	p.Day = 1 // January 1 is a holiday, then a weekend: the 4th
	r.now = et("2026-12-31 12:00")
	r.save(p)
	r.tick()
	if d := r.view().Plans[0].NextDate; d != "2027-01-04" {
		t.Fatal(d)
	}
	r.at("2027-01-04 12:00")
	r.sent(1)

	// Switched on after the day: nothing is made up for.
	r = newRig(t, ModePaper, nil)
	r.now = et("2027-01-06 11:00")
	r.save(spy)
	r.tick()
	r.sent(0)
	if d := r.view().Plans[0].NextDate; d != "2027-02-04" {
		t.Fatal(d)
	}
	// Moving the day to one that just passed does not buy at once either.
	p = spy
	p.Day = 5
	r.save(p)
	r.tick()
	r.sent(0)

	// The Mac was off for some days, or for too long.
	r = newRig(t, ModePaper, nil)
	r.now = et("2027-01-03 11:00")
	r.save(spy)
	r.at("2027-01-08 11:00")
	r.sent(1)
	r = newRig(t, ModePaper, nil)
	r.now = et("2027-01-03 11:00")
	r.save(spy)
	r.at("2027-01-20 11:00")
	r.sent(0)
}

func TestUncertainOrderIsNeverSentTwice(t *testing.T) {
	// Accepted, but the answer got lost.
	r := newRig(t, ModePaper, nil)
	r.api.onPlace = func(q alpacapaper.OrderRequest) error {
		r.api.accept(q)
		return fmt.Errorf("%w: timeout", alpacapaper.ErrUncertain)
	}
	r.save(spy)
	r.tick()
	r.tick()
	r.sent(1)
	if v := r.view(); v.Orders[0].Status != "filled" || v.Halted {
		t.Fatalf("%+v", v.Orders[0])
	}
	// Never arrived: given up after two minutes, tried again the next day.
	r = newRig(t, ModePaper, nil)
	r.api.onPlace = func(alpacapaper.OrderRequest) error { return fmt.Errorf("%w: timeout", alpacapaper.ErrUncertain) }
	r.save(spy)
	r.tick()
	r.now = r.now.Add(3 * time.Minute)
	r.tick()
	r.sent(1)
	r.api.onPlace = nil
	r.at("2027-01-05 11:00")
	r.sent(2)
	if v := r.view(); v.Totals.Cost == 0 || v.Purchases[0].Period != "2027-01" {
		t.Fatalf("%+v", v)
	}
}

func TestOldDatabaseDoesNotBuyAgain(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	old := maps.Clone(r.store.kv)
	r.tick()
	r.sent(1)
	held := r.api.held["SPY"].qty
	r.store.kv = old
	r.start()
	for range 5 {
		r.now = r.now.Add(time.Minute)
		r.tick()
	}
	if r.api.held["SPY"].qty != held || len(r.api.sent) != 1 {
		t.Fatal("bought twice")
	}
	if v := r.view(); !v.Halted {
		t.Fatalf("not halted: %+v", v.Problems)
	}
}

func TestNotSavedNotSent(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.store.fail = true
	r.tick()
	r.sent(0)
}

func TestLimitAndCash(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.limit = 15_000
	r.save(spy)
	r.tick()
	r.at("2027-02-04 11:00")
	r.at("2027-02-04 11:01")
	r.sent(1)
	if v := r.view(); !strings.Contains(v.Plans[0].Waiting, "limit of $150.00") {
		t.Fatal(v.Plans[0].Waiting)
	}
	n := 0
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.alerts {
		if strings.Contains(a, "waiting") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("alerts: %v", r.alerts)
	}

	r = newRig(t, ModePaper, nil)
	r.api.cash = 60
	r.save(spy)
	r.tick()
	r.sent(0)
	if v := r.view(); !strings.Contains(v.Plans[0].Waiting, "$60.00") {
		t.Fatal(v.Plans[0].Waiting)
	}
	r.api.cash = 200
	r.at("2027-01-06 11:00") // the money arrived
	r.sent(1)
}

func TestMixGoesToWhatIsBehind(t *testing.T) {
	targets := []invest.Target{{Symbol: "SPY", WeightBps: 6000}, {Symbol: "VXUS", WeightBps: 3000}, {Symbol: "BND", WeightBps: 1000}}
	got := allocate(10_000, targets, nil)
	if len(got) != 3 || got[0].Amount != 6000 || got[1].Amount != 3000 || got[2].Amount != 1000 {
		t.Fatalf("%+v", got)
	}
	got = allocate(10_000, targets, []*Holding{{Symbol: "SPY", Value: 90_000}, {Symbol: "VXUS", Value: 10_000}, {Symbol: "BND", Value: 10_000}})
	if len(got) != 2 || got[0].Symbol != "VXUS" || got[0].Amount+got[1].Amount != 10_000 {
		t.Fatalf("%+v", got)
	}
	r := newRig(t, ModePaper, nil)
	p := spy
	p.Targets = targets
	r.api.cash = 100 // exactly the month's money for three orders
	r.api.fill = false
	r.save(p)
	r.tick()
	r.sent(3)
	for _, o := range r.api.orders {
		r.api.execute(o, 1)
	}
	r.tick()
	if v := r.view(); !v.Purchases[0].Done || v.Halted || len(v.Holdings) != 3 {
		t.Fatalf("%+v", v)
	}
}

func TestPartialFillContinuesNextDay(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.fill = false
	r.save(spy)
	r.tick()
	r.sent(1)
	o := r.api.orders[r.id("SPY", 1)]
	r.api.execute(o, 0.5)
	r.tick()
	r.sent(1)
	o.Status = "expired"
	r.api.fill = true
	r.at("2027-01-04 17:30")
	r.at("2027-01-05 11:00")
	r.sent(2)
	r.tick()
	if v := r.view(); !v.Purchases[0].Done || v.Totals.Cost > 10_000 || v.Totals.Cost < 9_900 || v.Halted {
		t.Fatalf("%+v %+v", v.Purchases[0], v.Totals)
	}
}

func TestForeignPositionHalts(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.api.held["TSLA"] = &pos{1, 50}
	r.api.ask["TSLA"] = 50
	r.tick()
	r.tick()
	r.sent(0)
	if v := r.view(); !v.Halted || v.Blocked == "" {
		t.Fatalf("%+v", v)
	}
	delete(r.api.held, "TSLA") // does not clear itself
	r.tick()
	r.sent(0)
	if err := r.s.Accept(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.sent(1)
}

func TestSameAccountAsStrategyIsRefused(t *testing.T) {
	for _, other := range []func(context.Context) (string, error){
		func(context.Context) (string, error) { return "acct-1", nil },
		func(context.Context) (string, error) { return "", errors.New("down") },
	} {
		r := newRig(t, ModePaper, func(o *Options) { o.OtherAccount = other })
		r.save(spy)
		r.tick()
		r.sent(0)
		if v := r.view(); v.Connected || v.Error == "" {
			t.Fatalf("%+v", v)
		}
		if err := r.s.BuyNow(context.Background(), r.plan()); err == nil {
			t.Fatal("bought")
		}
	}
}

func TestKillSwitchBlocksAndCancels(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.fill = false
	r.save(spy)
	r.tick()
	r.sent(1)
	r.kill = "pressed"
	r.tick()
	if o := r.api.orders[r.id("SPY", 1)]; o.Status != "canceled" {
		t.Fatal(o.Status)
	}
	r.at("2027-01-05 11:00")
	r.sent(1)
	r.kill = ""
	r.api.fill = true
	r.tick()
	r.sent(2)
	// One that cannot be read blocks too.
	r = newRig(t, ModePaper, func(o *Options) { o.Kill = func(context.Context) (string, error) { return "", errors.New("db") } })
	r.save(spy)
	r.tick()
	r.sent(0)
}

func TestSellPausesThePlan(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.tick()
	r.api.ask["SPY"] = 550
	r.tick()
	if v := r.view(); v.Totals.Return < .09 || v.Totals.BenchRet < .09 {
		t.Fatalf("%+v", v.Totals)
	}
	if err := r.s.Sell(ctx, 1, "spy"); err != nil {
		t.Fatal(err)
	}
	r.tick()
	v := r.view()
	if s := r.api.sent[1]; s.Side != "sell" || s.Type != "market" || len(v.Holdings) != 0 || v.Halted || v.Plans[0].On || v.Totals.Realized < 900 {
		t.Fatalf("%+v %+v", s, v)
	}
	r.at("2027-02-04 11:00")
	r.sent(2)
	r.now = et("2027-02-06 11:00")
	if err := r.s.Sell(ctx, 1, "SPY"); err == nil {
		t.Fatal("sold on a Saturday")
	}
}

func liveRig(t *testing.T, dry bool) *rig {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.tick() // the month on paper that arming needs
	r.api.orders, r.api.held, r.api.cash, r.api.id, r.api.sent = map[string]*alpacapaper.Order{}, map[string]*pos{}, 1000, "live-1", nil
	r.o.Mode, r.o.DryRun = ModeLive, dry
	r.start()
	return r
}

func TestLiveNeedsArming(t *testing.T) {
	ctx := context.Background()
	r := liveRig(t, false)
	r.tick()
	r.sent(0)
	if v := r.view(); !v.CanArm || v.Phrase != "ARM MONTHLY INVESTING WITH $100.00 A MONTH UP TO $1000.00" || len(v.Holdings) != 0 {
		t.Fatalf("%+v", v)
	}
	if r.s.BuyNow(ctx, r.plan()) == nil || r.s.Arm(ctx, "yes", []Plan{r.plan()}) == nil {
		t.Fatal("not refused")
	}
	if err := r.s.Arm(ctx, "ARM MONTHLY INVESTING WITH $100.00 A MONTH UP TO $1000.00", []Plan{r.plan()}); err != nil {
		t.Fatal(err)
	}
	if v := r.view(); v.Lock.Nonce != "" || !v.Lock.Armed {
		t.Fatalf("%+v", v.Lock)
	}
	r.tick()
	r.sent(1)

	// Less stays armed, more or another mix does not.
	p := spy
	p.Amount = 5_000
	r.save(p)
	if !r.view().Lock.Armed {
		t.Fatal("lowering disarmed")
	}
	r.limit = 200_000
	r.save(p)
	if r.view().Lock.Armed {
		t.Fatal("raising the limit stays armed")
	}
	r.at("2027-02-04 11:00")
	r.sent(1)
	// Selling still works.
	if err := r.s.Sell(ctx, 1, "SPY"); err != nil {
		t.Fatal(err)
	}
	r.sent(2)
}

func TestArmingSurvivesRestartButNotACopy(t *testing.T) {
	r := liveRig(t, false)
	if err := r.arm(); err != nil {
		t.Fatal(err)
	}
	r.start()
	if !r.view().Lock.Armed {
		t.Fatal("restart disarmed")
	}
	if err := os.Remove(r.o.MarkerPath); err != nil {
		t.Fatal(err)
	}
	r.start()
	if r.view().Lock.Armed {
		t.Fatal("a copied database is armed")
	}
	r.tick()
	r.sent(0)
}

func TestDisarmBetweenSavingAndSending(t *testing.T) {
	r := liveRig(t, false)
	if err := r.arm(); err != nil {
		t.Fatal(err)
	}
	quotes := r.s.o.Quotes
	r.s.o.Quotes = func(ctx context.Context, syms []string) (map[string]market.QuoteResult, error) {
		r.s.mu.Lock()
		_ = r.s.disarm(ctx, "test", "api")
		r.s.mu.Unlock()
		return quotes(ctx, syms)
	}
	r.tick()
	r.sent(0)
	if v := r.view(); len(v.Orders) != 0 {
		t.Fatalf("%+v", v.Orders)
	}
}

func TestArmingRequirements(t *testing.T) {
	for name, edit := range map[string]func(r *rig){
		"paper first":     func(r *rig) { delete(r.store.kv, keyBook+ModePaper) },
		"past prices":     func(r *rig) { r.s.tests = nil },
		"safeguards":      func(r *rig) { r.s.o.Shared = nil },
		"holds exactly":   func(r *rig) { r.api.held["X"] = &pos{1, 1} },
		"switched on":     func(r *rig) { r.s.plans.List[0].On = false },
		"does not allow":  func(r *rig) { r.api.id = "" },
		"AUTOINVEST_DRY_": func(r *rig) { r.s.o.DryRun = true },
	} {
		r := liveRig(t, false)
		edit(r)
		if err := r.arm(); err == nil {
			t.Errorf("%s: armed", name)
		}
	}
}

func TestDryRunSendsNothing(t *testing.T) {
	r := liveRig(t, true)
	r.at("2027-01-04 12:00")
	r.at("2027-01-04 12:01")
	r.at("2027-01-05 12:01")
	r.sent(0)
	v := r.view()
	if len(v.DryRuns) != 1 || len(v.Purchases) != 0 || v.CanArm {
		t.Fatalf("%+v", v)
	}
}

func TestDailyPoint(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.tick()
	r.api.ask["SPY"] = 510
	r.at("2027-01-04 17:05")
	r.at("2027-01-04 17:06")
	live, pts, ok := r.s.Running()
	if live || !ok || len(pts) != 1 || pts[0].Date != "2027-01-04" || pts[0].Value <= pts[0].Cost || pts[0].Benchmark-pts[0].Value > 2 || pts[0].Value-pts[0].Benchmark > 2 {
		t.Fatalf("%+v", pts)
	}
}

func TestPlanValidation(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	for _, edit := range []func(p *Plan){
		func(p *Plan) { p.Targets = nil },
		func(p *Plan) { p.Targets = []invest.Target{{Symbol: "SPY", WeightBps: 5000}} },
		func(p *Plan) { p.Targets = []invest.Target{{Symbol: "spy!", WeightBps: 10_000}} },
		func(p *Plan) { p.Amount = 50 },
		func(p *Plan) { p.Amount = 100_001 },
		func(p *Plan) { p.Name = " " },
		func(p *Plan) { p.ID = 7 },
		func(p *Plan) { p.Day = 29 },
	} {
		p := spy
		edit(&p)
		var in InputError
		if err := r.s.SavePlan(context.Background(), p, r.limit); !errors.As(err, &in) {
			t.Errorf("%+v: %v", p, err)
		}
	}
	if err := r.s.SavePlan(context.Background(), spy, maxLimit+1); err == nil {
		t.Error("no highest limit")
	}
}

// The review of 2026-12-23: before the plan's day, Buy now booked the month
// before, and the scheduled purchase still followed.
func TestBuyNowReplacesTheScheduledPurchase(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, ModePaper, nil)
	p := spy
	p.Day = 15
	r.save(p)
	if err := r.s.BuyNow(ctx, r.plan()); err != nil {
		t.Fatal(err)
	}
	r.sent(1)
	if id := r.api.sent[0].ClientOrderID; id != r.id("SPY", 1) {
		t.Fatal(id)
	}
	if d := r.view().Plans[0].NextDate; d != "2027-02-15" {
		t.Fatal(d)
	}
	for d := et("2027-01-05 11:00"); d.Before(et("2027-02-01 00:00")); d = d.AddDate(0, 0, 1) {
		r.now = d
		r.tick()
		if err := r.s.BuyNow(ctx, r.plan()); err == nil {
			t.Fatalf("bought again on %s", d)
		}
	}
	r.sent(1)
	r.at("2027-02-15 11:00")
	r.sent(2)
}

func TestMovingTheDayDoesNotBuyAMonthTwice(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.tick()
	r.sent(1)
	for _, day := range []int{20, 5, 28} {
		p := spy
		p.Day = day
		r.save(p)
		if err := r.s.BuyNow(context.Background(), r.plan()); err == nil {
			t.Fatalf("day %d: bought again", day)
		}
		for d := r.now; d.Before(et("2027-02-01 00:00")); d = d.AddDate(0, 0, 1) {
			r.now = d
			r.tick()
		}
		r.sent(1)
		r.now = et("2027-01-04 12:00")
	}
}

// Whatever the day is and whenever Buy now is pressed, a calendar month never
// has two purchases, and no month is left out.
func TestOnePurchasePerCalendarMonth(t *testing.T) {
	for _, day := range []int{1, 2, 15, 27, 28} {
		for _, press := range []int{0, 1, 3, 9} { // Buy now every so many days
			r := newRig(t, ModePaper, nil)
			r.api.cash = 5000
			r.now = et("2026-12-31 11:00")
			p := spy
			p.Day = day
			r.save(p)
			for i := 0; r.now.Before(et("2027-07-01 00:00")); i++ {
				r.tick()
				if press > 0 && i%press == 0 {
					_ = r.s.BuyNow(context.Background(), r.plan())
				}
				r.now = r.now.AddDate(0, 0, 1)
			}
			months := map[string]int{}
			for _, q := range r.s.book.Purchases {
				if m := periodOf(q.Started); m != q.Period {
					t.Errorf("day %d: %s was bought in %s", day, q.Period, m)
				}
				months[q.Period]++
			}
			for m := 1; m <= 6; m++ {
				if n := months[fmt.Sprintf("2027-%02d", m)]; n != 1 {
					t.Errorf("day %d, press %d: %d purchases in month %d", day, press, n, m)
				}
			}
			if n := len(r.api.sent); n != len(r.s.book.Purchases) {
				t.Errorf("day %d, press %d: %d orders", day, press, n)
			}
		}
	}
}

func TestMonthEndUsesTheLastTradingDay(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.now = et("2027-02-10 11:00")
	p := spy
	p.Day = 28 // February 28, 2027 is a Sunday and the last day
	r.save(p)
	r.tick()
	if d := r.view().Plans[0].NextDate; d != "2027-02-26" {
		t.Fatal(d)
	}
	r.at("2027-02-26 11:00")
	r.sent(1)
	r.at("2027-03-01 11:00")
	r.sent(1)
	if d := r.view().Plans[0].NextDate; d != "2027-03-29" {
		t.Fatal(d)
	}
}

func TestStoppedOrderCanStillFill(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.fill = false
	r.save(spy)
	r.tick()
	o := r.api.orders[r.id("SPY", 1)]
	o.Status = "stopped" // a fill is promised, still to come
	r.tick()
	r.tick()
	r.api.execute(o, 1)
	r.tick()
	r.tick()
	r.sent(1)
	if v := r.view(); v.Halted || v.Totals.Cost == 0 || !v.Purchases[0].Done {
		t.Fatalf("%+v", v)
	}
}

// Saving a smaller amount while a purchase is being sent stops the rest of it.
func TestLoweringTheAmountStopsTheRunningPurchase(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, ModePaper, nil)
	p := spy
	p.Targets = []invest.Target{{Symbol: "SPY", WeightBps: 5000}, {Symbol: "BND", WeightBps: 5000}}
	r.save(p)
	saved := make(chan error, 1)
	r.api.onPlace = func(alpacapaper.OrderRequest) error {
		r.api.onPlace = nil
		low := r.plan()
		low.Amount = 5_000
		go func() { saved <- r.s.SavePlan(ctx, low, r.limit) }() // waits for this tick to end
		for {
			if cur := r.plan(); cur.Amount == 5_000 {
				return nil
			}
			time.Sleep(time.Millisecond)
		}
	}
	r.tick()
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.sent(1)
	if q := r.view().Purchases[0]; !q.Done || q.Note == "" {
		t.Fatalf("%+v", q)
	}
}

// An order that stays open lets off its own symbol only.
func TestOpenOrderDoesNotHideOtherDifferences(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.fill = false
	r.save(spy)
	r.tick()
	r.api.orders[r.id("SPY", 1)].Status = "suspended"
	r.api.held["SPY"] = &pos{0.1, 50} // filled, and the order does not say so yet
	r.tick()
	r.tick()
	if v := r.view(); v.Halted || len(v.Problems) > 0 {
		t.Fatalf("%v", v.Problems)
	}
	r.api.held["VXUS"] = &pos{5, 250}
	r.tick()
	r.tick()
	if v := r.view(); !v.Halted || len(v.Problems) != 1 || !strings.Contains(v.Problems[0], "VXUS") {
		t.Fatalf("%v %v", v.Halted, v.Problems)
	}
	r.at("2027-02-04 11:00")
	r.sent(1)
}

// Reported on 2026-12-23: the page showed the S&P 500, unsaved, and Buy now
// bought the older plan that was saved.
func TestBuyNowBuysOnlyWhatWasShown(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, ModePaper, nil)
	mixed := spy
	mixed.Day = 15
	mixed.Targets = []invest.Target{{Symbol: "SPY", WeightBps: 6000}, {Symbol: "VXUS", WeightBps: 4000}}
	r.save(mixed)
	mixed = r.plan()
	other, more := mixed, mixed
	other.Targets = spy.Targets
	more.Amount++
	for _, seen := range []Plan{{}, other, more} {
		if err := r.s.BuyNow(ctx, seen); err == nil {
			t.Fatalf("bought another plan than %+v", seen)
		}
	}
	r.sent(0)
	r.tick() // reads the account
	v := r.view()
	if len(v.Plans[0].NextParts) != 2 || v.Plans[0].NextParts[0].Amount != 6000 || v.Plans[0].NextParts[1].Amount != 4000 || v.Plans[0].MonthBought {
		t.Fatalf("%+v", v.Plans[0].NextParts)
	}
	if err := r.s.BuyNow(ctx, mixed); err != nil {
		t.Fatal(err)
	}
	r.sent(2)
	if v := r.view(); !v.Plans[0].MonthBought || v.Purchases[0].Parts[1].Spent == 0 || v.Purchases[0].Parts[0].Spent+v.Purchases[0].Parts[1].Spent != v.Purchases[0].Spent {
		t.Fatalf("%+v", v.Purchases[0])
	}
}

func TestArmingChecksTheMixThatWasShown(t *testing.T) {
	r := liveRig(t, false)
	seen := r.plan()
	seen.Targets = []invest.Target{{Symbol: "VTI", WeightBps: 10_000}}
	if err := r.s.Arm(context.Background(), r.phrase(), []Plan{seen}); err == nil || r.view().Lock.Armed {
		t.Fatal("armed a mix that was not shown")
	}
}

// On 2026-12-23 the first order had filled at Alpaca while the book still had
// it open. It counted twice, and the third fund was not bought.
func TestFillBetweenOrdersIsNotCountedTwice(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.fill = false
	r.api.cash = 5000
	p := spy
	p.Targets = []invest.Target{{Symbol: "SPY", WeightBps: 6000}, {Symbol: "VXUS", WeightBps: 3000}, {Symbol: "BND", WeightBps: 1000}}
	p.Amount, p.Day = 100_000, 15 // the limit leaves no room at all
	r.save(p)
	quotes, first := r.s.o.Quotes, true
	r.s.o.Quotes = func(ctx context.Context, syms []string) (map[string]market.QuoteResult, error) {
		if syms[0] == "BND" && first { // SPY fills just before BND is checked
			first = false
			r.api.execute(r.api.orders[r.id("SPY", 1)], 1)
		}
		return quotes(ctx, syms)
	}
	if err := r.s.BuyNow(context.Background(), r.plan()); err != nil {
		t.Fatal(err)
	}
	r.sent(3)
	if v := r.view(); v.Plans[0].Waiting != "" || v.Purchases[0].Parts[2].Note != "" {
		t.Fatalf("%q %+v", v.Plans[0].Waiting, v.Purchases[0])
	}
}

// Alpaca's positions can be behind a fill. The limit must hold anyway.
func TestLimitHoldsWhenPositionsLag(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, ModePaper, nil)
	r.api.cash = 5000
	r.save(spy)
	r.tick()
	r.sent(1)
	lag := r.api.held["SPY"]
	delete(r.api.held, "SPY")
	bought := r.view().Totals.Cost
	if err := r.s.room(ctx, r.limit-bought+1); err == nil {
		t.Fatal("passed the limit while the position was missing")
	}
	r.api.held["SPY"] = lag
	if err := r.s.room(ctx, r.limit-bought+1); err == nil {
		t.Fatal("passed the limit")
	}
	if err := r.s.room(ctx, r.limit-bought); err != nil {
		t.Fatal(err)
	}
}

func TestSkippedFundSaysWhy(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	p := spy
	p.Targets = []invest.Target{{Symbol: "SPY", WeightBps: 5000}, {Symbol: "BND", WeightBps: 5000}}
	p.Day = 15
	r.save(p)
	quotes := r.s.o.Quotes
	r.s.o.Quotes = func(ctx context.Context, syms []string) (map[string]market.QuoteResult, error) {
		if syms[0] == "BND" {
			return nil, errors.New("down")
		}
		return quotes(ctx, syms)
	}
	if err := r.s.BuyNow(context.Background(), r.plan()); err != nil {
		t.Fatal(err)
	}
	if parts := r.view().Purchases[0].Parts; parts[0].Note != "" || !strings.Contains(parts[1].Note, "BND") {
		t.Fatalf("%+v", parts)
	}
	r.s.o.Quotes = quotes
	r.now = r.now.Add(time.Minute)
	r.tick()
	if parts := r.view().Purchases[0].Parts; parts[1].Note != "" || parts[1].Spent == 0 {
		t.Fatalf("%+v", parts)
	}
}
