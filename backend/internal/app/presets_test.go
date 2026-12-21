package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/config"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/profiles"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

func newPresetApp(t *testing.T) (*App, func(method, path, token, body string) (int, map[string]any)) {
	t.Helper()
	ctx := context.Background()
	env := map[string]string{"DATABASE_PATH": filepath.Join(t.TempDir(), "p.db"), "API_TOKEN": "tok"}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.btCancel(); a.backtests.Wait(); a.db.Close() })
	do := func(method, path, token, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rr := httptest.NewRecorder()
		a.server.Handler.ServeHTTP(rr, r)
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}
	return a, do
}

func TestProfilesAPI(t *testing.T) {
	a, do := newPresetApp(t)
	code, v := do(http.MethodGet, "/api/v1/profiles", "", "")
	match, _ := v["match"].(map[string]any)
	list, _ := v["profiles"].([]any)
	if code != 200 || match["profile"] != profiles.Balanced || len(list) != 3 {
		t.Fatalf("get: %d %v", code, v)
	}
	agg := list[2].(map[string]any)
	if agg["id"] != "aggressive" || agg["available"] != true || len(agg["preview"].([]any)) == 0 {
		t.Fatalf("aggressive view: %v", agg)
	}
	if code, _ := do(http.MethodPost, "/api/v1/profiles/aggressive/apply", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("apply without token: %d", code)
	}
	if code, _ := do(http.MethodPost, "/api/v1/profiles/yolo/apply", "tok", ""); code != http.StatusNotFound {
		t.Fatalf("unknown profile: %d", code)
	}
	code, v = do(http.MethodPost, "/api/v1/profiles/conservative/apply", "tok", "")
	if code != 200 || v["match"].(map[string]any)["profile"] != profiles.Conservative {
		t.Fatalf("apply: %d %v", code, v)
	}
	c, _ := profiles.Get(profiles.Conservative)
	if a.engine.Limits().MaxExposure != c.Risk.MaxExposureCents || a.settings.Get().Risk != c.Risk {
		t.Fatalf("risk not applied: %+v", a.engine.Limits())
	}
	if p := a.strats.Current().Params().(strategy.MomentumParams); p != c.Params {
		t.Fatalf("params not applied: %+v", p)
	}
	// A hand edit turns the match into Custom; previews show the way back.
	if _, err := a.strats.UpdateParams(context.Background(), strategy.MomentumID, map[string]json.RawMessage{"rsi_min": json.RawMessage("52")}); err != nil {
		t.Fatal(err)
	}
	_, v = do(http.MethodGet, "/api/v1/profiles", "", "")
	m := v["match"].(map[string]any)
	if m["profile"] != profiles.Custom || m["risk"] != profiles.Conservative || m["params"] != profiles.Custom {
		t.Fatalf("custom: %v", m)
	}
	// Applying a profile is audited.
	var n int
	if err := a.db.QueryRowContext(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'apply_profile'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit: %d %v", n, err)
	}
}

