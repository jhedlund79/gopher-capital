package safeguards

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
	"github.com/jhedlund79/microtrader-ai/backend/internal/simulation"
)

type memStore struct {
	mu sync.Mutex
	kv map[string]string
}

func (s *memStore) Settings(context.Context) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for k, v := range s.kv {
		out[k] = v
	}
	return out, nil
}

func (s *memStore) PutSettings(_ context.Context, kv map[string]string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range kv {
		s.kv[k] = v
	}
	return nil
}

type fakeEngine struct {
	positions []broker.Position
	orders    []broker.Order
	problems  []string
	stops     int
	noSession bool
}

func (e *fakeEngine) Book(context.Context) ([]broker.Position, []broker.Order, error) {
	return e.positions, e.orders, nil
}
func (e *fakeEngine) Reconcile(context.Context) ([]string, error) { return e.problems, nil }
func (e *fakeEngine) EmergencyStop(context.Context, string) error {
	if e.noSession {
		return simulation.ErrNoSession
	}
	e.stops++
	return nil
}
func (e *fakeEngine) StopStrategy(ctx context.Context, reason string) error {
	return e.EmergencyStop(ctx, reason)
}
func (e *fakeEngine) AccountID(context.Context) string { return "acct1" }

type fakeRemote struct {
	acct      alpacapaper.Account
	positions []alpacapaper.Position
	orders    []alpacapaper.Order
	err       error
}

func (r *fakeRemote) Account(context.Context) (alpacapaper.Account, error) { return r.acct, r.err }
func (r *fakeRemote) Positions(context.Context) ([]alpacapaper.Position, error) {
	return r.positions, nil
}
func (r *fakeRemote) OpenOrders(context.Context) ([]alpacapaper.Order, error) { return r.orders, nil }

var now = time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC) // 11:00 New York

type fixture struct {
	m      *Manager
	store  *memStore
	eng    *fakeEngine
	alerts []string
	fills  []broker.Fill
	cash   money.Cents
}

