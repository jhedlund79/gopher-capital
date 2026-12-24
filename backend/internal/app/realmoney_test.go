package app

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestLiveLockedByDefault(t *testing.T) {
	a := newTestApp(t, nil)
	code, body, _ := call(t, a, "GET", "/api/v1/live", "", "")
	if code != 200 || body["active"] != false || body["dry_run"] != true || body["can_arm"] != false || body["limits"].(map[string]any)["strategy_cents"] != float64(100000) || body["limits"].(map[string]any)["manual_cents"] != float64(100000) {
		t.Fatalf("%d %v", code, body)
	}
	if code, _, _ := call(t, a, "POST", "/api/v1/live/arm", "", `{"phrase":"ARM LIVE TRADING WITH $100.00"}`); code != 401 {
		t.Fatalf("arm without token: %d", code)
	}
	code, body, _ = call(t, a, "POST", "/api/v1/live/arm", "tok", `{"phrase":"ARM LIVE TRADING WITH $100.00"}`)
	if code != 409 || !strings.Contains(body["error"].(string), "not configured") {
		t.Fatalf("arm while inactive: %d %v", code, body)
	}
	limits := `{"strategy_cents":50000,"manual_cents":25000}`
	if code, _, _ := call(t, a, "PUT", "/api/v1/live/limits", "", limits); code != 401 {
		t.Fatalf("limits without token: %d", code)
	}
	if code, _, _ := call(t, a, "PUT", "/api/v1/live/limits", "tok", `{"strategy_cents":50000}`); code != 400 {
		t.Fatalf("half the limits: %d", code)
	}
	code, body, _ = call(t, a, "PUT", "/api/v1/live/limits", "tok", limits)
	if code != 200 || body["phrase"] != "ARM LIVE TRADING WITH $500.00 AND $250.00 FOR MY OWN BUYS" || body["active"] != false {
		t.Fatalf("limits: %d %v", code, body)
	}
	buy := `{"request_id":"request-1","symbol":"KO","amount_cents":1000}`
	if code, _, _ := call(t, a, "POST", "/api/v1/live/buy", "", buy); code != 401 {
		t.Fatalf("buy without token: %d", code)
	}
	for _, path := range []string{"/api/v1/live/buy", "/api/v1/live/sell"} {
		if code, body, _ := call(t, a, "POST", path, "tok", buy); code != 409 || !strings.Contains(body["error"].(string), "not configured") {
			t.Fatalf("%s while inactive: %d %v", path, code, body)
		}
	}
	if a.paper != nil || a.cfg.EffectiveTradingMode() != "simulation" {
		t.Fatal("live client built in simulation mode")
	}
}

func TestLiveModeNeedsKeychainKeys(t *testing.T) {
	keychainRunner = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("exit status 44") }
	defer func() { keychainRunner = nil }()
	_, err := tryTestApp(t, map[string]string{"TRADING_MODE": "live", "LIVE_TRADING_ENABLED": "true", "ALPACA_API_KEY": "PKX", "ALPACA_SECRET_KEY": "s"})
	if err == nil || !strings.Contains(err.Error(), "Keychain") {
		t.Fatalf("want keychain error, got %v", err)
	}
}

func TestLiveModeStartsInDryRun(t *testing.T) {
	keychainRunner = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[4] == "key_id" {
			return []byte("AKLIVETEST\n"), nil
		}
		return []byte("secret\n"), nil
	}
	defer func() { keychainRunner = nil }()
	a, err := tryTestApp(t, map[string]string{"TRADING_MODE": "live", "LIVE_TRADING_ENABLED": "true", "ALPACA_API_KEY": "PKX", "ALPACA_SECRET_KEY": "s",
		"BROKER_TRADE_STREAM": "false"})
	if err != nil {
		t.Fatal(err)
	}
	if a.paper == nil || a.cfg.EffectiveTradingMode() != "live" || !a.live.Config().Active || !a.live.Config().DryRun {
		t.Fatalf("live wiring: %+v", a.live.Config())
	}
	if !a.engine.RealMoney() {
		t.Fatal("a retired strategy could trade real money")
	}
	// Dry run cannot be armed (nothing would be sent anyway).
	code, body, _ := call(t, a, "POST", "/api/v1/live/arm", "tok", `{"phrase":"ARM LIVE TRADING WITH $100.00"}`)
	if code != 409 || !strings.Contains(body["error"].(string), "LIVE_DRY_RUN") {
		t.Fatalf("arm in dry run: %d %v", code, body)
	}
	if !a.autopilotRealMoney() {
		t.Fatal("autopilot must need approval in live mode")
	}
}
