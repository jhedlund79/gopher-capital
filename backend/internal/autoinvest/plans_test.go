package autoinvest

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

func mix(name string, weights ...any) Plan {
	p := Plan{Name: name, Amount: 10_000, Day: 4, On: true}
	for i := 0; i < len(weights); i += 2 {
		p.Targets = append(p.Targets, invest.Target{Symbol: weights[i].(string), WeightBps: weights[i+1].(int)})
	}
	return p
}

func (r *rig) held(plan int, sym string) *Holding {
	r.t.Helper()
	i := slices.IndexFunc(r.view().Holdings, func(h *Holding) bool { return h.Plan == plan && h.Symbol == sym })
	if i < 0 {
		r.t.Fatalf("plan %d holds no %s: %+v", plan, sym, r.view().Holdings)
	}
	return r.view().Holdings[i]
}

func TestPlansBuySideBySide(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	b := r.add(mix("Both", "SPY", 5000, "BND", 5000))
	c := mix("Later", "SPY", 10_000)
	c.Day = 15
	c = r.add(c)
	r.tick()
	r.tick()
	r.sent(3) // SPY for the first, SPY and BND for the second
	ids := map[string]bool{}
	for _, o := range r.api.sent {
		ids[o.ClientOrderID] = true
	}
	if len(ids) != 3 {
		t.Fatalf("ids: %v", ids)
	}
	v := r.view()
	if v.Halted || len(v.Problems) > 0 || !v.Plans[0].MonthBought || !v.Plans[1].MonthBought || v.Plans[2].MonthBought {
		t.Fatalf("%+v", v)
	}
	// Each keeps its own mix: the second plan does not count the first's SPY.
	if h := r.held(b.ID, "SPY"); h.Cost < 4_900 || h.Cost > 5_000 {
		t.Fatalf("%+v", h)
	}
	if v.Plans[0].Cost+v.Plans[1].Cost != v.Totals.Cost {
		t.Fatalf("%+v", v.Totals)
	}
	r.start()
	r.tick()
	r.sent(3)
	if err := r.s.BuyNow(context.Background(), b); err == nil {
		t.Fatal("bought a month twice")
	}
	if err := r.s.BuyNow(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	r.sent(4)
	r.at("2027-01-15 11:00")
	r.sent(4)
	r.at("2027-02-04 11:00")
	r.sent(7)
	if v := r.view(); v.Halted {
		t.Fatalf("%v", v.Problems)
	}
}

func TestOneLimitForAllPlans(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.limit = 25_000
	r.save(spy)
	r.add(mix("Bonds", "BND", 10_000))
	third := mix("Foreign", "VXUS", 10_000)
	if err := r.s.SavePlan(context.Background(), third, r.limit); err == nil {
		t.Fatal("three plans buy for more a month than the limit")
	}
	r.tick()
	r.sent(2)
	r.at("2027-02-04 11:00") // $200 is invested, $300 would be too much
	r.sent(2)
	v := r.view()
	for _, p := range v.Plans {
		if !strings.Contains(p.Waiting, "total limit of $250.00") {
			t.Fatalf("%+v", p)
		}
	}
	r.at("2027-02-04 11:01")
	n := 0
	r.mu.Lock()
	for _, a := range r.alerts {
		if strings.Contains(a, "waiting") {
			n++
		}
	}
	r.mu.Unlock()
	if n != 2 { // once per plan
		t.Fatalf("alerts: %v", r.alerts)
	}
	r.limit = 35_000 // room for one of them
	r.save(spy)
	r.tick()
	r.tick()
	r.sent(3)
	if v := r.view(); v.Totals.Cost > r.limit {
		t.Fatalf("%+v", v.Totals)
	}
}

// Whatever happens in which order, all plans together never pass the limit.
func TestTheLimitHoldsWithOrdersOpen(t *testing.T) {
	for _, fill := range []bool{true, false} {
		r := newRig(t, ModePaper, nil)
		r.api.fill, r.limit, r.api.cash = fill, 45_000, 5_000
		r.save(mix("A", "SPY", 6000, "BND", 4000))
		r.add(mix("B", "SPY", 5000, "VXUS", 5000))
		r.add(mix("C", "BND", 10_000))
		for _, day := range []string{"2027-01-04", "2027-02-04", "2027-02-05", "2027-03-04", "2027-03-05"} {
			r.at(day + " 11:00")
			for _, o := range r.api.orders {
				if !fill && o.Status == "new" {
					r.api.execute(o, 1)
				}
			}
			r.at(day + " 11:05")
			var cost float64
			for _, h := range r.api.held {
				cost += h.cost
			}
			if v := r.view(); money.Nearest(cost) > r.limit || v.Halted {
				t.Fatalf("%s: %.2f invested, %v", day, cost, v.Problems)
			}
		}
		if n := len(r.view().Purchases); n != 4 {
			t.Fatalf("%d purchases", n)
		}
	}
}

func TestCashIsNotPromisedTwice(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.cash, r.api.fill = 150, false
	r.save(spy)
	r.add(mix("Bonds", "BND", 10_000))
	r.tick()
	r.sent(1)
	if w := r.view().Plans[1].Waiting; !strings.Contains(w, "Move money") {
		t.Fatal(w)
	}
}

// The cents a limit order leaves are not a reason to hold the next plan up.
func TestCashAndLimitThatJustFit(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.cash, r.limit = 200, 20_000
	r.save(spy)
	r.add(mix("Second", "SPY", 5000, "BND", 5000))
	r.tick()
	r.sent(3)
	if len(r.alerts) != 2 { // the two purchases
		t.Fatalf("%v", r.alerts)
	}
}

func TestChangingOnePlanLeavesTheOther(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.fill = false
	r.save(spy)
	b := r.add(mix("Bonds", "BND", 10_000))
	r.tick()
	r.sent(2)
	b.Amount = 5_000
	r.put(b)
	if a, b := r.api.orders[r.id("SPY", 1)].Status, r.api.sent[1].ClientOrderID; a != "new" || r.api.orders[b].Status != "canceled" {
		t.Fatalf("%s %+v", a, r.api.orders[b])
	}
	r.limit = 50_000 // a lower limit stops all
	r.save(spy)
	if s := r.api.orders[r.id("SPY", 1)].Status; s != "canceled" {
		t.Fatal(s)
	}
}

func TestSellTakesOnlyThePlansOwn(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	b := r.add(mix("Both", "SPY", 5000, "BND", 5000))
	r.tick()
	mine, theirs := r.held(1, "SPY").Qty, r.held(b.ID, "SPY").Qty
	if err := r.s.Sell(ctx, 1, "SPY"); err != nil {
		t.Fatal(err)
	}
	if q := r.api.sent[3].Qty; q != mine.String() {
		t.Fatalf("sold %s, holds %s", q, mine)
	}
	r.tick()
	v := r.view()
	if v.Halted || len(v.Problems) > 0 || v.Plans[0].On || !v.Plans[1].On || r.held(b.ID, "SPY").Qty != theirs {
		t.Fatalf("%+v", v)
	}
	if err := r.s.Sell(ctx, 1, "SPY"); err == nil {
		t.Fatal("sold what another plan holds")
	}
	// The other one still buys next month.
	r.at("2027-02-04 11:00")
	if n := len(r.api.sent); n < 5 || r.api.sent[n-1].Side != "buy" {
		t.Fatalf("%+v", r.api.sent)
	}
}

func TestNoSaleWhileAnotherPlanBuysTheSame(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.tick()
	r.api.fill = false
	r.add(mix("Second", "SPY", 10_000))
	r.tick()
	r.sent(2)
	if err := r.s.Sell(context.Background(), 1, "SPY"); err == nil || !strings.Contains(err.Error(), "another plan") {
		t.Fatal(err)
	}
	r.sent(2)
	if !r.plan().On {
		t.Fatal("paused although nothing was sold")
	}
}

func TestRemovingAPlan(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	b := mix("Bonds", "BND", 10_000)
	b.Day = 15
	b = r.add(b)
	r.tick()
	if err := r.s.RemovePlan(ctx, 1); err == nil {
		t.Fatal("removed a plan that holds something")
	}
	if err := r.s.RemovePlan(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.s.BuyNow(ctx, b); err == nil {
		t.Fatal("bought a removed plan")
	}
	if err := r.s.SavePlan(ctx, b, r.limit); err == nil {
		t.Fatal("saved a removed plan")
	}
	if c := r.add(mix("Foreign", "VXUS", 10_000)); c.ID == b.ID {
		t.Fatal("a number was used again")
	}
	if err := r.s.SavePlan(ctx, mix("s&p 500", "BND", 10_000), r.limit); err == nil {
		t.Fatal("two plans with one name")
	}
}

// oldVersion is what the version before D-082 leaves in the settings.
func oldVersion(r *rig) {
	plan := map[string]any{"holdings": spy.Targets, "amount_cents": 10_000, "limit_cents": 90_000, "day": 4, "on": true}
	lock := map[string]any{"armed": true, "amount_cents": 10_000, "limit_cents": 90_000, "mix": spy.mix(), "nonce": "x"}
	book := map[string]any{"account_id": "acct-1", "from": "2026-12-01", "warned": "x", "dry_period": "2026-12",
		"holdings":  []any{map[string]any{"symbol": "SPY", "qty": 0.2, "cost_cents": 9_900, "value_cents": 10_000}},
		"purchases": []any{map[string]any{"period": "2026-12", "amount_cents": 10_000, "spent_cents": 9_900, "done": true}},
		"orders":    []any{map[string]any{"client_id": "gc-monthly-2026-12-SPY-1", "period": "2026-12", "symbol": "SPY", "side": "buy", "filled_qty": 0.2, "filled_cents": 9_900, "status": "filled"}}}
	for key, v := range map[string]any{keyOldPlan: plan, keyLock: lock, keyBook + ModePaper: book, keyBook + ModeLive: book} {
		raw, _ := json.Marshal(v)
		r.store.kv[key] = string(raw)
	}
}

func TestThePlanOfTheOldVersionCarriesOver(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.api.held["SPY"] = &pos{0.2, 99}
	oldVersion(r)
	r.now = et("2026-12-31 11:00")
	r.start()
	r.tick()
	v := r.view()
	if len(v.Plans) != 1 || v.Plans[0].Name != "S&P 500" || v.Plans[0].ID != 1 || !v.Plans[0].On || v.Plans[0].Day != 4 || v.Limit != 90_000 ||
		v.Plans[0].Cost != 9_900 || !v.Plans[0].MonthBought || v.Halted || len(v.Problems) > 0 || v.Lock.Armed {
		t.Fatalf("%+v", v)
	}
	r.sent(0)
	r.start() // the book keeps its number
	r.at("2027-01-04 11:00")
	r.at("2027-01-04 11:01")
	r.sent(1)
	if v := r.view(); v.Halted || v.Plans[0].Cost < 19_000 {
		t.Fatalf("%+v", v)
	}
	if r.store.kv[keyOldPlan] != "null" { // an older version must not go on buying
		t.Fatal(r.store.kv[keyOldPlan])
	}
}

// Jason's paper account on 2026-12-23: SPY was bought, then another mix saved.
func jasons(t *testing.T) *rig {
	t.Helper()
	r := newRig(t, ModePaper, nil)
	r.api.ask["VTI"] = 300
	r.api.cash = 5000
	r.api.held["SPY"] = &pos{1.363159, 997.98}
	r.store.kv[keyOldPlan] = `{"holdings":[{"symbol":"VTI","weight_bps":6000},{"symbol":"VXUS","weight_bps":3000},{"symbol":"BND","weight_bps":1000}],"amount_cents":100000,"limit_cents":100000,"day":1,"on":true}`
	r.store.kv[keyBook+ModePaper] = `{"account_id":"acct-1","from":"2026-12-23","holdings":[{"symbol":"SPY","qty":1.363159,"cost_cents":99798,"value_cents":99798}],
		"purchases":[{"period":"2026-12","amount_cents":100000,"parts":[{"symbol":"SPY","amount_cents":100000,"spent_cents":99798}],"done":true,"spent_cents":99798}],
		"orders":[{"client_id":"gc-monthly-2026-12-SPY-1","period":"2026-12","symbol":"SPY","side":"buy","qty":"1.363159","amount_cents":99999,"filled_qty":1.363159,"filled_cents":99798,"status":"filled"}]}`
	r.now = et("2026-12-23 14:00")
	r.start()
	return r
}

func TestHoldingsOfAnEarlierPlanGetTheirOwn(t *testing.T) {
	ctx := context.Background()
	r := jasons(t)
	check := func() {
		t.Helper()
		v := r.view()
		if len(v.Plans) != 2 || v.Halted || len(v.Problems) > 0 {
			t.Fatalf("%+v", v)
		}
		a, b := v.Plans[0], v.Plans[1]
		if a.Name != "Whole market" || !a.On || a.Cost != 0 || a.MonthBought || b.Name != "S&P 500" || b.On || b.Cost != 99_798 || !b.MonthBought || b.Amount != 100_000 {
			t.Fatalf("%+v\n%+v", a, b)
		}
		if p := v.Purchases[0]; p.Plan != b.ID || p.Spent != 99_798 || p.Name != "S&P 500" {
			t.Fatalf("%+v", p)
		}
	}
	check()
	r.start() // both were saved together
	r.tick()
	r.tick()
	check()
	if err := r.s.BuyNow(ctx, r.plan()); err == nil || !strings.Contains(err.Error(), "total limit") {
		t.Fatal(err)
	}
	r.sent(0)
	r.limit = 300_000 // both side by side
	p, _ := r.s.currentPlans().get(2)
	p.On = true
	r.put(p)
	if err := r.s.BuyNow(ctx, r.plan()); err != nil {
		t.Fatal(err)
	}
	r.sent(3)
	r.tick()
	r.sent(3) // SPY was bought this month already
	if v := r.view(); v.Halted || v.Plans[0].Cost < 99_000 {
		t.Fatalf("%+v", v)
	}
}

func TestALockOfTheOldVersionCoversNothing(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	oldVersion(r)
	if err := writeMarker(r, "x"); err != nil {
		t.Fatal(err)
	}
	r.o.Mode = ModeLive
	r.start()
	if r.view().Lock.Armed {
		t.Fatal("still armed")
	}
}

// On 2026-12-23 the paper book was started over by hand. Alpaca still knew
// the ids of the orders before, and would have answered with those.
func TestAStartedOverBookNeverMeetsOldIDs(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.tick()
	if err := r.s.Sell(context.Background(), 1, "SPY"); err != nil {
		t.Fatal(err)
	}
	delete(r.store.kv, keyBook+ModePaper)
	r.start()
	p := r.plan()
	p.On = true
	r.put(p)
	r.tick()
	r.sent(3)
	if a, b := r.api.sent[0].ClientOrderID, r.api.sent[2].ClientOrderID; a == b {
		t.Fatal(a)
	}
	r.tick()
	if v := r.view(); v.Halted || len(v.Problems) > 0 || v.Totals.Cost < 9_900 {
		t.Fatalf("%+v", v)
	}
}

func TestOldCopyWithTwoPlansDoesNotBuyAgain(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.add(mix("Second", "SPY", 10_000))
	old := maps.Clone(r.store.kv)
	r.tick()
	r.sent(2)
	held := r.api.held["SPY"].qty
	r.store.kv = old
	r.start()
	for range 5 {
		r.now = r.now.Add(time.Minute)
		r.tick()
	}
	if r.api.held["SPY"].qty != held || !r.view().Halted {
		t.Fatal("bought twice")
	}
}

func TestLockCoversEveryPlan(t *testing.T) {
	r := liveRig(t, false)
	paused := mix("Bonds", "BND", 10_000)
	paused.On = false
	paused = r.add(paused)
	r.tick()
	if v := r.view(); v.Phrase != "ARM MONTHLY INVESTING WITH $200.00 A MONTH UP TO $1000.00" || !v.CanArm {
		t.Fatalf("%q %+v", v.Phrase, v.Requirements)
	}
	if err := r.s.Arm(context.Background(), r.phrase(), []Plan{r.plan()}); err == nil {
		t.Fatal("armed a plan that was not shown")
	}
	if err := r.arm(); err != nil {
		t.Fatal(err)
	}
	paused.On = true // was in the phrase
	r.put(paused)
	if !r.view().Lock.Armed {
		t.Fatal("disarmed")
	}
	// Money moved from one plan to the other is not what was armed.
	a, b := r.plan(), paused
	a.Amount, b.Amount = 5_000, 15_000
	r.put(a)
	r.put(b)
	if r.view().Lock.Armed {
		t.Fatal("a higher amount stays armed")
	}
	r.put(paused)
	if err := r.arm(); err != nil {
		t.Fatal(err)
	}
	c := mix("Foreign", "VXUS", 10_000)
	c.Amount, c.On = 100, false
	r.add(c)
	if r.view().Lock.Armed {
		t.Fatal("a new plan stays armed")
	}
	r.tick()
	r.sent(0)
}

func TestRemovingTheLastPlanDisarms(t *testing.T) {
	r := liveRig(t, false)
	if err := r.arm(); err != nil {
		t.Fatal(err)
	}
	if err := r.s.RemovePlan(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if r.view().Lock.Armed {
		t.Fatal("armed without a plan")
	}
}

func TestAcceptKeepsThePlansApart(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	half := mix("Half", "SPY", 10_000)
	half.Amount = 5_000
	half = r.add(half)
	r.tick()
	r.sent(2)
	p := r.api.held["SPY"] // a two for one split
	p.qty *= 2
	r.api.ask["SPY"] /= 2
	r.api.held["VXUS"], r.api.held["BND"] = &pos{1, 50}, &pos{1, 70}
	bonds := mix("Bonds", "BND", 10_000)
	bonds.On = false
	bonds = r.add(bonds)
	r.tick()
	r.tick()
	if !r.view().Halted {
		t.Fatal("not halted")
	}
	before := r.held(1, "SPY").Qty
	if err := r.s.Accept(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.tick()
	v := r.view()
	if d := r.held(1, "SPY").Qty - 2*before; d < -2 || d > 2 || v.Halted || len(v.Problems) > 0 {
		t.Fatalf("%d %+v", d, v)
	}
	if a, b := r.held(1, "SPY").Cost, r.held(half.ID, "SPY").Cost; a < 9_800 || b > 5_000 || b < 4_900 {
		t.Fatal(a, b)
	}
	r.held(bonds.ID, "BND")
	r.held(0, "VXUS") // no plan buys it
	if err := r.s.Sell(context.Background(), 0, "VXUS"); err != nil {
		t.Fatal(err)
	}
}

func TestPausingWhileSendingStopsThatPlan(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(mix("Two", "SPY", 5000, "BND", 5000))
	r.add(mix("Other", "VXUS", 10_000))
	quotes := r.s.o.Quotes
	r.s.o.Quotes = func(ctx context.Context, syms []string) (map[string]market.QuoteResult, error) {
		if syms[0] == "BND" {
			if err := r.s.pause(ctx, 1); err != nil {
				t.Error(err)
			}
		}
		return quotes(ctx, syms)
	}
	r.tick()
	var syms []string
	for _, o := range r.api.sent {
		syms = append(syms, o.Symbol)
	}
	if !slices.Equal(syms, []string{"SPY", "VXUS"}) {
		t.Fatal(syms)
	}
}

// back is what the version before D-082 makes of the settings: it saves the
// book without what it does not know.
func (r *rig) back() {
	r.t.Helper()
	var b map[string]any
	if err := json.Unmarshal([]byte(r.store.kv[keyBook+ModePaper]), &b); err != nil {
		r.t.Fatal(err)
	}
	for _, k := range []string{"id", "starts", "dry_periods", "warned_plans"} {
		delete(b, k)
	}
	for _, list := range []string{"holdings", "purchases", "orders"} {
		xs, _ := b[list].([]any)
		for _, x := range xs {
			delete(x.(map[string]any), "plan")
			delete(x.(map[string]any), "plan_name")
		}
	}
	perMonth := map[any]float64{} // it adds up a month's orders for every row
	for _, x := range b["purchases"].([]any) {
		p := x.(map[string]any)
		perMonth[p["period"]] += p["spent_cents"].(float64)
	}
	for _, x := range b["purchases"].([]any) {
		p := x.(map[string]any)
		p["spent_cents"] = perMonth[p["period"]]
	}
	raw, _ := json.Marshal(b)
	r.store.kv[keyBook+ModePaper] = string(raw)
}

func (r *rig) switchOn() {
	r.t.Helper()
	for _, p := range r.s.currentPlans().List {
		if p.On {
			r.t.Fatalf("%s is still on", p.Name)
		}
		p.On = true
		r.put(p)
	}
}

func TestBackToTheOldVersionAndUpAgain(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, ModePaper, nil)
	r.api.cash = 5000
	r.now = et("2027-01-14 11:00")
	r.limit = 300_000
	for _, p := range []Plan{mix("Both", "SPY", 6000, "BND", 4000), mix("Half", "SPY", 5000, "BND", 5000), mix("Foreign", "VXUS", 10_000), mix("Even", "SPY", 10_000), mix("Not yet", "BND", 10_000)} {
		p.Day = 15
		if p.Name == "Half" {
			p.Amount = 50_000
		}
		if p.Name == "Not yet" {
			p.Day = 28
		}
		r.add(p)
	}
	r.at("2027-01-15 11:00")
	r.at("2027-01-15 11:01")
	r.sent(6)
	if err := r.s.Sell(ctx, 4, "SPY"); err != nil {
		t.Fatal(err)
	}
	r.tick()
	before, id := r.view(), r.s.book.ID
	r.back()
	r.start()
	if r.s.book.ID != id {
		t.Fatal("another number")
	}
	r.at("2027-01-15 11:05")
	v := r.view()
	if v.Halted || len(v.Problems) > 0 || len(v.Holdings) != len(before.Holdings) {
		t.Fatalf("%+v", v)
	}
	for i, p := range before.Plans {
		q := v.Plans[i]
		if q.On || q.MonthBought != p.MonthBought || q.Cost-p.Cost > 1 || p.Cost-q.Cost > 1 {
			t.Fatalf("%+v\n%+v", p, q)
		}
	}
	for i, p := range before.Purchases {
		if q := v.Purchases[i]; q.Plan != p.Plan || q.Spent != p.Spent || q.Name != p.Name {
			t.Fatalf("%+v\n%+v", p, q)
		}
	}
	r.switchOn()
	r.at("2027-01-15 11:06")
	for _, p := range r.s.currentPlans().List {
		if p.Name != "Not yet" && r.s.BuyNow(ctx, p) == nil {
			t.Fatalf("%s bought twice", p.Name)
		}
	}
	r.sent(7)
}

// The same with the SPY that was bought before there were several plans.
func TestBackAndUpAgainWithAnOldOrder(t *testing.T) {
	ctx := context.Background()
	r := jasons(t)
	r.limit = 1_000_000
	p, _ := r.s.currentPlans().get(2)
	p.On = true
	r.put(p)
	r.back()
	r.start()
	r.tick()
	v := r.view()
	if len(v.Plans) != 2 || v.Plans[1].Cost != 99_798 || !v.Plans[1].MonthBought || !v.Plans[0].MonthBought || v.Halted {
		t.Fatalf("%+v", v)
	}
	r.switchOn()
	r.tick()
	if p, _ := r.s.currentPlans().get(2); r.s.BuyNow(ctx, p) == nil {
		t.Fatal("bought twice")
	}
	r.sent(0)
}

// What the older version bought in between, for a plan entered there.
func TestPurchaseMadeInTheOldVersionInBetween(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	r.tick()
	r.back()
	var b map[string]any
	_ = json.Unmarshal([]byte(r.store.kv[keyBook+ModePaper]), &b)
	b["purchases"] = append(b["purchases"].([]any), map[string]any{"period": "2027-02", "amount_cents": 7_000, "done": true, "parts": []any{map[string]any{"symbol": "VXUS", "amount_cents": 7_000}}})
	b["orders"] = append(b["orders"].([]any), map[string]any{"client_id": "gc-monthly-2027-02-VXUS-1", "period": "2027-02", "symbol": "VXUS", "side": "buy", "filled_qty": 1.4, "filled_cents": 7_000, "status": "filled"})
	b["holdings"] = append(b["holdings"].([]any), map[string]any{"symbol": "VXUS", "qty": 1.4, "cost_cents": 7_000, "value_cents": 7_000})
	raw, _ := json.Marshal(b)
	r.store.kv[keyBook+ModePaper] = string(raw)
	r.api.held["VXUS"] = &pos{1.4, 70}
	r.now = et("2027-02-10 11:00")
	r.start()
	r.tick()
	r.tick()
	if v := r.view(); v.Halted || len(v.Problems) > 0 || r.held(0, "VXUS").Cost != 7_000 || v.Purchases[1].Plan != 0 || v.Purchases[1].Spent != 7_000 || !v.Plans[0].MonthBought {
		t.Fatalf("%+v", v)
	}
}

// A backup from before a purchase, whichever version made either: the account
// holds more, and taking that over must not buy the month again.
func TestRestoredBackupThenAcceptDoesNotBuyAgain(t *testing.T) {
	ctx := context.Background()
	for _, old := range []bool{false, true} {
		r := newRig(t, ModePaper, nil)
		r.api.cash = 5000
		p := spy
		if old {
			r.store.kv[keyOldPlan] = `{"holdings":[{"symbol":"SPY","weight_bps":10000}],"amount_cents":10000,"limit_cents":100000,"day":4,"on":true}`
			r.store.kv[keyBook+ModePaper] = `{"account_id":"acct-1","from":"2027-01-01","holdings":[],"purchases":[],"orders":[]}`
			r.start()
		} else {
			r.save(p)
		}
		backup := maps.Clone(r.store.kv)
		if old {
			backup[keyOldPlan] = `{"holdings":[{"symbol":"SPY","weight_bps":10000}],"amount_cents":10000,"limit_cents":100000,"day":4,"on":true}`
			backup[keyBook+ModePaper] = `{"account_id":"acct-1","from":"2027-01-01","holdings":[],"purchases":[],"orders":[]}`
			delete(backup, keyPlans)
			// This month was bought by the old version, under its kind of id.
			if _, err := r.api.PlaceOrder(ctx, alpacapaper.OrderRequest{Symbol: "SPY", Side: "buy", Qty: "0.199600", ClientOrderID: "gc-monthly-2027-01-SPY-1"}); err != nil {
				t.Fatal(err)
			}
		} else {
			r.tick()
		}
		r.sent(1)
		r.store.kv = backup
		r.start()
		r.tick()
		r.tick()
		if !r.view().Halted {
			t.Fatal("not halted")
		}
		if err := r.s.Accept(ctx); err != nil {
			t.Fatal(err)
		}
		r.tick()
		if err := r.s.BuyNow(ctx, r.plan()); err == nil {
			t.Fatal("bought again")
		}
		r.at("2027-01-05 11:00")
		r.sent(1)
		if v := r.view(); v.Halted || v.Plans[0].Cost < 9_900 || v.Purchases[0].Note == "" {
			t.Fatalf("%+v", v)
		}
		r.at("2027-02-04 11:00") // the next month goes on
		r.sent(2)
	}
}

func TestAnOldBookAlwaysGetsTheSameNumber(t *testing.T) {
	number := func(b Book) string {
		id, err := b.number()
		if err != nil || len(id) != 8 {
			t.Fatal(id, err)
		}
		return id
	}
	first := &Order{ClientID: "gc-monthly-2026-12-SPY-1", CreatedAt: et("2026-12-23 13:22")}
	a := number(Book{AccountID: "x", Orders: []*Order{first}})
	if a != number(Book{AccountID: "x", Orders: []*Order{first, {ClientID: "gc-monthly-2027-01-SPY-1"}}}) {
		t.Fatal("changes with later orders")
	}
	later := *first
	later.CreatedAt = later.CreatedAt.Add(time.Hour)
	if a == number(Book{AccountID: "x", Orders: []*Order{&later}}) || a == number(Book{AccountID: "x"}) || number(Book{}) == number(Book{}) {
		t.Fatal("the same for another book")
	}
}

// The older version took the account as it was: one holding for both plans.
func TestHoldingsTheOldVersionPutTogether(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	r.save(spy)
	half := mix("Half", "SPY", 10_000)
	half.Amount = 5_000
	half = r.add(half)
	r.tick()
	one, two := *r.held(1, "SPY"), *r.held(half.ID, "SPY")
	r.back()
	var b map[string]any
	_ = json.Unmarshal([]byte(r.store.kv[keyBook+ModePaper]), &b)
	b["holdings"] = []any{map[string]any{"symbol": "SPY", "qty": (one.Qty + two.Qty).Float(), "cost_cents": one.Cost + two.Cost, "value_cents": one.Value + two.Value}}
	raw, _ := json.Marshal(b)
	r.store.kv[keyBook+ModePaper] = string(raw)
	r.start()
	r.tick()
	a, c := *r.held(1, "SPY"), *r.held(half.ID, "SPY")
	if d := a.Qty - one.Qty; d < -1 || d > 1 || a.Qty+c.Qty != one.Qty+two.Qty || a.Cost+c.Cost != one.Cost+two.Cost || r.view().Halted {
		t.Fatalf("%+v %+v", a, c)
	}
}

// The mix was changed after the backup, and the other fund bought.
func TestRestoredBackupWithAnotherMix(t *testing.T) {
	for _, other := range []bool{false, true} { // another plan buys that fund too
		r := newRig(t, ModePaper, nil)
		r.api.cash = 5000
		r.save(spy)
		if other {
			p := mix("Bonds", "BND", 10_000)
			p.Day = 28
			r.add(p)
		}
		backup := maps.Clone(r.store.kv)
		r.save(mix("S&P 500", "BND", 10_000))
		r.tick()
		r.sent(1)
		r.store.kv = backup
		r.start()
		r.tick()
		r.tick()
		if err := r.s.Accept(context.Background()); err != nil {
			t.Fatal(err)
		}
		r.at("2027-01-05 11:00")
		r.at("2027-01-28 11:00")
		if err := r.s.BuyNow(context.Background(), r.plan()); err == nil {
			t.Fatal("bought again")
		}
		r.sent(1)
		r.at("2027-02-04 11:00")
		r.sent(2)
	}
}

// Bought before there were several plans, then the plan got another mix.
func TestBackAndUpAgainAfterAnotherMix(t *testing.T) {
	r := jasons(t)
	r.limit = 1_000_000
	p, _ := r.s.currentPlans().get(2)
	p.Targets = []invest.Target{{Symbol: "BND", WeightBps: 10_000}}
	r.put(p)
	r.back()
	r.start()
	r.switchOn()
	r.tick()
	for _, p := range r.s.currentPlans().List {
		if r.s.BuyNow(context.Background(), p) == nil {
			t.Fatalf("%s bought", p.Name)
		}
	}
	r.sent(0)
}

func TestAClosedMonthStaysClosedAfterGoingBack(t *testing.T) {
	r := newRig(t, ModePaper, nil)
	a, b := spy, mix("Bonds", "BND", 10_000)
	a.Day, b.Day = 28, 28
	r.save(a)
	r.add(b)
	r.api.held["VXUS"] = &pos{1, 50}
	r.tick()
	r.tick()
	if err := r.s.Accept(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.back()
	r.start()
	r.switchOn()
	r.at("2027-01-28 11:00")
	for _, p := range r.s.currentPlans().List {
		if r.s.BuyNow(context.Background(), p) == nil {
			t.Fatalf("%s bought", p.Name)
		}
	}
	r.sent(0)
	if n := len(r.view().Purchases); n != 2 {
		t.Fatalf("%d rows", n)
	}
}
