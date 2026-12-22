package live

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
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

type fakeAPI struct {
	placed    []alpacapaper.OrderRequest
	cancels   int
	positions []alpacapaper.Position
	open      []alpacapaper.Order
}

func (f *fakeAPI) Account(context.Context) (alpacapaper.Account, error) {
	return alpacapaper.Account{}, nil
}
func (f *fakeAPI) Positions(context.Context) ([]alpacapaper.Position, error) {
	return f.positions, nil
}
func (f *fakeAPI) OpenOrders(context.Context) ([]alpacapaper.Order, error) { return f.open, nil }
func (f *fakeAPI) OrderByClientID(context.Context, string) (alpacapaper.Order, error) {
	return alpacapaper.Order{}, alpacapaper.ErrNotFound
}
func (f *fakeAPI) PlaceOrder(_ context.Context, r alpacapaper.OrderRequest) (alpacapaper.Order, error) {
	f.placed = append(f.placed, r)
	return alpacapaper.Order{ID: "o1", ClientOrderID: r.ClientOrderID, Status: "new"}, nil
}
func (f *fakeAPI) CancelOrder(context.Context, string) error { f.cancels++; return nil }

type env struct {
	marker    string
	prices    map[string]money.Cents
	store     *memStore
	api       *fakeAPI
	blockers  []string
	tripwires []string
	alerts    []string
	audits    []string
}

func (e *env) deps(cfg Config) Deps {
	return Deps{Store: e.store, Config: cfg, Remote: e.api,
		Blockers:   func(context.Context) ([]string, error) { return e.blockers, nil },
		Tripwires:  func(context.Context) []string { return e.tripwires },
		MarkerPath: e.marker,
		Price: func(_ context.Context, sym string) (money.Cents, error) {
			if p, ok := e.prices[sym]; ok {
				return p, nil
			}
			return 0, errors.New("no quote")
		},
		Alert: func(_ context.Context, _, title, _ string) { e.alerts = append(e.alerts, title) },
		Audit: func(_ context.Context, action string, _ map[string]any) { e.audits = append(e.audits, action) },
		Now:   func() time.Time { return time.Date(2027, 1, 25, 15, 0, 0, 0, time.UTC) }}
}

var testDir string

func newEnv() *env {
	d, _ := os.MkdirTemp(testDir, "live")
	return &env{store: &memStore{kv: map[string]string{}}, api: &fakeAPI{}, marker: filepath.Join(d, "armed"),
		prices: map[string]money.Cents{"AAPL": 20000, "TSLA": 9000}}
}

func TestMain(m *testing.M) {
	testDir, _ = os.MkdirTemp("", "livetest")
	code := m.Run()
	os.RemoveAll(testDir)
	os.Exit(code)
}

var testLimits = Limits{Strategy: 10000, Manual: 5000}

var realCfg = Config{Active: true, DryRun: false, Limits: testLimits}

func buy() alpacapaper.OrderRequest {
	return alpacapaper.OrderRequest{Symbol: "AAPL", Qty: "0.2", Side: "buy", Type: "market", ClientOrderID: "mt-1"}
}

func sell() alpacapaper.OrderRequest {
	return alpacapaper.OrderRequest{Symbol: "AAPL", Qty: "0.2", Side: "sell", Type: "market", ClientOrderID: "mt-2"}
}

func TestPhraseNamesTheCap(t *testing.T) {
	if p := Phrase(testLimits); p != "ARM LIVE TRADING WITH $100.00 AND $50.00 FOR MY OWN BUYS" {
		t.Fatalf("phrase %q", p)
	}
}

func TestDryRunSendsNothing(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	m, err := New(ctx, e.deps(Config{Active: true, DryRun: true, Limits: testLimits}))
	if err != nil {
		t.Fatal(err)
	}
	g := NewGate(e.api, m, nil)
	for _, r := range []alpacapaper.OrderRequest{buy(), sell()} {
		_, err := g.PlaceOrder(ctx, r)
		var rej *alpacapaper.RejectedError
		if !errors.As(err, &rej) || rej.Message != DryRunMessage {
			t.Fatalf("dry run %s: %v", r.Side, err)
		}
	}
	if len(e.api.placed) != 0 {
		t.Fatalf("dry run sent %d orders", len(e.api.placed))
	}
	if d := m.DryRunOrders(); len(d) != 2 || d[0].Side != "sell" {
		t.Fatalf("dry-run log %+v", d)
	}
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); !errors.Is(err, ErrDryRun) {
		t.Fatalf("arming in dry run: %v", err)
	}
	if err := g.CancelOrder(ctx, "x"); err != nil || e.api.cancels != 1 {
		t.Fatal("cancel must pass through")
	}
}