func newFixture(t *testing.T, remote Remote) *fixture {
	t.Helper()
	f := &fixture{store: &memStore{kv: map[string]string{}}, eng: &fakeEngine{}, cash: 100000}
	d := Deps{Store: f.store, Engine: f.eng, Now: func() time.Time { return now },
		Alert: func(_ context.Context, kind, title, _ string) { f.alerts = append(f.alerts, kind+":"+title) },
		LocalAccount: func(context.Context, string) (broker.Account, error) {
			return broker.Account{ID: "acct1", Cash: f.cash}, nil
		},
		Fills: func(context.Context, string) ([]broker.Fill, error) { return f.fills, nil },
	}
	if remote != nil {
		d.Remote = remote
	}
	m, err := New(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	f.m = m
	return f
}

func goodReq() simulation.GuardRequest {
	return simulation.GuardRequest{AccountID: "acct1", Symbol: "AAPL", Qty: money.WholeShares(2), EstPrice: 10006, EstCost: 20012,
		Quote: sim.Price{Bid: 99.98, Ask: 100.00, Time: now.Add(-20 * time.Second), Source: "quote"}, QuoteOK: true, Now: now}
}

func failed(checks []risk.Check) []string {
	var out []string
	for _, c := range checks {
		if c.Blocking && !c.Passed {
			out = append(out, c.Name)
		}
	}
	return out
}

func TestGuardPassesNormalEntry(t *testing.T) {
	f := newFixture(t, nil)
	if bad := failed(f.m.Guard(context.Background(), goodReq())); len(bad) != 0 {
		t.Fatalf("failed: %v", bad)
	}
}

func TestKillSwitchPersistsAndBlocks(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	k, err := f.m.Engage(ctx, "testing", "cli", true)
	if err != nil || !k.Engaged || !k.Flattened || f.eng.stops != 1 {
		t.Fatalf("%+v %v stops=%d", k, err, f.eng.stops)
	}
	// A fresh manager on the same store (a restart) still sees it.
	m2, _ := New(ctx, Deps{Store: f.store, Engine: f.eng, Now: func() time.Time { return now },
		LocalAccount: func(context.Context, string) (broker.Account, error) { return broker.Account{Cash: 100000}, nil }})
	if bad := failed(m2.Guard(ctx, goodReq())); len(bad) != 1 || bad[0] != "kill_switch" {
		t.Fatalf("after restart: %v", bad)
	}
	if _, err := m2.Release(ctx, "dashboard"); err != nil {
		t.Fatal(err)
	}
	if bad := failed(m2.Guard(ctx, goodReq())); len(bad) != 0 {
		t.Fatalf("after release: %v", bad)
	}
	if f.store.kv[KeyKillTested] == "" || len(f.alerts) == 0 || f.alerts[0] != "emergency:Kill switch engaged" {
		t.Fatalf("tested=%q alerts=%v", f.store.kv[KeyKillTested], f.alerts)
	}
	// Engaging without a session still blocks (nothing to flatten).
	f.eng.noSession = true
	if k, err := f.m.Engage(ctx, "x", "api", true); err != nil || k.Flattened {
		t.Fatalf("%+v %v", k, err)
	}
}

func TestOrderChecks(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	cases := map[string]func(r *simulation.GuardRequest){
		"max_order_notional": func(r *simulation.GuardRequest) { r.EstCost = 60000 },
		"stale_quote":        func(r *simulation.GuardRequest) { r.Quote.Time = now.Add(-5 * time.Minute) },
		"price_collar":       func(r *simulation.GuardRequest) { r.EstPrice = 10300 },
		"buying_power":       func(r *simulation.GuardRequest) { r.EstCost = 49000; f.cash = 40000 },
	}
	for want, mod := range cases {
		f.cash = 100000
		r := goodReq()
		mod(&r)
		bad := failed(f.m.Guard(ctx, r))
		found := false
		for _, b := range bad {
			found = found || b == want
		}
		if !found {
			t.Errorf("%s: failed checks %v", want, bad)
		}
	}
	r := goodReq()
	r.Quote.Source = "bar_fallback"
	if bad := failed(f.m.Guard(ctx, r)); len(bad) == 0 || bad[0] != "stale_quote" {
		t.Errorf("bar fallback accepted: %v", bad)
	}
}

func TestSettlementNoFreeRiding(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, nil)
	f.cash = 30000
	// $200 of today's sale proceeds are unsettled; only $100 is settled.
	f.fills = []broker.Fill{
		{Side: broker.Sell, Qty: money.WholeShares(2), Price: 10000, FilledAt: now.Add(-time.Hour)},
		{Side: broker.Sell, Qty: money.WholeShares(5), Price: 10000, FilledAt: now.AddDate(0, 0, -3)}, // settled
	}
	bad := failed(f.m.Guard(ctx, goodReq()))
	if len(bad) != 1 || bad[0] != "settled_funds" {
		t.Fatalf("%v", bad)
	}
	c := f.m.Config()
	c.EnforceSettlement = false
	if err := f.m.SetConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 0 {
		t.Fatalf("%v", bad)
	}
}

func TestRemoteAccountChecks(t *testing.T) {
	ctx := context.Background()
	r := &fakeRemote{acct: alpacapaper.Account{Status: "ACTIVE", Cash: 100000, BuyingPower: 100000, NonMarginableBuyingPower: 15000, Multiplier: 1}}
	f := newFixture(t, r)
	bad := failed(f.m.Guard(ctx, goodReq()))
	if len(bad) != 1 || bad[0] != "buying_power" { // cash account: non-marginable BP $150 < $200
		t.Fatalf("%v", bad)
	}
	r.acct = alpacapaper.Account{Status: "ACTIVE", Cash: 100000, BuyingPower: 400000, Multiplier: 4, TradingBlocked: true, Equity: 100000}
	f.m.acct = nil
	bad = failed(f.m.Guard(ctx, goodReq()))
	if len(bad) != 1 || bad[0] != "account_active" {
		t.Fatalf("%v", bad)
	}
	// Legacy PDT fields are honoured only when the broker reports them.
	three, no := 3, false
	r.acct = alpacapaper.Account{Status: "ACTIVE", Cash: 100000, BuyingPower: 400000, Multiplier: 4, Equity: 100000, DaytradeCount: &three, PatternDayTrader: &no}
	f.m.acct = nil
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 1 || bad[0] != "day_trade_limit" {
		t.Fatalf("%v", bad)
	}
	r.err = errors.New("boom")
	f.m.acct = nil
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 1 || bad[0] != "buying_power" {
		t.Fatalf("fail closed: %v", bad)
	}
}

