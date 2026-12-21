package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestDefaults(t *testing.T) {
	c, err := FromLookup(lookupFrom(nil))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.Host != "127.0.0.1" || c.Port != 8080 {
		t.Errorf("want 127.0.0.1:8080, got %s", c.Addr())
	}
	if c.TradingMode != "simulation" || c.LiveTradingEnabled {
		t.Errorf("unsafe trading defaults: mode=%s live=%v", c.TradingMode, c.LiveTradingEnabled)
	}
	if c.SimulationStartingCapital != 1000 || c.SimulationDurationDays != 30 {
		t.Errorf("simulation defaults wrong: %+v", c)
	}
	if c.APIToken != "" {
		t.Errorf("token should default to empty")
	}
}

func TestOverrides(t *testing.T) {
	c, err := FromLookup(lookupFrom(map[string]string{
		"APP_PORT":      "9090",
		"API_TOKEN":     "  secret  ",
		"DATABASE_PATH": "/tmp/x.db",
		"LOG_LEVEL":     "DEBUG",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 9090 || c.APIToken != "secret" || c.DatabasePath != "/tmp/x.db" || c.LogLevel != "debug" {
		t.Errorf("overrides not applied: %+v", c)
	}
}

func TestRejectsUnsafeOrInvalid(t *testing.T) {
	cases := map[string]map[string]string{
		"live trading":          {"LIVE_TRADING_ENABLED": "true"},
		"non-sim mode":          {"TRADING_MODE": "live"},
		"bad port":              {"APP_PORT": "abc"},
		"port range":            {"APP_PORT": "70000"},
		"bad bool":              {"LIVE_TRADING_ENABLED": "maybe"},
		"bad env":               {"APP_ENV": "staging"},
		"bad feed":              {"ALPACA_DATA_FEED": "foo"},
		"zero capital":          {"SIMULATION_STARTING_CAPITAL": "0"},
		"bad log level":         {"LOG_LEVEL": "loud"},
		"paper no keys":         {"TRADING_MODE": "paper", "PAPER_BROKER_ENABLED": "true", "ALPACA_API_KEY": "", "ALPACA_SECRET_KEY": "", "APCA_API_KEY_ID": "", "APCA_API_SECRET_KEY": "", "ALPACA_API_KEY_ID": "", "ALPACA_API_SECRET_KEY": "", "ALPACA_SECRET": ""},
		"live mode with paper":  {"TRADING_MODE": "live", "PAPER_BROKER_ENABLED": "true", "ALPACA_API_KEY": "k", "ALPACA_SECRET_KEY": "s"},
		"live enabled in paper": {"TRADING_MODE": "paper", "LIVE_TRADING_ENABLED": "true", "ALPACA_API_KEY": "k", "ALPACA_SECRET_KEY": "s"},
		"live paper broker on":  {"TRADING_MODE": "live", "LIVE_TRADING_ENABLED": "true", "PAPER_BROKER_ENABLED": "true", "ALPACA_API_KEY": "k", "ALPACA_SECRET_KEY": "s"},
		"data cost negative":    {"MARKET_DATA_MONTHLY_COST": "-1"},
		"live cap zero":         {"LIVE_MAX_CAPITAL": "0"},
		"live cap huge":         {"LIVE_MAX_CAPITAL": "1000000"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := FromLookup(lookupFrom(env)); err == nil {
				t.Fatalf("expected error for %v", env)
			} else if !strings.Contains(err.Error(), "invalid configuration") {
				t.Fatalf("unexpected error text: %v", err)
			}
		})
	}
}

func TestMarketDefaults(t *testing.T) {
	c, err := FromLookup(lookupFrom(map[string]string{"MARKET_SYMBOLS": " spy, aapl ,SPY,,msft "}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.MarketSymbols, ",") != "SPY,AAPL,MSFT" {
		t.Errorf("symbols %v", c.MarketSymbols)
	}
	if c.AlpacaTradingURL != "https://paper-api.alpaca.markets" || c.MarketTimeframe != "5Min" || c.MarketSyncEnabled || c.AlpacaConfigured() {
		t.Errorf("unexpected defaults %+v", c)
	}
}

func TestRejectsUnsafeMarketConfig(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"live trading host":  {"ALPACA_TRADING_URL": "https://api.alpaca.markets"},
		"plain http remote":  {"ALPACA_DATA_URL": "http://data.alpaca.markets"},
		"bad symbol":         {"MARKET_SYMBOLS": "AAPL,$$$"},
		"bad timeframe":      {"MARKET_TIMEFRAME": "1Day"},
		"interval too short": {"MARKET_SYNC_INTERVAL_SECONDS": "1"},
		"empty symbols":      {"MARKET_SYMBOLS": " , "},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := FromLookup(lookupFrom(env)); err == nil {
				t.Fatalf("expected error for %v", env)
			}
		})
	}
	if _, err := FromLookup(lookupFrom(map[string]string{"ALPACA_DATA_URL": "http://127.0.0.1:9999"})); err != nil {
		t.Errorf("loopback http should be allowed: %v", err)
	}
}