func TestEntriesNeedArmingExitsNever(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	m, _ := New(ctx, e.deps(realCfg))
	g := NewGate(e.api, m, nil)
	if _, err := g.PlaceOrder(ctx, buy()); err == nil || !strings.Contains(err.Error(), "not armed") {
		t.Fatalf("unarmed buy: %v", err)
	}
	if _, err := g.PlaceOrder(ctx, sell()); err != nil {
		t.Fatalf("unarmed sell refused: %v", err)
	}
	if len(e.api.placed) != 1 || e.api.placed[0].Side != "sell" {
		t.Fatalf("placed %+v", e.api.placed)
	}
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.PlaceOrder(ctx, buy()); err != nil {
		t.Fatalf("armed buy: %v", err)
	}
	// A tripwire disarms on the next entry.
	e.tripwires = []string{"kill switch engaged: test"}
	if _, err := g.PlaceOrder(ctx, buy()); err == nil {
		t.Fatal("buy sent with a tripwire")
	}
	if st, _ := m.State(ctx); st.Armed || st.DisarmSource != "auto" || !strings.Contains(st.DisarmReason, "kill switch") {
		t.Fatalf("state %+v", st)
	}
	if _, err := g.PlaceOrder(ctx, sell()); err != nil {
		t.Fatalf("sell after disarm: %v", err)
	}
	if len(e.api.placed) != 3 {
		t.Fatalf("placed %d", len(e.api.placed))
	}
}

func TestArmPreconditions(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	m, _ := New(ctx, Deps{Store: e.store, Config: Config{Active: false, Limits: testLimits}})
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); !errors.Is(err, ErrNotActive) {
		t.Fatalf("inactive: %v", err)
	}
	m, _ = New(ctx, e.deps(realCfg))
	if _, err := m.Arm(ctx, "ARM LIVE TRADING WITH $250.00 AND $50.00 FOR MY OWN BUYS", "api"); !errors.Is(err, ErrWrongPhrase) {
		t.Fatalf("wrong phrase: %v", err)
	}
	e.blockers = []string{"data_feed: not met"}
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err == nil || !strings.Contains(err.Error(), "data_feed") {
		t.Fatalf("blocker: %v", err)
	}
	e.blockers = nil
	e.tripwires = []string{"reconciliation halted"}
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err == nil {
		t.Fatal("armed with a tripwire")
	}
	e.tripwires = nil
	st, err := m.Arm(ctx, "  arm live trading with $100.00 and $50.00 for my own buys ", "cli")
	if err == nil {
		t.Fatal("phrase must be exact case")
	}
	st, err = m.Arm(ctx, " ARM  LIVE TRADING WITH $100.00 AND $50.00 FOR MY OWN BUYS ", "cli")
	if err != nil || !st.Armed || st.CapCents != 10000 {
		t.Fatalf("arm: %+v %v", st, err)
	}
	if st, _ = m.Disarm(ctx, "", "api"); st.Armed {
		t.Fatal("still armed")
	}
	if len(e.audits) != 2 || e.audits[0] != "live_armed" || e.audits[1] != "live_disarmed" {
		t.Fatalf("audits %v", e.audits)
	}
}

func TestRestartWithNewCapDisarms(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	m, _ := New(ctx, e.deps(realCfg))
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err != nil {
		t.Fatal(err)
	}
	// Same cap: stays armed.
	m, _ = New(ctx, e.deps(realCfg))
	if st, _ := m.State(ctx); !st.Armed {
		t.Fatal("restart with the same cap disarmed")
	}
	m, _ = New(ctx, e.deps(Config{Active: true, Limits: Limits{Strategy: 25000, Manual: 5000}}))
	if st, _ := m.State(ctx); st.Armed || st.DisarmSource != "startup" {
		t.Fatalf("raised cap kept arming: %+v", st)
	}
}

