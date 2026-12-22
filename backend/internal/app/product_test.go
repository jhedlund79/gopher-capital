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

func newTestApp(t *testing.T, extra map[string]string) *App {
	t.Helper()
	a, err := tryTestApp(t, extra)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func tryTestApp(t *testing.T, extra map[string]string) (*App, error) {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"DATABASE_PATH": filepath.Join(dir, "p.db"), "API_TOKEN": "tok", "BACKUP_DIR": filepath.Join(dir, "bk"),
		"ALERTS_DESKTOP": "false"}
	for k, v := range extra {
		env[k] = v
	}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { a.db.Close() })
	return a, nil
}

func call(t *testing.T, a *App, method, path, token, body string) (int, map[string]any, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	a.server.Handler.ServeHTTP(rr, r)
	var m map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &m)
	return rr.Code, m, rr.Body.String()
}

func TestProductEndpoints(t *testing.T) {
	a := newTestApp(t, nil)
	// No session yet.
	if code, _, _ := call(t, a, "GET", "/api/v1/performance", "", ""); code != http.StatusNotFound {
		t.Errorf("performance without session: %d", code)
	}
	if code, _, _ := call(t, a, "POST", "/api/v1/simulation/start", "tok", ""); code != http.StatusCreated {
		t.Fatal("start failed")
	}
	for _, p := range []string{"/api/v1/sessions", "/api/v1/performance", "/api/v1/reports/daily", "/api/v1/reports/final",
		"/api/v1/activity", "/api/v1/activity?category=simulation,risk&q=start", "/api/v1/settings", "/api/v1/alerts", "/api/v1/backups"} {
		if code, body, _ := call(t, a, "GET", p, "", ""); code != 200 {
			t.Errorf("%s: %d %v", p, code, body)
		}
	}
	_, body, _ := call(t, a, "GET", "/api/v1/activity?q=start", "", "")
	if items, _ := body["items"].([]any); len(items) == 0 {
		t.Errorf("activity missing the session start: %v", body)
	}
	if code, _, _ := call(t, a, "GET", "/api/v1/activity?category=bogus", "", ""); code != 400 {
		t.Errorf("bad category accepted")
	}
	code, _, csv := call(t, a, "GET", "/api/v1/export/trades.csv", "", "")
	if code != 200 || !strings.HasPrefix(csv, "id,symbol,qty") {
		t.Errorf("csv %d %q", code, csv)
	}
	code, _, csv = call(t, a, "GET", "/api/v1/export/tax.csv?year=2026", "", "")
	if code != 200 || !strings.HasPrefix(csv, "description,date_acquired,date_sold,proceeds") || !strings.Contains(csv, "TOTAL 0 sales") {
		t.Errorf("tax csv %d %q", code, csv)
	}
	if code, _, _ := call(t, a, "GET", "/api/v1/export/tax.csv?year=99", "", ""); code != 400 {
		t.Errorf("bad year accepted")
	}
	if code, _, _ := call(t, a, "GET", "/api/v1/trades/999/journal", "", ""); code != 404 {
		t.Errorf("journal of unknown trade: %d", code)
	}

	// Settings: token required, validation, applied to the engine.
	if code, _, _ := call(t, a, "PUT", "/api/v1/settings", "", `{"symbols":["MSFT"]}`); code != 401 {
		t.Errorf("settings without token: %d", code)
	}
	if code, _, _ := call(t, a, "PUT", "/api/v1/settings", "tok", `{"live_trading_enabled":true}`); code != 400 {
		t.Errorf("unknown field accepted: %d", code)
	}
	risk := `{"risk":{"max_open_positions":3,"max_exposure_cents":60000,"max_position_value_cents":30000,"risk_per_trade_min_cents":300,"risk_per_trade_max_cents":600,"daily_loss_limit_cents":1500,"max_trades_per_day":4}}`
	if code, body, _ := call(t, a, "PUT", "/api/v1/settings", "tok", risk); code != 200 {
		t.Fatalf("risk update: %d %v", code, body)
	}
	if l := a.engine.Limits(); l.MaxOpenPositions != 3 || l.DailyLossLimit != 1500 || l.MaxSignalAge == 0 {
		t.Errorf("engine limits not applied: %+v", l)
	}
	if code, _, _ := call(t, a, "PUT", "/api/v1/settings", "tok", `{"risk":{"max_open_positions":1,"max_exposure_cents":500000,"max_position_value_cents":1000,"risk_per_trade_min_cents":0,"risk_per_trade_max_cents":100,"daily_loss_limit_cents":100,"max_trades_per_day":1}}`); code != 422 {
		t.Errorf("leverage accepted: %d", code)
	}
	if code, _, _ := call(t, a, "PUT", "/api/v1/settings", "tok", `{"symbols":["msft","nvda"]}`); code != 200 || strings.Join(a.symbols(), ",") != "MSFT,NVDA" {
		t.Errorf("symbols not applied: %v", a.symbols())
	}
	if code, _, _ := call(t, a, "PUT", "/api/v1/settings", "tok", `{"ai":{"mode":"advisory","model":"m1","min_confidence":0.7}}`); code != 200 || a.analyzer.Model() != "m1" {
		t.Errorf("ai not applied")
	}
	if code, _, _ := call(t, a, "POST", "/api/v1/settings/reset", "tok", `{"sections":["symbols"]}`); code != 200 || a.symbols()[0] != "SPY" {
		t.Errorf("reset failed: %v", a.symbols())
	}
	_, body, _ = call(t, a, "GET", "/api/v1/settings", "", "")
	if ov, _ := body["overridden"].(map[string]any); ov["risk"] != true || ov["symbols"] != false || body["live_trading_enabled"] != false {
		t.Errorf("settings view %v", body)
	}

	// Alerts and backups.
	if code, body, _ := call(t, a, "POST", "/api/v1/alerts/test", "tok", ""); code != 200 || len(body["alerts"].([]any)) != 1 {
		t.Errorf("test alert: %d %v", code, body)
	}
	if code, body, _ := call(t, a, "POST", "/api/v1/backups", "tok", ""); code != 201 {
		t.Errorf("backup: %d %v", code, body)
	}
	_, body, _ = call(t, a, "GET", "/api/v1/backups", "", "")
	if list, _ := body["backups"].([]any); len(list) != 1 {
		t.Errorf("backups %v", body)
	}
	// Final report (interim while running).
	_, body, _ = call(t, a, "GET", "/api/v1/reports/final", "", "")
	rep, _ := body["report"].(map[string]any)
	if body["stored"] != false || rep["complete"] != false {
		t.Errorf("final %v", body)
	}
}