func TestAIConfig(t *testing.T) {
	c, err := FromLookup(lookupFrom(nil))
	if err != nil || c.AIMode != "off" {
		t.Fatalf("no model should default to off: %v %v", c.AIMode, err)
	}
	c, err = FromLookup(lookupFrom(map[string]string{"OLLAMA_MODEL": "qwen3.6:27b"}))
	if err != nil || c.AIMode != "gate" || c.AIMinConfidence != 0.6 {
		t.Fatalf("model set should default to gate: %+v %v", c, err)
	}
	for name, env := range map[string]map[string]string{
		"cloud AI":           {"OLLAMA_BASE_URL": "https://api.example-ai.com"},
		"gate without model": {"AI_MODE": "gate"},
		"bad mode":           {"AI_MODE": "auto"},
		"bad confidence":     {"AI_MIN_CONFIDENCE": "2"},
	} {
		if _, err := FromLookup(lookupFrom(env)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestRiskAndSimDefaults(t *testing.T) {
	c, err := FromLookup(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	l := c.RiskLimits()
	if l.MaxOpenPositions != 2 || l.MaxExposure != 50000 || l.RiskPerTradeMax != 500 || l.DailyLossLimit != 1000 || l.MaxTradesPerDay != 3 {
		t.Fatalf("limits %+v", l)
	}
	if c.SimSlippageBps != 5 || !c.SimPartialFills || c.SimEODExitMinutes != 10 {
		t.Fatalf("sim %+v", c)
	}
	bad := map[string]string{"RISK_MAX_POSITION_VALUE": "900"}
	if _, err := FromLookup(func(k string) (string, bool) { v, ok := bad[k]; return v, ok }); err == nil {
		t.Fatal("position value above exposure accepted")
	}
}

func TestLoadEnvFileAliasesAndEmptyEnv(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("APCA_API_KEY_ID=kid\nAPCA_API_SECRET_KEY=sec\nALPACA_API_KEY=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "backend")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)                      // .env is one level up
	t.Setenv("ALPACA_SECRET_KEY", "") // empty shell variable must not hide the file
	c, err := Load(".env")
	if err != nil {
		t.Fatal(err)
	}
	if c.AlpacaAPIKey != "kid" || c.AlpacaSecretKey != "sec" || !c.AlpacaConfigured() {
		t.Fatalf("keys not loaded: configured=%v", c.AlpacaConfigured())
	}
	if EnvFileUsed == "" || len(EnvKeysFound) != 3 {
		t.Fatalf("diagnostics %q %v", EnvFileUsed, EnvKeysFound)
	}
}

func TestPaperBrokerSelection(t *testing.T) {
	cases := []struct {
		env    map[string]string
		active bool
	}{
		{map[string]string{}, false},
		{map[string]string{"TRADING_MODE": "paper"}, false},
		{map[string]string{"PAPER_BROKER_ENABLED": "true"}, false},
		{map[string]string{"TRADING_MODE": "paper", "PAPER_BROKER_ENABLED": "true", "ALPACA_API_KEY": "k", "ALPACA_SECRET_KEY": "s"}, true},
	}
	for _, tc := range cases {
		c, err := FromLookup(lookupFrom(tc.env))
		if err != nil {
			t.Fatalf("%v: %v", tc.env, err)
		}
		if c.PaperBrokerActive() != tc.active || c.LiveTradingEnabled {
			t.Errorf("%v: active=%v", tc.env, c.PaperBrokerActive())
		}
		if want := map[bool]string{true: "paper", false: "simulation"}[tc.active]; c.EffectiveTradingMode() != want {
			t.Errorf("%v: mode %s", tc.env, c.EffectiveTradingMode())
		}
	}
}

func TestOpsConfig(t *testing.T) {
	ok := map[string]string{"HEARTBEAT_URL": "https://hc-ping.com/abc", "HEARTBEAT_FAIL_URL": "https://hc-ping.com/abc/fail",
		"REMOTE_KILL_TOPIC": "mt-kill-7f3a9c2b1d", "REMOTE_KILL_SECRET": "correct-horse-1"}
	c, err := FromLookup(lookupFrom(ok))
	if err != nil {
		t.Fatal(err)
	}
	if c.HeartbeatInterval != 60 || c.RemoteKillServer != "https://ntfy.sh" || c.MinFreeDiskMB != 2048 {
		t.Fatalf("%+v", c)
	}
	bad := map[string]map[string]string{
		"http heartbeat":   {"HEARTBEAT_URL": "http://example.com/x"},
		"fail without url": {"HEARTBEAT_FAIL_URL": "https://hc-ping.com/abc/fail"},
		"interval":         {"HEARTBEAT_INTERVAL_SECONDS": "5"},
		"topic only":       {"REMOTE_KILL_TOPIC": "mt-kill-7f3a9c2b1d"},
		"secret only":      {"REMOTE_KILL_SECRET": "correct-horse-1"},
		"short topic":      {"REMOTE_KILL_TOPIC": "kill", "REMOTE_KILL_SECRET": "correct-horse-1"},
		"short secret":     {"REMOTE_KILL_TOPIC": "mt-kill-7f3a9c2b1d", "REMOTE_KILL_SECRET": "short"},
		"same as alerts":   {"REMOTE_KILL_TOPIC": "mt-kill-7f3a9c2b1d", "REMOTE_KILL_SECRET": "correct-horse-1", "ALERTS_NTFY_TOPIC": "mt-kill-7f3a9c2b1d"},
		"negative disk":    {"MIN_FREE_DISK_MB": "-1"},
	}
	for name, env := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := FromLookup(lookupFrom(env)); err == nil {
				t.Fatalf("expected error for %v", env)
			}
		})
	}
}

func TestLiveBrokerSelection(t *testing.T) {
	c, err := FromLookup(lookupFrom(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	if c.LiveBrokerActive() || c.LiveTradingEnabled || !c.LiveDryRun || c.LiveMaxCapital != 100 || c.EffectiveTradingMode() != "simulation" {
		t.Fatalf("live defaults: %+v", c)
	}
	c, err = FromLookup(lookupFrom(map[string]string{"TRADING_MODE": "live", "LIVE_TRADING_ENABLED": "true", "ALPACA_API_KEY": "k", "ALPACA_SECRET_KEY": "s"}))
	if err != nil {
		t.Fatal(err)
	}
	if !c.LiveBrokerActive() || c.PaperBrokerActive() || c.EffectiveTradingMode() != "live" || !c.LiveDryRun {
		t.Fatalf("live selection: %+v", c)
	}
}
