package config

import (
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
		"live trading":  {"LIVE_TRADING_ENABLED": "true"},
		"non-sim mode":  {"TRADING_MODE": "live"},
		"bad port":      {"APP_PORT": "abc"},
		"port range":    {"APP_PORT": "70000"},
		"bad bool":      {"LIVE_TRADING_ENABLED": "maybe"},
		"bad env":       {"APP_ENV": "staging"},
		"bad feed":      {"ALPACA_DATA_FEED": "foo"},
		"zero capital":  {"SIMULATION_STARTING_CAPITAL": "0"},
		"bad log level": {"LOG_LEVEL": "loud"},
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
