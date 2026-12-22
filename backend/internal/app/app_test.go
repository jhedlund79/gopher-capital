package app

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/jhedlund79/gopher-capital/backend/internal/config"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

// TestAppEndToEnd opens a real SQLite file, migrates it, and checks the
// health endpoint and the token guard through the fully wired handler.
func TestAppEndToEnd(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.FromLookup(func(k string) (string, bool) {
		switch k {
		case "DATABASE_PATH":
			return filepath.Join(t.TempDir(), "app.db"), true
		case "API_TOKEN":
			return "tok", true
		}
		return "", false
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
	a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || rr.Code != http.StatusOK {
		t.Fatalf("health: code=%d body=%s err=%v", rr.Code, rr.Body, err)
	}
	if body["database"] != "ok" || body["schema_version"] != float64(storage.LatestVersion()) || body["live_trading_enabled"] != false {
		t.Errorf("unexpected health body: %v", body)
	}

	// A denied state-changing request is written to the audit log.
	rr = httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/v1/settings", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("POST without token: %d", rr.Code)
	}
	var n int
	if err := a.db.QueryRow(`SELECT count(*) FROM audit_events WHERE category='security' AND action='auth_denied'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("auth_denied audit rows=%d err=%v", n, err)
	}
}
