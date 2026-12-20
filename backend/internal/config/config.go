// Package config loads and validates application configuration from the
// environment, optionally seeded from a .env file. Real environment variables
// always win over .env values.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// Config is the validated application configuration.
type Config struct {
	Env      string // development | production | test
	Host     string
	Port     int
	LogLevel string // debug | info | warn | error

	DatabasePath string

	// APIToken protects state-changing API calls. Empty means all
	// state-changing calls are refused (fail closed).
	APIToken string

	OllamaBaseURL string
	OllamaModel   string

	AlpacaAPIKey    string
	AlpacaSecretKey string
	AlpacaDataFeed  string

	TradingMode               string
	SimulationStartingCapital int
	SimulationDurationDays    int
	LiveTradingEnabled        bool
}

// Addr returns host:port for the HTTP listener.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// Load reads an optional .env file (path may be empty to skip) and then the
// process environment, applies defaults and validates the result.
func Load(envFile string) (Config, error) {
	if envFile != "" {
		if err := godotenv.Load(envFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("load %s: %w", envFile, err)
		}
	}
	return FromLookup(os.LookupEnv)
}

// FromLookup builds a Config from a lookup function. It is the testable core
// of Load.
func FromLookup(lookup func(string) (string, bool)) (Config, error) {
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}

	var errs []error
	atoi := func(key, def string) int {
		v := get(key, def)
		n, err := strconv.Atoi(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be an integer, got %q", key, v))
		}
		return n
	}
	atob := func(key, def string) bool {
		v := get(key, def)
		b, err := strconv.ParseBool(v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false, got %q", key, v))
		}
		return b
	}

	c := Config{
		Env:                       get("APP_ENV", "development"),
		Host:                      get("APP_HOST", "127.0.0.1"),
		Port:                      atoi("APP_PORT", "8080"),
		LogLevel:                  strings.ToLower(get("LOG_LEVEL", "info")),
		DatabasePath:              get("DATABASE_PATH", "./data/microtrader.db"),
		APIToken:                  get("API_TOKEN", ""),
		OllamaBaseURL:             get("OLLAMA_BASE_URL", "http://localhost:11434"),
		OllamaModel:               get("OLLAMA_MODEL", ""),
		AlpacaAPIKey:              get("ALPACA_API_KEY", ""),
		AlpacaSecretKey:           get("ALPACA_SECRET_KEY", ""),
		AlpacaDataFeed:            get("ALPACA_DATA_FEED", "iex"),
		TradingMode:               get("TRADING_MODE", "simulation"),
		SimulationStartingCapital: atoi("SIMULATION_STARTING_CAPITAL", "1000"),
		SimulationDurationDays:    atoi("SIMULATION_DURATION_DAYS", "30"),
		LiveTradingEnabled:        atob("LIVE_TRADING_ENABLED", "false"),
	}

	errs = append(errs, c.validate()...)
	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration: %w", errors.Join(errs...))
	}
	return c, nil
}

func (c Config) validate() []error {
	var errs []error
	switch c.Env {
	case "development", "production", "test":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be development, production or test, got %q", c.Env))
	}
	if c.Port < 1 || c.Port > 65535 {
		errs = append(errs, fmt.Errorf("APP_PORT out of range: %d", c.Port))
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error, got %q", c.LogLevel))
	}
	if c.DatabasePath == "" {
		errs = append(errs, errors.New("DATABASE_PATH is required"))
	}
	// Hard safety rules: only simulation exists, and live trading can never be
	// switched on by configuration in the initial phases.
	if c.TradingMode != "simulation" {
		errs = append(errs, fmt.Errorf("TRADING_MODE must be simulation, got %q", c.TradingMode))
	}
	if c.LiveTradingEnabled {
		errs = append(errs, errors.New("LIVE_TRADING_ENABLED=true is not allowed; live trading is not implemented"))
	}
	if c.SimulationStartingCapital <= 0 {
		errs = append(errs, errors.New("SIMULATION_STARTING_CAPITAL must be positive"))
	}
	if c.SimulationDurationDays <= 0 {
		errs = append(errs, errors.New("SIMULATION_DURATION_DAYS must be positive"))
	}
	switch c.AlpacaDataFeed {
	case "iex", "sip":
	default:
		errs = append(errs, fmt.Errorf("ALPACA_DATA_FEED must be iex or sip, got %q", c.AlpacaDataFeed))
	}
	return errs
}