func TestCapitalCap(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	lp := "10.00"
	e.api.positions = []alpacapaper.Position{{Symbol: "AAPL", Qty: "0.3", CostBasis: alpacapaper.Amount(6000)}}
	// A limit buy of 2 @ $10 and an unfilled market buy of 0.1 TSLA at the
	// TSLA ask ($90), whatever symbol the new order is for.
	e.api.open = []alpacapaper.Order{{ID: "b", Symbol: "XYZ", Side: "buy", Qty: "2", FilledQty: "0", LimitPrice: &lp},
		{ID: "m", Symbol: "TSLA", Side: "buy", Qty: "0.1", FilledQty: "0"}, {ID: "s", Symbol: "AAPL", Side: "sell", Qty: "1"}}
	m, _ := New(ctx, e.deps(realCfg))
	exp, err := m.Exposure(ctx)
	if err != nil || exp != (Limits{Strategy: 8900}) {
		t.Fatalf("exposure %+v %v", exp, err)
	}
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err != nil {
		t.Fatal(err)
	}
	find := func(cost money.Cents) bool {
		for _, c := range m.GuardChecks(ctx, cost, false) {
			if c.Name == "live_capital_cap" {
				return c.Passed
			}
		}
		t.Fatal("no cap check")
		return false
	}
	if !find(1100) || find(1101) {
		t.Fatal("cap boundary wrong")
	}
	// No price for an open market buy: fail closed.
	delete(e.prices, "TSLA")
	if find(1) {
		t.Fatal("unpriced open buy must fail closed")
	}
}

func TestGateEnforcesCapItself(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.api.positions = []alpacapaper.Position{{Symbol: "AAPL", Qty: "0.3", CostBasis: alpacapaper.Amount(6000)}}
	m, _ := New(ctx, e.deps(realCfg))
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err != nil {
		t.Fatal(err)
	}
	g := NewGate(e.api, m, nil)
	// 0.2 AAPL at $200 = $40: 60 + 40 = 100, exactly the cap.
	if _, err := g.PlaceOrder(ctx, buy()); err != nil {
		t.Fatalf("buy at the cap: %v", err)
	}
	big := buy()
	big.Qty = "0.21"
	if _, err := g.PlaceOrder(ctx, big); err == nil || !strings.Contains(err.Error(), "money limit") {
		t.Fatalf("over-cap buy: %v", err)
	}
	unpriced := buy()
	unpriced.Symbol = "NOPE"
	if _, err := g.PlaceOrder(ctx, unpriced); err == nil {
		t.Fatal("unpriced market buy sent")
	}
	if len(e.api.placed) != 1 {
		t.Fatalf("placed %d", len(e.api.placed))
	}
}

func TestRestoredDatabaseDoesNotStayArmed(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	m, _ := New(ctx, e.deps(realCfg))
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err != nil {
		t.Fatal(err)
	}
	backup := map[string]string{}
	for k, v := range e.store.kv {
		backup[k] = v
	}
	if _, err := m.Disarm(ctx, "", "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.marker); !os.IsNotExist(err) {
		t.Fatal("disarm must remove the marker")
	}
	restore := func() {
		e.store.kv = map[string]string{}
		for k, v := range backup {
			e.store.kv[k] = v
		}
	}
	restore() // the armed backup
	m, _ = New(ctx, e.deps(realCfg))
	if st, _ := m.State(ctx); st.Armed || st.DisarmSource != "startup" {
		t.Fatalf("restored backup re-armed: %+v", st)
	}
	// Re-arm, then restore an older armed backup with a different nonce.
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err != nil {
		t.Fatal(err)
	}
	restore()
	m, _ = New(ctx, e.deps(realCfg))
	if st, _ := m.State(ctx); st.Armed {
		t.Fatal("stale backup with another nonce stayed armed")
	}
}

