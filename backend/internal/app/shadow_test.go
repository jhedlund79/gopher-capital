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

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/events"
	"github.com/jhedlund79/gopher-capital/backend/internal/leaderboard"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/settings"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

func TestShadowModelsNeverTouchTheDecision(t *testing.T) {
	replies := map[string]string{
		"primary": `{"symbol":"AAPL","action":"HOLD","confidence":0.4,"reasoning":"Fading.","risk_flags":[],"suggested_holding_period":"none"}`,
		"fast:1b": `{"symbol":"AAPL","action":"BUY","confidence":0.9,"reasoning":"Strong.","risk_flags":[],"suggested_holding_period":"intraday"}`,
		"slow:7b": `{"symbol":"AAPL","action":"BUY","confidence":0.8,"reasoning":"Late.","risk_flags":[],"suggested_holding_period":"intraday"}`,
	}
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.Write([]byte(`{"models":[{"name":"primary"},{"name":"fast:1b"},{"name":"slow:7b"}]}`))
			return
		}
		var req struct{ Model string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Model == "slow:7b" {
			select { // longer than the 1s shadow timeout
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
				return
			}
		}
		b, _ := json.Marshal(map[string]any{"model": req.Model, "message": map[string]string{"content": replies[req.Model]}, "done": true})
		w.Write(b)
	}))
	defer ollama.Close()

	env := map[string]string{
		"DATABASE_PATH": filepath.Join(t.TempDir(), "a.db"), "OLLAMA_BASE_URL": ollama.URL,
		"OLLAMA_MODEL": "primary", "AI_MODE": "gate", "AI_TIMEOUT_SECONDS": "5",
	}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.db.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A 1s shadow timeout (the minimum AI_TIMEOUT_SECONDS is 5).
	o, _ := ai.NewOllama(ollama.URL, 5*time.Second)
	a.shadow = newShadowRunner(o, a.db.Shadow(), ai.Config{}, time.Second, a.analyzer.ShadowModels, a.bus, slog.New(slog.DiscardHandler))

	sub, _ := a.bus.Subscribe()
	defer sub.Close()
	rt := a.settings.Get().AI
	rt.ShadowModels = []string{"fast:1b", "slow:7b", "primary"}
	if _, _, err := a.settings.Update(ctx, settings.Patch{AI: &rt}); err != nil {
		t.Fatal(err)
	}
	if got := a.analyzer.ShadowModels(); len(got) != 2 {
		t.Fatalf("shadow models %v", got)
	}

	a.db.Market().EnsureSymbol(ctx, "AAPL")
	ev := strategy.Evaluation{Symbol: "AAPL", BarStart: time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC), Price: 250,
		Action: strategy.ActionEnterLong, Stop: 249, Target: 252, Indicators: map[string]float64{"rsi": 60}}
	sig, _ := strategy.NewSignal(a.strats.Current(), ev, "5Min", "iex", time.Now())
	if _, err := a.db.Strategies().SaveSignal(ctx, sig); err != nil {
		t.Fatal(err)
	}
	sess := market.Session{Date: "2026-12-18", Open: time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC), Close: time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)}
	start := time.Now()
	a.onSignal(ctx, sig, ev, nil, sess)
	if d := time.Since(start); d > 900*time.Millisecond {
		t.Fatalf("decision path took %v: shadow models must not run inline", d)
	}
	// The gate used the primary model only: HOLD vetoes the entry.
	got, _ := a.db.Strategies().SignalByUID(ctx, sig.UID)
	if got.Status != "ai_reviewed" || !strings.HasPrefix(got.StatusReason, "AI recommends HOLD") {
		t.Fatalf("signal %s %q", got.Status, got.StatusReason)
	}

	go a.shadow.Run(ctx)
	deadline := time.Now().Add(10 * time.Second)
	var shadows []ai.Analysis
	for len(shadows) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("shadow verdicts %+v", shadows)
		}
		time.Sleep(20 * time.Millisecond)
		shadows, _ = a.db.Shadow().ListAnalyses(ctx, "", 10)
	}
	byModel := map[string]ai.Analysis{}
	for _, s := range shadows {
		byModel[s.Model] = s
	}
	if f := byModel["fast:1b"]; !f.Valid || f.Recommendation.Action != "BUY" {
		t.Errorf("fast %+v", f)
	}
	if s := byModel["slow:7b"]; s.Valid || s.Error == "" {
		t.Errorf("slow model must time out and be recorded invalid: %+v", s)
	}
	// The decision store still holds only the primary analysis.
	if an, ok, _ := a.db.AI().AnalysisForSignal(ctx, sig.UID); !ok || an.Model != "primary" {
		t.Errorf("primary analysis %+v", an)
	}
	if list, _ := a.db.AI().ListAnalyses(ctx, "", 10); len(list) != 1 {
		t.Errorf("ai_analyses rows %d", len(list))
	}

	seen := map[events.Type]bool{}
	timeout := time.After(2 * time.Second)
	for !(seen[events.SettingsChanged] && seen[events.Signal] && seen[events.AIShadow]) {
		select {
		case ev := <-sub.C:
			seen[ev.Type] = true
			if ev.Type == events.SettingsChanged {
				b, _ := json.Marshal(ev.Data)
				if string(b) != `{"sections":["ai"]}` {
					t.Errorf("settings event %s", b)
				}
			}
		case <-timeout:
			t.Fatalf("events seen %v", seen)
		}
	}

	rr := httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/ai/leaderboard?days=7", nil))
	var board leaderboard.Board
	if err := json.Unmarshal(rr.Body.Bytes(), &board); err != nil || rr.Code != 200 {
		t.Fatalf("leaderboard %d %s", rr.Code, rr.Body)
	}
	if board.Signals != 1 || len(board.Models) != 3 || board.PrimaryModel != "primary" || len(board.Recent) != 1 || len(board.Recent[0].Verdicts) != 3 {
		t.Fatalf("board %+v", board)
	}
	for _, m := range board.Models {
		if m.Model == "fast:1b" && (m.AgreementN != 1 || *m.AgreementPct != 0 || m.Role != "shadow") {
			t.Errorf("fast row %+v", m)
		}
	}
}

func TestShadowSubmitNeverBlocks(t *testing.T) {
	r := newShadowRunner(nil, nil, ai.Config{}, time.Second, func() []string { return []string{"m"} }, nil, slog.New(slog.DiscardHandler))
	accepted := 0
	done := make(chan struct{})
	go func() {
		for range shadowQueueSize + 10 {
			if r.Submit(shadowJob{uid: "s"}) {
				accepted++
			}
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Submit blocked")
	}
	if accepted != shadowQueueSize || r.dropped.Load() != 10 {
		t.Fatalf("accepted %d dropped %d", accepted, r.dropped.Load())
	}
	none := newShadowRunner(nil, nil, ai.Config{}, time.Second, func() []string { return nil }, nil, slog.New(slog.DiscardHandler))
	if none.Submit(shadowJob{}) {
		t.Fatal("no shadow models configured: nothing to queue")
	}
}
