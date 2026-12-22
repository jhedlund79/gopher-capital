package autopilot

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

var good = res{in: m(3000, 900, 22, 70), out: m(1500, 900, 12, 30)}

func TestDriftCapRejectsCumulativeMoves(t *testing.T) {
	c := cand("far")
	c.Params["rsi_min"] = 54.0 // anchor 50, range 45..55: 40% of the range
	r := newRig(t, map[string]res{"far": good}, c)
	s := r.ap.Settings()
	s.MaxDriftPct = 30
	if _, err := r.ap.SetSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	run := r.run(t)
	if run.Candidates[0].Status != "rejected" || !strings.Contains(strings.Join(run.Candidates[0].Reasons, " "), "drift cap") {
		t.Fatalf("%+v", run.Candidates[0])
	}
	if len(r.ev.applied) != 0 {
		t.Fatal("applied despite drift")
	}
	// A person accepting the current settings moves the anchor.
	if err := r.ap.Reanchor(context.Background(), []string{"momentum"}); err != nil {
		t.Fatal(err)
	}
	if a := r.ap.Anchors(context.Background())["momentum"]; a["rsi_min"] != 50.0 {
		t.Fatalf("anchor %v", a)
	}
}

func TestHoldoutBudget(t *testing.T) {
	r := newRig(t, map[string]res{"a": {in: good.in, out: m(1000, 900, 12, 30)}}, cand("a")) // fails the margin out-of-sample
	s := r.ap.Settings()
	s.HoldoutBudget = 5
	s.CooldownHours = 0
	r.ap.SetSettings(context.Background(), s)
	for i := 0; i < 5; i++ {
		r.run(t)
	}
	if h := r.ap.HoldoutStatus(context.Background()); h == nil || h.Peeks != 5 {
		t.Fatalf("holdout %+v", h)
	}
	run := r.run(t)
	sc := run.Candidates[0]
	if sc.Status != "not_applied" || !strings.Contains(sc.Reasons[0], "holdout budget") {
		t.Fatalf("%+v", sc)
	}
	if sc.Result.OutOfSample != nil {
		t.Fatal("out-of-sample replayed past the budget")
	}
}

func TestConsistencyBlocks(t *testing.T) {
	r := newRig(t, map[string]res{"a": good}, cand("a"))
	// The candidate's block results: worse than the baseline in 2 of 3.
	calls := 0
	r.ev.blockResult = func(w Window) (backtest.Metrics, bool) {
		if w.From == "2026-01-02" || (w.From == r.lastSplitOut() && w.To == sessions(100)[99]) {
			return backtest.Metrics{}, false
		}
		calls++
		if calls <= 2 {
			return m(-100, 100, 3, 10), true
		}
		return m(5000, 100, 3, 10), true
	}
	run := r.run(t)
	sc := run.Candidates[0]
	if sc.Status != "failed_guardrails" || !strings.Contains(strings.Join(sc.Reasons, " "), "inconsistent") {
		t.Fatalf("%+v", sc)
	}
}

func TestApprovalFlow(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, map[string]res{"a": good}, cand("a"))
	s := r.ap.Settings()
	s.RequireApproval = true
	r.ap.SetSettings(ctx, s)
	run := r.run(t)
	if run.Candidates[0].Status != "proposed" || len(r.ev.applied) != 0 {
		t.Fatalf("%+v applied=%v", run.Candidates[0], r.ev.applied)
	}
	ch, _ := r.store.Change(ctx, run.ChangeID)
	if ch.Status != StatusProposed || ch.Revertible() {
		t.Fatalf("%+v", ch)
	}
	r.now = r.now.Add(time.Hour)
	got, err := r.ap.Approve(ctx, ch.ID, "jason")
	if err != nil || got.Status != StatusMonitoring || len(r.ev.applied) != 1 || !got.CreatedAt.Equal(r.now.UTC()) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := r.ap.Approve(ctx, ch.ID, "jason"); err == nil {
		t.Fatal("approved twice")
	}
}

func TestProposalsExpireAndDismiss(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, map[string]res{"a": good}, cand("a"))
	r.ap.cfg.RealMoney = func() bool { return true } // forces approval
	run := r.run(t)
	if run.Candidates[0].Status != "proposed" {
		t.Fatalf("%+v", run.Candidates[0])
	}
	r.now = r.now.Add(ProposalTTL + time.Hour)
	if _, err := r.ap.Approve(ctx, run.ChangeID, "jason"); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("err %v", err)
	}
	run = r.run(t)
	if _, err := r.ap.Dismiss(ctx, run.ChangeID, "jason"); err != nil {
		t.Fatal(err)
	}
	ch, _ := r.store.Change(ctx, run.ChangeID)
	if ch.Status != StatusDismissed || len(r.ev.applied) != 0 {
		t.Fatalf("%+v", ch)
	}
	_ = candidates.KindParams
	_ = money.Cents(0)
}

func TestLiveSettingsValidateAndNormalize(t *testing.T) {
	s := DefaultSettings()
	s.ConsistencyBlocks = 1
	if s.Validate() == nil {
		t.Fatal("1 block accepted")
	}
	old := Settings{Enabled: true}
	normalizeLive(&old)
	if old.MaxDriftPct != 50 || old.HoldoutBudget != 40 {
		t.Fatalf("%+v", old)
	}
}
