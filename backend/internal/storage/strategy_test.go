package storage

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

func TestStrategyManagerPersistsParams(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	mgr, err := strategy.NewManager(ctx, db.Strategies())
	if err != nil {
		t.Fatal(err)
	}
	h1 := mgr.Current().ParamsHash()
	if _, err := mgr.UpdateParams(ctx, strategy.MomentumID, map[string]json.RawMessage{"rsi_min": json.RawMessage(`55`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UpdateParams(ctx, strategy.MomentumID, map[string]json.RawMessage{"ema_fast": json.RawMessage(`50`)}); err == nil {
		t.Fatal("invalid update accepted")
	}
	// A fresh manager (restart) sees the stored value, and defaults were not re-applied.
	mgr2, err := strategy.NewManager(ctx, db.Strategies())
	if err != nil {
		t.Fatal(err)
	}
	if p := mgr2.Current().Params().(strategy.MomentumParams); p.RSIMin != 55 || p.EMAFast != 9 {
		t.Errorf("params after restart %+v", p)
	}
	if mgr2.Current().ParamsHash() == h1 {
		t.Error("hash unchanged")
	}
	list, _ := db.Strategies().List(ctx)
	if len(list) != 2 || list[0].ID != "momentum" || !list[0].Enabled || list[1].ID != "orb" || list[1].Enabled {
		t.Errorf("%+v", list)
	}
}

func TestStrategyManagerEnablePersists(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	mgr, err := strategy.NewManager(ctx, db.Strategies())
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(mgr.Enabled()); got != "momentum" {
		t.Fatalf("default enabled %q", got)
	}
	if _, err := mgr.SetEnabled(ctx, strategy.MomentumID, false); !errors.Is(err, strategy.ErrLastEnabled) {
		t.Fatalf("disabling the last strategy: %v", err)
	}
	if _, err := mgr.SetEnabled(ctx, strategy.ORBID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetEnabled(ctx, strategy.MomentumID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetEnabled(ctx, "nope", true); err == nil {
		t.Fatal("unknown strategy enabled")
	}
	if _, err := mgr.UpdateParams(ctx, strategy.ORBID, map[string]json.RawMessage{"range_minutes": json.RawMessage(`30`)}); err != nil {
		t.Fatal(err)
	}
	mgr2, err := strategy.NewManager(ctx, db.Strategies())
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(mgr2.Enabled()); got != "orb" {
		t.Errorf("enabled after restart %q", got)
	}
	if p := mgr2.Current().Params().(strategy.ORBParams); p.RangeMinutes != 30 {
		t.Errorf("orb params after restart %+v", p)
	}
	sel, err := mgr2.Select([]string{"orb", "momentum"})
	if err != nil || ids(sel) != "momentum,orb" {
		t.Errorf("select %q %v", ids(sel), err)
	}
	if _, err := mgr2.Select([]string{"x"}); err == nil {
		t.Error("unknown strategy selected")
	}
}

func ids(sts []strategy.Strategy) string {
	out := ""
	for i, s := range sts {
		if i > 0 {
			out += ","
		}
		out += s.ID()
	}
	return out
}

func TestSignalsIdempotentAndListed(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	mgr, _ := strategy.NewManager(ctx, db.Strategies())
	db.Market().EnsureSymbol(ctx, "AAPL")
	ev := strategy.Evaluation{Symbol: "AAPL", BarStart: time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC), Price: 250, Action: strategy.ActionEnterLong,
		Score: 0.7, Stop: 249, Target: 252, Indicators: map[string]float64{"rsi": 60}, Entry: []strategy.Check{{Name: "trend", Passed: true}}}
	sig, err := strategy.NewSignal(mgr.Current(), ev, "5Min", "iex", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	st := db.Strategies()
	if ok, err := st.SaveSignal(ctx, sig); !ok || err != nil {
		t.Fatalf("first save %v %v", ok, err)
	}
	if ok, _ := st.SaveSignal(ctx, sig); ok {
		t.Fatal("duplicate inserted")
	}
	got, err := st.ListSignals(ctx, "AAPL", time.Time{}, 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	g := got[0]
	if g.Price != 250 || g.Stop != 249 || g.Indicators["rsi"] != 60 || len(g.Reasons) != 1 || g.Status != "new" || !g.BarStart.Equal(ev.BarStart) {
		t.Errorf("%+v", g)
	}
	if none, _ := st.ListSignals(ctx, "MSFT", time.Time{}, 10); len(none) != 0 {
		t.Error("symbol filter broken")
	}
	if err := st.UpdateSignalStatus(ctx, g.ID, "rejected", "risk"); err != nil {
		t.Fatal(err)
	}
	if s, _ := st.SignalByUID(ctx, sig.UID); s.Status != "rejected" || s.StatusReason != "risk" {
		t.Errorf("%+v", s)
	}
}
