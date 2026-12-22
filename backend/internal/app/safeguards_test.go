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

func newGuardApp(t *testing.T, extra map[string]string) (*App, func(method, path, token, body string) (int, map[string]any)) {
	t.Helper()
	env := map[string]string{"DATABASE_PATH": filepath.Join(t.TempDir(), "s.db"), "API_TOKEN": "tok"}
	for k, v := range extra {
		env[k] = v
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
	return a, func(method, path, token, body string) (int, map[string]any) {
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
}

func TestSafeguardsAPI(t *testing.T) {
	a, do := newGuardApp(t, nil)
	code, v := do(http.MethodGet, "/api/v1/safeguards", "", "")
	if code != 200 || v["broker"] != "simulator" || v["live_trading_enabled"] != false {
		t.Fatalf("%d %v", code, v)
	}
	if code, _ := do(http.MethodPost, "/api/v1/safeguards/kill-switch", "", `{"engaged":true}`); code != http.StatusUnauthorized {
		t.Fatalf("kill switch without token: %d", code)
	}
	code, k := do(http.MethodPost, "/api/v1/safeguards/kill-switch", "tok", `{"engaged":true,"reason":"test","source":"cli"}`)
	if code != 200 || k["engaged"] != true || k["source"] != "cli" {
		t.Fatalf("%d %v", code, k)
	}
	// Persisted: a guard check reads it from the database.
	ks, err := a.guards.KillSwitchState(context.Background())
	if err != nil || !ks.Engaged {
		t.Fatalf("%+v %v", ks, err)
	}
	if code, _ := do(http.MethodPost, "/api/v1/safeguards/kill-switch", "tok", `{"engaged":false}`); code != 200 {
		t.Fatal(code)
	}
	if code, _ := do(http.MethodPut, "/api/v1/safeguards/settings", "tok", `{"max_order_notional_cents":30000,"price_collar_bps":50,"max_quote_age_seconds":60,"enforce_settlement":true,"flatten_on_kill":false}`); code != 200 {
		t.Fatal(code)
	}
	if code, _ := do(http.MethodPut, "/api/v1/safeguards/settings", "tok", `{"price_collar_bps":0}`); code != 400 {
		t.Fatal(code)
	}
	if code, r := do(http.MethodPost, "/api/v1/safeguards/reconcile", "tok", ""); code != 200 || r["halted"] != false {
		t.Fatalf("%d %v", code, r)
	}
	code, rd := do(http.MethodGet, "/api/v1/safeguards/readiness", "", "")
	if code != 200 || rd["live_trading_allowed"] != false || len(rd["items"].([]any)) < 10 {
		t.Fatalf("%d %v", code, rd)
	}
}

func TestPaperModeNeedsBothSwitches(t *testing.T) {
	_, do := newGuardApp(t, map[string]string{"TRADING_MODE": "paper"})
	if _, h := do(http.MethodGet, "/api/v1/health", "", ""); h["trading_mode"] != "simulation" {
		t.Fatalf("%v", h)
	}
	a, do := newGuardApp(t, map[string]string{"TRADING_MODE": "paper", "PAPER_BROKER_ENABLED": "true",
		"ALPACA_API_KEY": "PKX", "ALPACA_SECRET_KEY": "sx"})
	if _, h := do(http.MethodGet, "/api/v1/health", "", ""); h["trading_mode"] != "paper" || h["live_trading_enabled"] != false {
		t.Fatalf("%v", h)
	}
	if a.paper == nil {
		t.Fatal("paper client not built")
	}
}
