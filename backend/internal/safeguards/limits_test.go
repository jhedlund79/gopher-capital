package safeguards

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

type lossFake struct {
	acct    string
	equity  money.Cents
	points  []EquityPoint
	orders  int
	entries int
}

func (l *lossFake) deps() LossDeps {
	return LossDeps{
		Equity: func(context.Context) (string, money.Cents, bool, error) { return l.acct, l.equity, l.acct != "", nil },
		EquitySince: func(_ context.Context, _ string, since time.Time) ([]EquityPoint, error) {
			var out []EquityPoint
			for _, p := range l.points {
				if !p.At.Before(since) {
					out = append(out, p)
				}
			}
			return out, nil
		},
		OrdersSince: func(_ context.Context, _ string, _ time.Time, entriesOnly bool) (int, error) {
			if entriesOnly {
				return l.entries, nil
			}
			return l.orders, nil
		},
	}
}

func lossFixture(t *testing.T, l *lossFake) *fixture {
	t.Helper()
	f := newFixture(t, nil)
	f.m.d.Loss = l.deps()
	return f
}

func TestWeeklyLossEngagesKillSwitchAndFlattens(t *testing.T) {
	l := &lossFake{acct: "acct1", equity: 100000, points: []EquityPoint{{At: now.Add(-6 * 24 * time.Hour), Equity: 100000}}}
	f := lossFixture(t, l)
	ctx := context.Background()
	if s, err := f.m.CheckLossLimits(ctx); err != nil || s.Halted {
		t.Fatalf("first check: %+v %v", s, err)
	}
	l.equity = 94900 // -5.1% on the week (the default limit is 5%)
	s, err := f.m.CheckLossLimits(ctx)
	if err != nil || !s.Halted || s.WeeklyLoss < 5 {
		t.Fatalf("breach: %+v %v", s, err)
	}
	k, _ := f.m.KillSwitchState(ctx)
	if !k.Engaged || k.Source != "loss_limit" || f.eng.stops != 1 {
		t.Fatalf("kill switch %+v stops %d", k, f.eng.stops)
	}
	if got := failed(f.m.Guard(ctx, goodReq())); !slices.Contains(got, "account_loss_limits") || !slices.Contains(got, "kill_switch") {
		t.Fatalf("guard failed = %v", got)
	}
	// Releasing re-arms from the current equity: the same loss no longer trips.
	if _, err := f.m.Release(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	s, _ = f.m.LossStatus(ctx)
	if s.Halted || s.PeakEquity != 94900 || s.ArmedAt == nil {
		t.Fatalf("after release: %+v", s)
	}
	if s, _ := f.m.CheckLossLimits(ctx); s.Halted {
		t.Fatalf("re-tripped after re-arm: %+v", s)
	}
}

func TestDrawdownFromPeak(t *testing.T) {
	l := &lossFake{acct: "acct1", equity: 100000}
	f := lossFixture(t, l)
	ctx := context.Background()
	f.m.CheckLossLimits(ctx)
	// A run-up to 120,000 recorded in snapshots, then a fall to 107,000:
	// weekly is +7% but the drawdown from the peak is 10.8%.
	l.points = []EquityPoint{{At: now.Add(-time.Hour), Equity: 120000}}
	l.equity = 107000
	s, _ := f.m.CheckLossLimits(ctx)
	if !s.Halted || s.PeakEquity != 120000 || s.Drawdown < 10 {
		t.Fatalf("%+v", s)
	}
}

func TestRunawayOrdersEngageWithoutFlatten(t *testing.T) {
	l := &lossFake{acct: "acct1", equity: 100000, orders: 21}
	f := lossFixture(t, l)
	s, _ := f.m.CheckLossLimits(context.Background())
	if !s.Halted || f.eng.stops != 0 {
		t.Fatalf("%+v stops=%d", s, f.eng.stops)
	}
	if k, _ := f.m.KillSwitchState(context.Background()); !k.Engaged {
		t.Fatal("kill switch not engaged")
	}
}

func TestEntryRateBlocks(t *testing.T) {
	l := &lossFake{acct: "acct1", equity: 100000, entries: 4}
	f := lossFixture(t, l)
	if got := failed(f.m.Guard(context.Background(), goodReq())); !slices.Contains(got, "entry_rate") {
		t.Fatalf("failed = %v", got)
	}
	l.entries = 3
	if got := failed(f.m.Guard(context.Background(), goodReq())); slices.Contains(got, "entry_rate") {
		t.Fatalf("failed = %v", got)
	}
}

func TestNewAccountResetsTracking(t *testing.T) {
	l := &lossFake{acct: "acct1", equity: 100000}
	f := lossFixture(t, l)
	f.m.CheckLossLimits(context.Background())
	l.acct, l.equity = "acct2", 50000 // a new session with less capital is not a loss
	s, _ := f.m.CheckLossLimits(context.Background())
	if s.Halted || s.AccountID != "acct2" || s.PeakEquity != 50000 {
		t.Fatalf("%+v", s)
	}
}

func TestOldStoredConfigGetsLimitDefaults(t *testing.T) {
	f := newFixture(t, nil)
	old := map[string]any{"max_order_notional_cents": 40000, "price_collar_bps": 100, "max_quote_age_seconds": 90}
	b, _ := json.Marshal(old)
	f.store.kv[KeyConfig] = string(b)
	m, err := New(context.Background(), f.m.d)
	if err != nil {
		t.Fatal(err)
	}
	c := m.Config()
	if c.MaxOrderNotionalCents != 40000 || c.MaxWeeklyLossPct != DefaultWeeklyLossPct || c.MaxOrdersPerDay != DefaultOrdersPerDay {
		t.Fatalf("%+v", c)
	}
}
