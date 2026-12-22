package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Every engine outcome must be storable: the signals table refuses statuses
// outside its CHECK list, which once left every signal as "new".
func TestSignalStatusIsStored(t *testing.T) {
	env := map[string]string{"DATABASE_PATH": filepath.Join(t.TempDir(), "a.db")}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a, err := New(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.db.Close() })
	a.db.Market().EnsureSymbol(ctx, "AAPL")

	enter, exit := strategy.ActionEnterLong, strategy.ActionExitLong
	for i, tt := range []struct {
		outcome  string
		action   strategy.Action
		aiReason string
		want     string
	}{
		{"order_submitted", enter, "AI recommends BUY", "accepted"},
		{"order_submitted", exit, "", "accepted"},
		{"rejected_risk", enter, "", "rejected"},
		{"order_rejected", enter, "", "rejected"},
		{"ignored", enter, "AI recommends HOLD", "ai_reviewed"},
		{"ignored", enter, "", "expired"},
		{"ignored", exit, "", "expired"},
		{"something_new", exit, "", "expired"},
	} {
		got := signalStatus(tt.outcome, tt.action, tt.aiReason)
		if got != tt.want {
			t.Errorf("signalStatus(%q, %q, %q) = %q, want %q", tt.outcome, tt.action, tt.aiReason, got, tt.want)
		}
		ev := strategy.Evaluation{Symbol: "AAPL", BarStart: time.Date(2026, 12, 18, 15, 5*i, 0, 0, time.UTC), Price: 250,
			Action: tt.action, Stop: 249, Target: 252, Indicators: map[string]float64{"rsi": 60}}
		sig, err := strategy.NewSignal(a.strats.Current(), ev, "5Min", "iex", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.db.Strategies().SaveSignal(ctx, sig); err != nil {
			t.Fatal(err)
		}
		if err := a.db.Strategies().UpdateSignalStatusByUID(ctx, sig.UID, got, "why"); err != nil {
			t.Errorf("%s: %v", tt.outcome, err)
		}
		if st, err := a.db.Strategies().SignalByUID(ctx, sig.UID); err != nil || st.Status != tt.want || st.StatusReason != "why" {
			t.Errorf("%s stored as %q %q (%v)", tt.outcome, st.Status, st.StatusReason, err)
		}
	}
}