func TestReconcileHaltsAfterTwoMismatchesAndClears(t *testing.T) {
	ctx := context.Background()
	r := &fakeRemote{acct: alpacapaper.Account{Status: "ACTIVE", BuyingPower: 100000, Cash: 100000, Multiplier: 1, NonMarginableBuyingPower: 100000}}
	f := newFixture(t, r)
	f.eng.positions = []broker.Position{{Symbol: "AAPL", Qty: money.WholeShares(2)}}
	r.positions = []alpacapaper.Position{{Symbol: "AAPL", Qty: "2", Side: "long"}}
	if s, err := f.m.Reconcile(ctx); err != nil || s.Halted || len(s.Problems) != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	r.positions = []alpacapaper.Position{{Symbol: "AAPL", Qty: "3", Side: "long"}, {Symbol: "TSLA", Qty: "1", Side: "long"}}
	r.orders = []alpacapaper.Order{{ClientOrderID: "manual-1", Symbol: "MSFT", Side: "buy"}}
	s, _ := f.m.Reconcile(ctx)
	if s.Halted || len(s.Problems) != 3 {
		t.Fatalf("first mismatch should not halt yet: %+v", s)
	}
	s, _ = f.m.Reconcile(ctx)
	if !s.Halted || len(f.alerts) != 1 || !strings.HasPrefix(f.alerts[0], "risk_halt") {
		t.Fatalf("%+v alerts=%v", s, f.alerts)
	}
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 1 || bad[0] != "reconciliation" {
		t.Fatalf("%v", bad)
	}
	if _, err := f.m.ClearHalt(ctx); err == nil {
		t.Fatal("cleared while still mismatched")
	}
	r.positions = []alpacapaper.Position{{Symbol: "AAPL", Qty: "2.000000000", Side: "long"}}
	r.orders = nil
	if s, err := f.m.ClearHalt(ctx); err != nil || s.Halted {
		t.Fatalf("%+v %v", s, err)
	}
	// Local open orders match broker orders by derived client id.
	f.eng.orders = []broker.Order{{ID: "o1", ClientOrderID: "entry|x", Symbol: "AAPL", Side: broker.Buy, CreatedAt: now.Add(-time.Hour)}}
	r.orders = []alpacapaper.Order{{ClientOrderID: alpacapaper.ClientOrderID("acct1", "entry|x"), Symbol: "AAPL", Side: "buy"}}
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 0 {
		t.Fatalf("%+v", s.Problems)
	}
}

func TestSimulatorReconcileUsesLedger(t *testing.T) {
	f := newFixture(t, nil)
	f.eng.problems = []string{"cash mismatch"}
	f.m.Reconcile(context.Background())
	s, _ := f.m.Reconcile(context.Background())
	if !s.Halted || s.Broker != "simulator" {
		t.Fatalf("%+v", s)
	}
}

