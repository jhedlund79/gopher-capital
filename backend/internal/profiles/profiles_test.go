package profiles

import (
	"encoding/json"
	"testing"

	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/settings"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

var bounds = settings.Bounds{MaxExposure: DesignCapital, MaxSymbols: 50}

func TestProfilesRespectHardBounds(t *testing.T) {
	if len(All()) != 3 {
		t.Fatalf("want 3 profiles, got %d", len(All()))
	}
	for _, p := range All() {
		if err := p.Validate(bounds); err != nil {
			t.Errorf("%s invalid: %v", p.ID, err)
		}
		r := p.Risk
		if r.MaxExposureCents > DesignCapital || r.RiskPerTradeMaxCents > RiskPerTradeCap || r.DailyLossLimitCents > r.MaxExposureCents {
			t.Errorf("%s exceeds a hard bound: %+v", p.ID, r)
		}
		if p.Name == "" || p.Summary == "" || len(p.Highlights) == 0 {
			t.Errorf("%s lacks a description", p.ID)
		}
		// Every value round-trips through the strategy's own parser.
		back, err := strategy.MomentumParamsFromJSON(p.ParamsJSON())
		if err != nil || back != p.Params {
			t.Errorf("%s params do not round-trip: %v", p.ID, err)
		}
	}
}

func TestBalancedIsTheDefaults(t *testing.T) {
	b, _ := Get(Balanced)
	if b.Risk != settings.RiskFrom(risk.DefaultLimits()) || b.Params != strategy.DefaultMomentumParams() || len(b.ParamDelta) != 0 {
		t.Fatalf("balanced differs from defaults: %+v %+v %v", b.Risk, b.Params, b.ParamDelta)
	}
}

func TestProfilesAreOrderedByRisk(t *testing.T) {
	c, _ := Get(Conservative)
	b, _ := Get(Balanced)
	a, _ := Get(Aggressive)
	if !(c.Risk.MaxExposureCents < b.Risk.MaxExposureCents && b.Risk.MaxExposureCents < a.Risk.MaxExposureCents) {
		t.Error("exposure not increasing")
	}
	if !(c.Risk.RiskPerTradeMaxCents < b.Risk.RiskPerTradeMaxCents && a.Risk.RiskPerTradeMaxCents == RiskPerTradeCap) {
		t.Error("risk per trade not ordered or aggressive not at the cap")
	}
	if !(c.Params.RelVolMin > b.Params.RelVolMin && b.Params.RelVolMin > a.Params.RelVolMin) {
		t.Error("entry volume filter not stricter for conservative")
	}
	if !(c.Params.MomentumMin > b.Params.MomentumMin && b.Params.MomentumMin > a.Params.MomentumMin) {
		t.Error("momentum filter not ordered")
	}
	if c.ParamDelta["relvol_lookback"] != nil || c.ParamDelta["relvol_min"] != 2.0 {
		t.Errorf("unexpected delta %v", c.ParamDelta)
	}
}

func TestDetectAndPreview(t *testing.T) {
	a, _ := Get(Aggressive)
	if m := Detect(a.Risk, a.Params); m != (Match{Profile: Aggressive, Risk: Aggressive, Params: Aggressive}) {
		t.Fatalf("detect aggressive: %+v", m)
	}
	// Params that went through JSON (as from the database) still match.
	var p strategy.MomentumParams
	b, _ := json.Marshal(a.Params)
	_ = json.Unmarshal(b, &p)
	if Detect(a.Risk, p).Profile != Aggressive {
		t.Fatal("json round trip broke detection")
	}
	// A hand-edited value is Custom, and each half is reported.
	r := a.Risk
	r.MaxTradesPerDay = 4
	if m := Detect(r, a.Params); m.Profile != Custom || m.Risk != Custom || m.Params != Aggressive {
		t.Fatalf("hand edit: %+v", m)
	}
	if !Valid(Conservative) || Valid("yolo") || Valid(Custom) {
		t.Fatal("Valid")
	}
	if _, ok := Get("yolo"); ok {
		t.Fatal("unknown profile found")
	}

	bal, _ := Get(Balanced)
	if ch := bal.Preview(bal.Risk, bal.Params); len(ch) != 0 {
		t.Fatalf("no-op preview should be empty: %+v", ch)
	}
	ch := a.Preview(bal.Risk, bal.Params)
	got := map[string]Change{}
	for _, c := range ch {
		got[c.Section+"."+c.Key] = c
	}
	exp := got["risk.max_exposure_cents"]
	if !exp.Money || exp.From != float64(50000) || exp.To != float64(90000) {
		t.Fatalf("exposure change: %+v", exp)
	}
	if got["strategy.relvol_min"].To != 1.2 || got["strategy.ema_fast"].Key != "" {
		t.Fatalf("strategy changes: %+v", ch)
	}
	if len(ch) != 7+len(a.ParamDelta)-1 { // risk_per_trade_max is already 500
		t.Fatalf("change count %d: %+v", len(ch), ch)
	}
}
