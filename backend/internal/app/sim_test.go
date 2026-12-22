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

	"github.com/jhedlund79/gopher-capital/backend/internal/config"
)

func TestSimulationAPI(t *testing.T) {
	env := map[string]string{"DATABASE_PATH": filepath.Join(t.TempDir(), "s.db"), "API_TOKEN": "tok"}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.db.Close() })
	do := func(method, path, token string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader(""))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rr := httptest.NewRecorder()
		a.server.Handler.ServeHTTP(rr, r)
		var body map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &body)
		return rr.Code, body
	}

	if code, _ := do(http.MethodPost, "/api/v1/simulation/start", ""); code != http.StatusUnauthorized {
		t.Fatalf("start without token: %d", code)
	}
	code, body := do(http.MethodPost, "/api/v1/simulation/start", "tok")
	if code != http.StatusCreated {
		t.Fatalf("start: %d %v", code, body)
	}
	if code, _ := do(http.MethodPost, "/api/v1/simulation/start", "tok"); code != http.StatusConflict {
		t.Fatalf("second start: %d", code)
	}
	code, body = do(http.MethodGet, "/api/v1/simulation", "")
	acct, _ := body["account"].(map[string]any)
	if code != 200 || acct["cash_cents"] != float64(100000) {
		t.Fatalf("status: %d %v", code, body)
	}
	for _, p := range []string{"/api/v1/account", "/api/v1/portfolio", "/api/v1/positions", "/api/v1/orders",
		"/api/v1/trades", "/api/v1/risk", "/api/v1/risk/events"} {
		if code, body := do(http.MethodGet, p, ""); code != 200 {
			t.Errorf("%s: %d %v", p, code, body)
		}
	}
	if code, _ := do(http.MethodPost, "/api/v1/simulation/pause", "tok"); code != 200 {
		t.Fatalf("pause: %d", code)
	}
	if code, _ := do(http.MethodPost, "/api/v1/simulation/stop", "tok"); code != 200 {
		t.Fatalf("stop: %d", code)
	}
	if code, _ := do(http.MethodPost, "/api/v1/simulation/pause", "tok"); code != http.StatusNotFound {
		t.Fatalf("pause without session: %d", code)
	}
}
