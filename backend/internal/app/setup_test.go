package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/api"
	"github.com/jhedlund79/gopher-capital/backend/internal/config"
)

func stepByID(t *testing.T, steps []api.SetupStep, id string) api.SetupStep {
	t.Helper()
	for _, s := range steps {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no step %q", id)
	return api.SetupStep{}
}

func TestSetupStepsFreshInstall(t *testing.T) {
	steps := setupSteps(setupFacts{AIMode: ai.ModeOff, OllamaErr: errors.New("connection refused"), Symbols: []string{"SPY"}})
	st := api.Summarize(steps, time.Now())
	if st.Complete || st.AllOK {
		t.Fatalf("fresh install reported complete: %+v", st)
	}
	if s := stepByID(t, steps, "market_data"); s.OK || !s.Skipped {
		t.Errorf("market_data should be skipped without keys: %+v", s)
	}
	if s := stepByID(t, steps, "ollama"); s.Required || s.OK {
		t.Errorf("ollama is only recommended while AI is off: %+v", s)
	}
	if s := stepByID(t, steps, "watchlist"); !s.OK || !strings.Contains(s.Message, "default") {
		t.Errorf("watchlist: %+v", s)
	}
}

func TestSetupStepsAllGood(t *testing.T) {
	steps := setupSteps(setupFacts{
		AlpacaKeys: true, CalendarOK: true, CalendarThrough: "2027-01-20", APIToken: true,
		AIMode: ai.ModeGate, Model: "qwen3:8b", Installed: []string{"qwen3:8b", "llama3:latest"},
		Symbols: []string{"SPY", "QQQ"}, SymbolsCustom: true, AlertsDesktop: true,
	})
	st := api.Summarize(steps, time.Now())
	if !st.Complete || !st.AllOK {
		for _, s := range steps {
			t.Logf("%+v", s)
		}
		t.Fatal("expected all steps OK")
	}
	if s := stepByID(t, steps, "ai_model"); !s.Required {
		t.Error("ai_model must be required while AI gates entries")
	}
}

func TestSetupStepsModelMissing(t *testing.T) {
	steps := setupSteps(setupFacts{AIMode: ai.ModeGate, Model: "llama3", Installed: []string{"qwen3:8b"}})
	if s := stepByID(t, steps, "ai_model"); s.OK || !strings.Contains(s.Message, "not installed") {
		t.Errorf("ai_model: %+v", s)
	}
	if !hasModel([]string{"llama3:latest"}, "llama3") {
		t.Error("llama3 should match llama3:latest")
	}
}

// TestSetupEndpointNoSecrets checks the wired endpoint never echoes key or
// token values.
func TestSetupEndpointNoSecrets(t *testing.T) {
	ctx := context.Background()
	secrets := map[string]string{
		"API_TOKEN": "tok-SECRET-123", "ALPACA_API_KEY": "PKSECRETKEYID", "ALPACA_SECRET_KEY": "SECRETSECRETvalue",
		// unreachable local endpoints keep the test offline
		"ALPACA_DATA_URL": "http://127.0.0.1:1", "OLLAMA_BASE_URL": "http://127.0.0.1:1",
	}
	cfg, err := config.FromLookup(func(k string) (string, bool) {
		if k == "DATABASE_PATH" {
			return filepath.Join(t.TempDir(), "app.db"), true
		}
		v, ok := secrets[k]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(ctx, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.db.Close() })
	rr := httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/setup/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rr.Code, rr.Body)
	}
	for k, v := range secrets {
		if strings.Contains(v, "127.0.0.1") {
			continue
		}
		if strings.Contains(rr.Body.String(), v) {
			t.Errorf("response leaks %s", k)
		}
	}
	var st api.SetupStatus
	if err := json.Unmarshal(rr.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Complete {
		t.Error("market data is unreachable, setup cannot be complete")
	}
	if s := stepByID(t, st.Steps, "alpaca_keys"); !s.OK {
		t.Errorf("alpaca_keys: %+v", s)
	}
	if s := stepByID(t, st.Steps, "market_data"); s.OK || s.Skipped {
		t.Errorf("market_data: %+v", s)
	}
}

func TestFrontendDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<title>Gopher Capital</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.FromLookup(func(k string) (string, bool) {
		switch k {
		case "DATABASE_PATH":
			return filepath.Join(t.TempDir(), "app.db"), true
		case "FRONTEND_DIR":
			return dir, true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.db.Close() })
	for path, want := range map[string]string{"/": "Gopher Capital", "/api/v1/health": `"status"`} {
		rr := httptest.NewRecorder()
		a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if !strings.Contains(rr.Body.String(), want) {
			t.Errorf("GET %s = %d %q", path, rr.Code, rr.Body)
		}
	}
	// A missing build is a startup error, not a silent blank page.
	cfg.FrontendDir = t.TempDir()
	cfg.DatabasePath = filepath.Join(t.TempDir(), "b.db")
	if _, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("expected error for FRONTEND_DIR without index.html")
	}
}