func TestReadinessWithoutLiveConfigNeverAllowsLive(t *testing.T) {
	f := newFixture(t, nil)
	f.m.d.Static = Static{TradingMode: "simulation", APITokenSet: true, Loopback: true, BackupsEnabled: true, PaperBrokerActive: true}
	f.m.d.AlertsToPhone = func() bool { return true }
	f.m.d.CompletedSessionDays = func(context.Context) int { return 30 }
	_, _ = f.m.Engage(context.Background(), "t", "cli", false)
	_, _ = f.m.Release(context.Background(), "cli")
	_, _ = f.m.Reconcile(context.Background())
	r, err := f.m.Readiness(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.LiveTradingAllowed || r.Met >= r.Total || r.Total < 10 {
		t.Fatalf("%+v", r)
	}
	for _, it := range r.Items {
		if it.ID == "authorization" && it.Status != "not_met" {
			t.Fatalf("%+v", it)
		}
	}
	b, err := f.m.Blockers(context.Background())
	if err != nil || len(b) == 0 {
		t.Fatalf("blockers %v %v", b, err)
	}
}

func TestReadinessNeedsAProfitableRun(t *testing.T) {
	f := newFixture(t, nil)
	for name, tc := range map[string]struct {
		check func(context.Context) (bool, string, error)
		want  string
	}{
		"missing": {nil, "not_met"},
		"error":   {func(context.Context) (bool, string, error) { return true, "", errors.New("db") }, "not_met"},
		"failed":  {func(context.Context) (bool, string, error) { return false, "lost money", nil }, "not_met"},
		"passed":  {func(context.Context) (bool, string, error) { return true, "ok", nil }, "met"},
	} {
		f.m.d.ProfitCheck = tc.check
		r, err := f.m.Readiness(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, it := range r.Items {
			if it.ID == "profit_check" {
				got = it.Status
			}
		}
		if got != tc.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestTripwires(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	if tw := f.m.Tripwires(ctx); len(tw) != 0 {
		t.Fatalf("tripwires %v", tw)
	}
	_, _ = f.m.Engage(ctx, "test", "cli", false)
	if tw := f.m.Tripwires(ctx); len(tw) != 1 {
		t.Fatalf("tripwires %v", tw)
	}
}

func TestConfigValidation(t *testing.T) {
	f := newFixture(t, nil)
	bad := DefaultConfig()
	bad.PriceCollarBps = 0
	if err := f.m.SetConfig(context.Background(), bad); err == nil {
		t.Fatal("accepted")
	}
}

func TestReconcileAcceptsProtectiveStops(t *testing.T) {
	ctx := context.Background()
	r := &fakeRemote{acct: alpacapaper.Account{Status: "ACTIVE", BuyingPower: 100000, Cash: 100000, Multiplier: 1, NonMarginableBuyingPower: 100000}}
	f := newFixture(t, r)
	f.eng.positions = []broker.Position{{Symbol: "AAPL", Qty: money.WholeShares(2)}}
	r.positions = []alpacapaper.Position{{Symbol: "AAPL", Qty: "2", Side: "long"}}
	r.orders = []alpacapaper.Order{{ClientOrderID: alpacapaper.StopClientID("acct1", "AAPL", 1), Symbol: "AAPL", Side: "sell", Type: "stop"}}
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 0 {
		t.Fatalf("protective stop flagged: %v", s.Problems)
	}
	// A protective stop for a symbol the book does not hold is a problem.
	r.orders = append(r.orders, alpacapaper.Order{ClientOrderID: alpacapaper.StopClientID("acct1", "TSLA", 1), Symbol: "TSLA", Side: "sell", Type: "stop"})
	if s, _ := f.m.Reconcile(ctx); len(s.Problems) != 1 {
		t.Fatalf("problems = %v", s.Problems)
	}
}

func TestCashAccountTypeTradesMarginAccountAsCash(t *testing.T) {
	ctx := context.Background()
	r := &fakeRemote{acct: alpacapaper.Account{Status: "ACTIVE", Cash: 100000, BuyingPower: 400000, NonMarginableBuyingPower: 15000, Multiplier: 4, Equity: 100000}}
	f := newFixture(t, r)
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 0 { // margin: $4,000 buying power
		t.Fatalf("margin %v", bad)
	}
	f.m.d.Static.AccountType = "cash"
	f.m.acct = nil
	a, err := f.m.Account(ctx, "acct1")
	if err != nil || a.Type != "cash" || a.BrokerType != "margin" {
		t.Fatalf("snapshot %+v %v", a, err)
	}
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 1 || bad[0] != "buying_power" { // capped at $150 non-marginable
		t.Fatalf("cash %v", bad)
	}
	rd, err := f.m.Readiness(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range rd.Items {
		got[it.ID] = it.Status
	}
	if got["account_type"] != "met" || got["data_feed"] != "not_met" {
		t.Fatalf("readiness %v", got)
	}
}

func TestOnTripAndNoopRelease(t *testing.T) {
	f := newFixture(t, nil)
	ctx := context.Background()
	var trips []string
	f.m.d.OnTrip = func(_ context.Context, r string) { trips = append(trips, r) }
	k, err := f.m.Release(ctx, "api")
	if err != nil || k.At != nil {
		t.Fatalf("release while off must change nothing: %+v %v", k, err)
	}
	if _, err := f.m.Engage(ctx, "test", "api", false); err != nil {
		t.Fatal(err)
	}
	if len(trips) != 1 || !strings.Contains(trips[0], "kill switch") {
		t.Fatalf("trips %v", trips)
	}
}

func TestLiveBlockersIncludeInfoStandIns(t *testing.T) {
	f := newFixture(t, nil)
	f.m.d.Static = Static{TradingMode: "live", LiveBrokerActive: true, LiveTradingEnabled: true}
	b, err := f.m.Blockers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range b {
		if strings.HasPrefix(x, "Buying power and settlement") {
			found = true
		}
		if strings.HasPrefix(x, "Day-trading rules") || strings.HasPrefix(x, "Live trading lock") {
			t.Fatalf("informational item blocks: %s", x)
		}
	}
	if !found {
		t.Fatalf("simulator stand-in for the broker account must block in live mode: %v", b)
	}
}

// Money other buys already use cannot pay for a new one.
func TestPendingBuysUseSettledCashAndBuyingPower(t *testing.T) {
	ctx := context.Background()
	r := &fakeRemote{acct: alpacapaper.Account{Status: "ACTIVE", Cash: 40000, BuyingPower: 40000, NonMarginableBuyingPower: 40000, Multiplier: 1}}
	f := newFixture(t, r)
	req := goodReq() // $200.12
	if bad := failed(f.m.Guard(ctx, req)); len(bad) != 0 {
		t.Fatalf("alone: %v", bad)
	}
	// Placed after the snapshot: the broker's figures do not show it.
	req.OpenBuys = []simulation.OpenBuy{{Symbol: "MSFT", Cost: 25000, SubmittedAt: now.Add(time.Second)}}
	if bad := failed(f.m.Guard(ctx, req)); len(bad) != 2 {
		t.Errorf("new pending buy: %v", bad)
	}
	// Placed before it: already out of buying power, but not out of cash.
	req.OpenBuys[0].SubmittedAt = now.Add(-time.Minute)
	if bad := failed(f.m.Guard(ctx, req)); len(bad) != 1 || bad[0] != "settled_funds" {
		t.Errorf("old pending buy: %v", bad)
	}
	req.OpenBuys[0].Cost = 0
	if bad := failed(f.m.Guard(ctx, req)); len(bad) != 1 || bad[0] != "buying_power" {
		t.Errorf("unpriced pending buy: %v", bad)
	}
	// Filled since the snapshot.
	req.OpenBuys = nil
	f.fills = []broker.Fill{{Side: broker.Buy, Qty: money.WholeShares(2), Price: 12500, FilledAt: now.Add(time.Second)}}
	if bad := failed(f.m.Guard(ctx, req)); len(bad) != 2 {
		t.Errorf("filled buy: %v", bad)
	}
	f.fills[0].FilledAt = now.Add(-time.Minute) // already in the snapshot
	if bad := failed(f.m.Guard(ctx, req)); len(bad) != 0 {
		t.Errorf("older fill: %v", bad)
	}
}

// A buy booked after the account was read is not counted twice: the account
// is read again first.
func TestBuyBookedAfterTheAccountWasRead(t *testing.T) {
	ctx := context.Background()
	r := &fakeRemote{acct: alpacapaper.Account{Status: "ACTIVE", Cash: 25000, BuyingPower: 25000, NonMarginableBuyingPower: 25000, Multiplier: 1}}
	f := newFixture(t, r)
	clock := now
	f.m.d.Now = func() time.Time { return clock }
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 0 {
		t.Fatalf("before: %v", bad)
	}
	// Alpaca filled it before the read above; the app books it now.
	f.fills = []broker.Fill{{Side: broker.Buy, Qty: money.WholeShares(2), Price: 12500, FilledAt: now.Add(25 * time.Second)}}
	clock = now.Add(30 * time.Second)
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 0 {
		t.Errorf("booked buy counted twice: %v", bad)
	}
	r.err = errors.New("boom")
	f.fills[0].FilledAt = clock.Add(time.Second)
	clock = clock.Add(5 * time.Second)
	if bad := failed(f.m.Guard(ctx, goodReq())); len(bad) != 1 || bad[0] != "buying_power" {
		t.Errorf("must fail closed: %v", bad)
	}
}
