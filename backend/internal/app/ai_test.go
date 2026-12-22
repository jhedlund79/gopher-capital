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

	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

func TestReviewSignalRecordsAnalysisAndVerdict(t *testing.T) {
	reply := `{"symbol":"AAPL","action":"HOLD","confidence":0.4,"reasoning":"Volume is fading.","risk_flags":["late session"],"suggested_holding_period":"none"}`
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			w.Write([]byte(`{"models":[{"name":"qwen-test:latest"}]}`))
			return
		}
		b, _ := json.Marshal(map[string]any{"model": "qwen-test", "message": map[string]string{"content": reply}, "done": true})
		w.Write(b)
	}))
	defer ollama.Close()

	env := map[string]string{
		"DATABASE_PATH": filepath.Join(t.TempDir(), "a.db"), "OLLAMA_BASE_URL": ollama.URL,
		"OLLAMA_MODEL": "qwen-test", "AI_MODE": "gate",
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
	ctx := context.Background()

	a.db.Market().EnsureSymbol(ctx, "AAPL")
	ev := strategy.Evaluation{Symbol: "AAPL", BarStart: time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC), Price: 250,
		Action: strategy.ActionEnterLong, Stop: 249, Target: 252, Indicators: map[string]float64{"rsi": 60}}
	sig, _ := strategy.NewSignal(a.strats.Current(), ev, "5Min", "iex", time.Now())
	if _, err := a.db.Strategies().SaveSignal(ctx, sig); err != nil {
		t.Fatal(err)
	}
	sess := market.Session{Date: "2026-12-18", Open: time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC), Close: time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)}
	a.onSignal(ctx, sig, ev, nil, sess)

	got, _ := a.db.Strategies().SignalByUID(ctx, sig.UID)
	if got.Status != "ai_reviewed" || !strings.HasPrefix(got.StatusReason, "AI recommends HOLD (0.40)") {
		t.Errorf("signal after review: %s %q", got.Status, got.StatusReason)
	}
	an, ok, _ := a.db.AI().AnalysisForSignal(ctx, sig.UID)
	if !ok || !an.Valid || an.Recommendation.Action != "HOLD" {
		t.Errorf("analysis %+v", an)
	}

	rr := httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/ai/status", nil))
	var st map[string]any
	json.Unmarshal(rr.Body.Bytes(), &st)
	if st["reachable"] != true || st["model_installed"] != true || st["mode"] != "gate" {
		t.Errorf("status %v", st)
	}
	rr = httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/ai/models/stats", nil))
	if rr.Code != 200 {
		t.Errorf("stats %d", rr.Code)
	}
}