func TestKeychainKeys(t *testing.T) {
	ctx := context.Background()
	vals := map[string]string{"key_id": "AKLIVE\n", "secret": "s3cret\n"}
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != SecurityPath || args[0] != "find-generic-password" || args[2] != "svc" {
			t.Fatalf("args %v", args)
		}
		v, ok := vals[args[4]]
		if !ok {
			return nil, errors.New("exit status 44")
		}
		return []byte(v), nil
	}
	k, err := KeychainKeys(ctx, "svc", run)
	if err != nil || k.KeyID != "AKLIVE" || k.Secret != "s3cret" {
		t.Fatalf("%+v %v", k, err)
	}
	vals["key_id"] = "PKPAPER"
	if _, err := KeychainKeys(ctx, "svc", run); err == nil {
		t.Fatal("paper key accepted as live")
	}
	delete(vals, "secret")
	vals["key_id"] = "AK1"
	if _, err := KeychainKeys(ctx, "svc", run); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("missing secret: %v", err)
	}
}

// The strategy and purchases by hand each have their own limit.
func TestLimitsAreSeparate(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.api.positions = []alpacapaper.Position{{Symbol: "TSLA", Qty: "0.5", CostBasis: 4000}, {Symbol: "AAPL", Qty: "0.3", CostBasis: 9000}}
	d := e.deps(realCfg)
	var symErr error
	d.ManualSymbols = func(context.Context) (map[string]bool, error) { return map[string]bool{"TSLA": true}, symErr }
	m, err := New(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	if x, err := m.Exposure(ctx); err != nil || x != (Limits{Strategy: 9000, Manual: 4000}) {
		t.Fatalf("exposure %+v %v", x, err)
	}
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err != nil {
		t.Fatal(err)
	}
	allowed := func(cost money.Cents, manual bool) bool {
		cs := m.GuardChecks(ctx, cost, manual)
		return cs[0].Passed && cs[1].Passed
	}
	if !allowed(1000, false) || allowed(1001, false) || !allowed(1000, true) || allowed(1001, true) {
		t.Fatal("a limit is shared or wrong")
	}
	g := NewGate(e.api, m, nil)
	r := buy()
	r.Symbol, r.Qty = "TSLA", "0.12" // $10.80 on top of $40: over the $50 for purchases by hand
	if _, err := g.PlaceOrder(ctx, r); err == nil || !strings.Contains(err.Error(), "your own purchases") {
		t.Fatalf("gate: %v", err)
	}
	symErr = errors.New("locked")
	if allowed(1, false) || allowed(1, true) {
		t.Fatal("unknown owners must fail closed")
	}
}

func TestSetLimits(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	m, _ := New(ctx, e.deps(realCfg))
	armed := func() bool { st, _ := m.State(ctx); return st.Armed }
	if _, err := m.Arm(ctx, Phrase(testLimits), "api"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Limits{{Strategy: 99}, {Strategy: 100, Manual: -1}, {Strategy: maxLimit + 1}, {Strategy: 100, Manual: maxLimit + 1}} {
		if err := m.SetLimits(ctx, bad, "api"); err == nil || !armed() {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	// Lowering applies at once and stays armed, also after a restart.
	low := Limits{Strategy: 6000, Manual: 0}
	if err := m.SetLimits(ctx, low, "api"); err != nil || !armed() {
		t.Fatalf("lowering: %v, armed %v", err, armed())
	}
	m, _ = New(ctx, e.deps(realCfg))
	if l, _ := m.Limits(ctx); l != low || !armed() {
		t.Fatalf("after a restart: %+v, armed %v", l, armed())
	}
	if cs := m.GuardChecks(ctx, 1, true); cs[1].Passed {
		t.Fatal("bought by hand with a limit of $0")
	}
	// Raising either one disarms, and the old phrase no longer arms.
	if err := m.SetLimits(ctx, Limits{Strategy: 5000, Manual: 100}, "api"); err != nil || armed() {
		t.Fatalf("raising: %v, armed %v", err, armed())
	}
	if _, err := m.Arm(ctx, Phrase(low), "api"); !errors.Is(err, ErrWrongPhrase) {
		t.Fatalf("old phrase: %v", err)
	}
	if _, err := m.Arm(ctx, Phrase(Limits{Strategy: 5000, Manual: 100}), "api"); err != nil {
		t.Fatal(err)
	}
	// Limits raised behind its back or unreadable: nothing is bought.
	for _, raw := range []string{`{"strategy_cents":900000,"manual_cents":100}`, `{"strategy_cents":0}`, `nonsense`} {
		e.store.kv[KeyLimits] = raw
		if ok, _ := m.entryAllowed(ctx); ok {
			t.Fatalf("entry allowed with %s", raw)
		}
	}
}
