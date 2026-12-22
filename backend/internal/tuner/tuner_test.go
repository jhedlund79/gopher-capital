package tuner

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/profiles"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

func history() candidates.History {
	return candidates.History{From: "2026-01-02", To: "2026-06-30", Symbols: []string{"SPY"},
		Strategies: map[string]map[string]any{
			strategy.MomentumID: FieldMap(strategy.DefaultMomentumParams()),
			strategy.ORBID:      FieldMap(strategy.DefaultORBParams()),
		}}
}

func TestBoundsCoverPresetsAndDefaults(t *testing.T) {
	for _, id := range profiles.IDs {
		p, _ := profiles.Get(id)
		fm := FieldMap(p.Params)
		for k, b := range Bounds(strategy.MomentumID) {
			n, _ := Number(fm[k])
			if !b.Contains(n) {
				t.Errorf("%s preset %s=%v outside %v..%v", id, k, n, b.Min, b.Max)
			}
		}
	}
	orb := FieldMap(strategy.DefaultORBParams())
	for k, b := range Bounds(strategy.ORBID) {
		n, _ := Number(orb[k])
		if !b.Contains(n) {
			t.Errorf("orb default %s=%v outside range", k, n)
		}
	}
}

func TestBoundsNeverIncludeRiskOrSafetyKeys(t *testing.T) {
	forbidden := []string{"exit_minutes_before_close", "min_price", "require_above_vwap", "stop_mode", "max_exposure_cents",
		"risk_per_trade_max_cents", "daily_loss_limit_cents", "max_open_positions"}
	for id, bs := range AllBounds() {
		for _, k := range forbidden {
			if _, ok := bs[k]; ok {
				t.Errorf("%s: %s must not be tunable", id, k)
			}
		}
	}
}

func TestCheck(t *testing.T) {
	cur := FieldMap(strategy.DefaultMomentumParams())
	cases := []struct {
		name string
		next map[string]any
		want string
	}{
		{"ok", map[string]any{"rsi_min": 52.0}, ""},
		{"no change", map[string]any{"rsi_min": 50.0}, "no parameter changes"},
		{"out of bounds", map[string]any{"rsi_min": 40.0}, "outside"},
		{"step too big", map[string]any{"stop_atr": 2.0}, "more than"},
		{"not tunable", map[string]any{"exit_minutes_before_close": 5.0}, "not tunable"},
		{"unknown", map[string]any{"max_exposure_cents": 1.0}, "unknown parameter"},
		{"int not whole", map[string]any{"ema_fast": 9.5}, "outside"},
		{"not a number", map[string]any{"rsi_min": "52"}, "number"},
	}
	for _, c := range cases {
		err := Check(strategy.MomentumID, cur, c.next, DefaultStep)
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	// Strategy validation still applies (rsi_min must stay below rsi_max).
	cur["rsi_max"] = 68.0
	cur["rsi_min"] = 55.0
	if err := Check(strategy.MomentumID, cur, map[string]any{"rsi_max": 70.0}, 1); err != nil {
		t.Fatalf("valid: %v", err)
	}
	if err := Check("nope", cur, map[string]any{"x": 1.0}, DefaultStep); err == nil {
		t.Fatal("unknown strategy accepted")
	}
}

func TestSearchProposesValidDistinctCandidates(t *testing.T) {
	s := &Search{Now: func() time.Time { return time.Date(2026, 7, 1, 21, 0, 0, 0, time.UTC) }}
	h := history()
	got, err := s.Propose(context.Background(), h, 16)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 16 {
		t.Fatalf("got %d candidates", len(got))
	}
	seen := map[string]bool{}
	for _, c := range got {
		if c.Source != SearchName || c.Kind != candidates.KindParams {
			t.Fatalf("bad candidate %+v", c)
		}
		if err := Check(c.StrategyID, h.Strategies[c.StrategyID], c.Params, DefaultStep); err != nil {
			t.Fatalf("%s invalid: %v", c.ID, err)
		}
		k := Key(c.StrategyID, c.Params)
		if seen[k] {
			t.Fatalf("duplicate %s", k)
		}
		seen[k] = true
	}
	again, _ := s.Propose(context.Background(), h, 16)
	for i := range got {
		if Key(got[i].StrategyID, got[i].Params) != Key(again[i].StrategyID, again[i].Params) {
			t.Fatal("search is not deterministic for the same day")
		}
	}
}

func TestSearchSkipsUntunableStrategies(t *testing.T) {
	h := candidates.History{Strategies: map[string]map[string]any{"rules:x": {"a": 1.0}}}
	got, err := (&Search{}).Propose(context.Background(), h, 5)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v %v", got, err)
	}
}

type fakeChat struct {
	content string
	err     error
	prompt  string
}

func (f *fakeChat) Chat(_ context.Context, _ string, req ai.ChatRequest) (ai.ChatResult, error) {
	f.prompt = req.User
	return ai.ChatResult{Content: f.content}, f.err
}

func TestAISourceValidatesSuggestions(t *testing.T) {
	fc := &fakeChat{content: `{"candidates":[
		{"strategy_id":"momentum","params":{"rsi_min":52,"relvol_min":1.6},"rationale":"slightly stricter"},
		{"strategy_id":"momentum","params":{"daily_loss_limit_cents":100000},"rationale":"bigger risk"},
		{"strategy_id":"momentum","params":{"rsi_min":30},"rationale":"way out"},
		{"strategy_id":"evil","params":{"x":1},"rationale":"?"}]}`}
	s := &AISource{Chat: fc, Model: func() string { return "llama3" }}
	got, err := s.Propose(context.Background(), history(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Source != AIName || got[0].Model != "llama3" || got[0].Params["rsi_min"] != 52.0 {
		t.Fatalf("got %+v", got)
	}
	if !strings.Contains(fc.prompt, "rsi_min") || strings.Contains(strings.ToLower(fc.prompt), "key") && strings.Contains(fc.prompt, "APCA") {
		t.Fatalf("prompt: %s", fc.prompt)
	}
}

func TestAISourceFailsSafe(t *testing.T) {
	for _, fc := range []*fakeChat{{content: "not json"}, {err: errors.New("down")}, {content: `{"candidates":[]}`}} {
		got, err := (&AISource{Chat: fc, Model: func() string { return "m" }}).Propose(context.Background(), history(), 3)
		if len(got) != 0 || err == nil {
			t.Fatalf("got %v %v", got, err)
		}
	}
	got, err := (&AISource{Chat: &fakeChat{}, Model: func() string { return "" }}).Propose(context.Background(), history(), 3)
	if len(got) != 0 || err != nil {
		t.Fatal("no model must mean no candidates and no error")
	}
}
