package live

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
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
	store     *memStore
	api       *fakeAPI
	blockers  []string
	tripwires []string
	alerts    []string
	audits    []string
}

func (e *env) deps(cfg Config) Deps {
	return Deps{Store: e.store, Config: cfg, Remote: e.api,
		Blockers:  func(context.Context) ([]string, error) { return e.blockers, nil },
		Tripwires: func(context.Context) []string { return e.tripwires },
		Alert:     func(_ context.Context, _, title, _ string) { e.alerts = append(e.alerts, title) },
		Audit:     func(_ context.Context, action string, _ map[string]any) { e.audits = append(e.audits, action) },
		Now:       func() time.Time { return time.Date(2027, 1, 25, 15, 0, 0, 0, time.UTC) }}
}

func newEnv() *env { return &env{store: &memStore{kv: map[string]string{}}, api: &fakeAPI{}} }

var realCfg = Config{Active: true, DryRun: false, MaxCapital: 10000}

func buy() alpacapaper.OrderRequest {
	return alpacapaper.OrderRequest{Symbol: "AAPL", Qty: "0.2", Side: "buy", Type: "market", ClientOrderID: "mt-1"}
}

func sell() alpacapaper.OrderRequest {
	return alpacapaper.OrderRequest{Symbol: "AAPL", Qty: "0.2", Side: "sell", Type: "market", ClientOrderID: "mt-2"}
}

func TestPhraseNamesTheCap(t *testing.T) {
	if p := Phrase(10000); p != "ARM LIVE TRADING WITH $100.00" {
		t.Fatalf("phrase %q", p)
	}
}

func TestDryRunSendsNothing(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	m, err := New(ctx, e.deps(Config{Active: true, DryRun: true, MaxCapital: 10000}))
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
	if _, err := m.Arm(ctx, m.Phrase(), "api"); !errors.Is(err, ErrDryRun) {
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
	if _, err := m.Arm(ctx, m.Phrase(), "api"); err != nil {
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
	m, _ := New(ctx, Deps{Store: e.store, Config: Config{Active: false, MaxCapital: 10000}})
	if _, err := m.Arm(ctx, Phrase(10000), "api"); !errors.Is(err, ErrNotActive) {
		t.Fatalf("inactive: %v", err)
	}
	m, _ = New(ctx, e.deps(realCfg))
	if _, err := m.Arm(ctx, "ARM LIVE TRADING WITH $250.00", "api"); !errors.Is(err, ErrWrongPhrase) {
		t.Fatalf("wrong phrase: %v", err)
	}
	e.blockers = []string{"data_feed: not met"}
	if _, err := m.Arm(ctx, m.Phrase(), "api"); err == nil || !strings.Contains(err.Error(), "data_feed") {
		t.Fatalf("blocker: %v", err)
	}
	e.blockers = nil
	e.tripwires = []string{"reconciliation halted"}
	if _, err := m.Arm(ctx, m.Phrase(), "api"); err == nil {
		t.Fatal("armed with a tripwire")
	}
	e.tripwires = nil
	st, err := m.Arm(ctx, "  arm live trading with $100.00 ", "cli")
	if err == nil {
		t.Fatal("phrase must be exact case")
	}
	st, err = m.Arm(ctx, " ARM  LIVE TRADING WITH $100.00 ", "cli")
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
	if _, err := m.Arm(ctx, m.Phrase(), "api"); err != nil {
		t.Fatal(err)
	}
	// Same cap: stays armed.
	m, _ = New(ctx, e.deps(realCfg))
	if st, _ := m.State(ctx); !st.Armed {
		t.Fatal("restart with the same cap disarmed")
	}
	m, _ = New(ctx, e.deps(Config{Active: true, MaxCapital: 25000}))
	if st, _ := m.State(ctx); st.Armed || st.DisarmSource != "startup" {
		t.Fatalf("raised cap kept arming: %+v", st)
	}
}

func TestCapitalCap(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	lp := "10.00"
	e.api.positions = []alpacapaper.Position{{Symbol: "AAPL", Qty: "0.3", CostBasis: alpacapaper.Amount(6000)}}
	e.api.open = []alpacapaper.Order{{ID: "b", Side: "buy", Qty: "2", FilledQty: "0", LimitPrice: &lp}, {ID: "s", Side: "sell", Qty: "1"}}
	m, _ := New(ctx, e.deps(realCfg))
	exp, err := m.Exposure(ctx, 0)
	if err != nil || exp != 8000 {
		t.Fatalf("exposure %s %v", exp, err)
	}
	m.Arm(ctx, m.Phrase(), "api")
	find := func(cost money.Cents) bool {
		for _, c := range m.GuardChecks(ctx, cost, 1000) {
			if c.Name == "live_capital_cap" {
				return c.Passed
			}
		}
		t.Fatal("no cap check")
		return false
	}
	if !find(2000) || find(2001) {
		t.Fatal("cap boundary wrong")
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