func TestStoredAIVerdicts(t *testing.T) {
	a, _ := newPresetApp(t)
	ctx := context.Background()
	now := time.Now().UTC()
	cur := a.strats.Current()
	if err := a.db.Market().EnsureSymbol(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	save := func(uid string, valid bool, action string, conf float64) {
		if uid != "" {
			sig := strategy.Signal{UID: uid, StrategyID: strategy.MomentumID, StrategyVersion: cur.Version(), ParamsHash: cur.ParamsHash(), Symbol: "SPY",
				Timeframe: "5Min", BarStart: now, GeneratedAt: now, Action: strategy.ActionEnterLong, Price: 50, Stop: 49, Target: 52, Feed: market.FeedIEX, Status: "new"}
			if _, err := a.db.Strategies().SaveSignal(ctx, sig); err != nil {
				t.Fatal(err)
			}
		}
		an := ai.Analysis{SignalUID: uid, Symbol: "SPY", Provider: "ollama", Model: "m", PromptVersion: "v", Valid: valid, CreatedAt: now}
		if valid {
			an.Recommendation = &ai.Recommendation{Symbol: "SPY", Action: action, Confidence: conf}
		}
		if _, err := a.db.AI().SaveAnalysis(ctx, an, "http://127.0.0.1:11434", "{}"); err != nil {
			t.Fatal(err)
		}
	}
	save("buy", true, ai.ActionBuy, 0.9)
	save("weak", true, ai.ActionBuy, 0.5)
	save("hold", true, "HOLD", 0.9)
	save("bad", false, "", 0)
	save("", true, ai.ActionBuy, 0.9) // not tied to a signal
	v, err := a.storedAIVerdicts(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 4 || !v["buy"].Allowed || v["weak"].Allowed || v["hold"].Allowed || v["bad"].Allowed {
		t.Fatalf("verdicts: %+v", v)
	}
	if v, _ := a.storedAIVerdicts(ctx, now.Add(-72*time.Hour), now.Add(-48*time.Hour)); len(v) != 0 {
		t.Fatalf("out of range: %+v", v)
	}
}

func TestCompareAPI(t *testing.T) {
	a, do := newPresetApp(t)
	ctx := context.Background()
	ms := a.db.Market()
	first := time.Date(2026, 11, 2, 14, 30, 0, 0, time.UTC)
	var sessions []market.Session
	var bars []market.Bar
	for d := 0; d < 21; d++ {
		day := first.AddDate(0, 0, d)
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			continue
		}
		sessions = append(sessions, market.Session{Date: day.Format(time.DateOnly), Open: day, Close: day.Add(390 * time.Minute)})
		for k := 0; k < 78; k++ {
			p := 50 + float64(k%5)*0.01
			bars = append(bars, market.Bar{Symbol: "SPY", Timeframe: "5Min", Start: day.Add(time.Duration(k) * 5 * time.Minute),
				Open: p, High: p + 0.02, Low: p - 0.02, Close: p, Volume: 1000, TradeCount: 10, VWAP: p, Feed: market.FeedIEX})
		}
	}
	if err := ms.ReplaceSessions(ctx, "2026-10-01", "2026-11-30", sessions, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := ms.EnsureSymbol(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if err := ms.SaveBars(ctx, bars, time.Now()); err != nil {
		t.Fatal(err)
	}
	if code, _ := do(http.MethodPost, "/api/v1/backtests", "tok", `{"symbols":["SPY"],"from":"2026-11-09","to":"2026-11-20","profile":"yolo"}`); code != http.StatusBadRequest {
		t.Fatalf("unknown profile: %d", code)
	}
	if code, _ := do(http.MethodPost, "/api/v1/backtests/cancel", "tok", ""); code != http.StatusConflict {
		t.Fatalf("cancel idle: %d", code)
	}
	body := `{"name":"presets","symbols":["SPY"],"from":"2026-11-09","to":"2026-11-20","variants":["conservative","Aggressive"],"oos_pct":30,"ai_compare":true}`
	if code, _ := do(http.MethodPost, "/api/v1/backtests/compare", "", body); code != http.StatusUnauthorized {
		t.Fatalf("compare without token: %d", code)
	}
	code, job := do(http.MethodPost, "/api/v1/backtests/compare", "tok", body)
	if code != http.StatusAccepted || job["kind"] != "compare" {
		t.Fatalf("compare: %d %v", code, job)
	}
	id, _ := job["id"].(string)
	deadline := time.Now().Add(60 * time.Second)
	for a.backtests.Current().Status != "done" {
		if cur := a.backtests.Current(); cur.Status == "failed" || time.Now().After(deadline) {
			t.Fatalf("comparison: %+v", cur)
		}
		time.Sleep(50 * time.Millisecond)
	}
	code, list := do(http.MethodGet, "/api/v1/backtests", "", "")
	if cmps, _ := list["comparisons"].([]any); code != 200 || len(cmps) != 1 || len(list["profiles"].([]any)) != 3 || len(list["runs"].([]any)) != 4 {
		t.Fatalf("list: %d %v", code, list)
	}
	code, c := do(http.MethodGet, "/api/v1/backtests/comparisons/"+id, "", "")
	rows, _ := c["rows"].([]any)
	split, _ := c["split"].(map[string]any)
	aiCmp, _ := c["ai"].(map[string]any)
	if code != 200 || len(rows) != 2 || split["in_sessions"] != float64(7) || split["out_sessions"] != float64(3) || aiCmp["available"] != false {
		t.Fatalf("get: %d %v", code, c)
	}
	lim := rows[1].(map[string]any)["out_of_sample"].(map[string]any)["limits"].(map[string]any)
	if lim["max_exposure_cents"] != float64(90000) || lim["fractional_shares"] != true {
		t.Fatalf("aggressive limits: %v", lim)
	}
	if code, _ := do(http.MethodGet, "/api/v1/backtests/comparisons/cmp_nope", "", ""); code != http.StatusNotFound {
		t.Fatalf("unknown comparison: %d", code)
	}
	if code, l := do(http.MethodGet, "/api/v1/backtests/comparisons", "", ""); code != 200 || len(l["comparisons"].([]any)) != 1 {
		t.Fatalf("comparisons: %d %v", code, l)
	}
}

// The protection variants switch exactly one rule on over the current
// settings, which keep both off.
func TestProtectionVariants(t *testing.T) {
	a, _ := newPresetApp(t)
	base := a.backtestConfig()
	if base.Limits.RisingStop || base.Limits.LimitSimilar {
		t.Fatalf("protection must be off by default: %+v", base.Limits)
	}
	for _, name := range []string{backtest.VariantRisingStop, backtest.VariantLimitSimilar} {
		got, label, err := a.backtestVariant(base, name)
		if err != nil || !strings.HasPrefix(label, "Current + ") {
			t.Fatalf("%s: %q %v", name, label, err)
		}
		want := base.Limits
		want.RisingStop, want.LimitSimilar = name == backtest.VariantRisingStop, name == backtest.VariantLimitSimilar
		if got.Limits != want || got.Limits.Validate() != nil {
			t.Errorf("%s limits = %+v, want %+v", name, got.Limits, want)
		}
	}
}

// Saving the protection section reaches the running engine.
func TestProtectionSettingsApply(t *testing.T) {
	a, do := newPresetApp(t)
	code, body := do("PUT", "/api/v1/settings", "tok", `{"protection":{"rising_stop":true,"rising_stop_start_r":1,"rising_stop_distance_r":1.5,"limit_similar":true,"max_correlation":0.8}}`)
	if code != 200 {
		t.Fatalf("put: %d %v", code, body)
	}
	if l := a.engine.Limits(); !l.RisingStop || l.RisingStopDistanceR != 1.5 || !l.LimitSimilar || l.MaxCorrelation != 0.8 {
		t.Fatalf("engine limits: %+v", l)
	}
	if code, body = do("PUT", "/api/v1/settings", "tok", `{"protection":{"rising_stop":true,"max_correlation":3}}`); code != 422 {
		t.Fatalf("bad values accepted: %d %v", code, body)
	}
}

// A restart keeps the time the rising stop was switched on.
func TestRisingStopSwitchTimeSurvivesRestart(t *testing.T) {
	env := map[string]string{"DATABASE_PATH": filepath.Join(t.TempDir(), "r.db")}
	a := newTestApp(t, env)
	if !a.engine.RisingSince().IsZero() {
		t.Fatal("never switched on")
	}
	if code, body, _ := call(t, a, "PUT", "/api/v1/settings", "tok", `{"protection":{"rising_stop":true,"rising_stop_start_r":1,"rising_stop_distance_r":1,"max_correlation":0.8}}`); code != 200 {
		t.Fatalf("put: %d %v", code, body)
	}
	since := a.engine.RisingSince()
	if since.IsZero() {
		t.Fatal("switch time not set")
	}
	b := newTestApp(t, env)
	if !b.engine.Limits().RisingStop || !b.engine.RisingSince().Equal(since) {
		t.Fatalf("after restart: %v, want %v", b.engine.RisingSince(), since)
	}
}
