// Package config loads and validates application configuration from the
// environment, optionally seeded from a .env file. Real environment variables
// always win over .env values.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/joho/godotenv"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/mail"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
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
	// DashboardAutoToken lets the local dashboard fetch APIToken itself.
	DashboardAutoToken bool
	// APIReadAuth makes reads need the token too (D-056; default off).
	APIReadAuth bool

	OllamaBaseURL   string
	OllamaModel     string
	OllamaNumCtx    int
	AIMode          string  // off | advisory | gate
	AIMinConfidence float64 // gate threshold
	AITimeout       int     // seconds per model call

	AlpacaAPIKey    string
	AlpacaSecretKey string
	AlpacaDataFeed  string
	// AccountType is the brokerage account type the app plans to trade
	// in: cash (default) or margin (D-049).
	AccountType string
	// AlpacaHistoryFeed is the feed for history downloads and backtests.
	AlpacaHistoryFeed string
	AlpacaDataURL     string
	AlpacaTradingURL  string // paper host only; used for assets and the calendar (GET only)

	MarketSymbols      []string // scan universe
	MarketTimeframe    string
	MarketSyncEnabled  bool // background polling of Alpaca while the market is open
	MarketSyncInterval int  // seconds between polls

	TradingMode string // simulation | paper | live
	// PaperBrokerEnabled routes orders to the Alpaca PAPER account (never
	// live) when TradingMode is also "paper". Off by default.
	PaperBrokerEnabled bool
	// PaperBrokerStops keeps a protective stop order resting at the
	// broker for every open position (D-044). Default on.
	PaperBrokerStops bool
	// PaperTradeStream listens to Alpaca's trade_updates stream so fills
	// are booked within a second instead of at the next minute (D-053).
	PaperTradeStream          bool
	SimulationStartingCapital int
	SimulationDurationDays    int
	// LiveTradingEnabled allows the locked live broker (D-057). It is only
	// valid together with TRADING_MODE=live, and even then real orders
	// need Jason to arm live trading; nothing in the app sets it.
	LiveTradingEnabled bool
	// LiveMaxCapitalIgnored is a LIVE_MAX_CAPITAL still set in .env. The
	// real-money limits moved to Settings (D-072); startup says so.
	LiveMaxCapitalIgnored string
	// MarketDataMonthlyCost (dollars) is the market-data subscription the
	// profit check charges against results. Real money needs the paid SIP
	// feed, so the default is its price even while paper trading on IEX.
	MarketDataMonthlyCost float64
	// LiveDryRun (default true) runs against the live account but sends
	// no order: each one is logged and recorded as "dry run: not sent".
	LiveDryRun bool
	// LiveKeychainService is the macOS Keychain service holding the live
	// API key id (account "key_id") and secret (account "secret").
	LiveKeychainService string

	// Monthly investing (D-077) has its own Alpaca account, apart from the
	// trading strategy's: off, paper or live. Live also needs keys in the
	// Keychain, AutoinvestDryRun=false and Jason's arming.
	AutoinvestMode            string
	AutoinvestDryRun          bool
	AutoinvestPaperKeyID      string
	AutoinvestPaperSecretKey  string
	AutoinvestKeychainService string

	// Risk limits (dollars unless noted; PROJECT.md §6 defaults).
	RiskMaxOpenPositions int
	RiskMaxExposure      float64
	RiskMaxPositionValue float64
	RiskPerTradeMin      float64
	RiskPerTradeMax      float64
	RiskDailyLossLimit   float64
	RiskMaxTradesPerDay  int

	// Simulated execution model (D-025).
	SimSlippageBps float64
	// SimSlippageAuto raises the slippage used by backtests and the
	// autopilot to what real Alpaca paper fills show, once there are
	// enough of them. It never lowers it (D-048).
	SimSlippageAuto bool
	SimCommission   float64 // dollars per order
	SimSellFeeBps   float64
	SimPartialFills bool
	// SimFractionalShares allows fractional-share positions (D-028).
	SimFractionalShares  bool
	SimFallbackSpreadBps float64
	SimEODExitMinutes    int

	// Alerts (dashboard Settings can override these).
	AlertsDesktop    bool   // macOS notifications on this computer
	AlertsNtfyServer string // e.g. https://ntfy.sh (opt-in)
	AlertsNtfyTopic  string
	// Email carries the daily summary (D-083); off unless its three EMAIL_*
	// values are set.
	Email mail.Config

	// BackupDir receives a nightly copy of the database ("" disables).
	BackupDir string
	// BackupKeep is how many nightly backups to keep.
	BackupKeep int
	// BackupOffsiteDir receives a copy of every backup on another disk or
	// a synced folder (iCloud Drive, external drive); "" disables.
	BackupOffsiteDir  string
	BackupOffsiteKeep int

	// LogRotateDir holds the launchd log files to rotate ("" = none; set
	// by the launchd agent). Files over LogMaxMB are gzipped, LogKeep kept.
	LogRotateDir string
	LogMaxMB     int
	LogKeep      int

	// ScreenerEnabled turns the daily pre-market screener on by default.
	ScreenerEnabled bool
	// ScreenerMaxPicks is how many extra symbols the screener may add a day.
	ScreenerMaxPicks int
	// FrontendDir, when set, makes the server also serve the built
	// dashboard (frontend/dist) on the same address: single-process
	// production mode used by the launchd agent. "" serves the API only.
	FrontendDir string

	// Unattended operation (dead-man's switch, phone kill switch).
	// HeartbeatURL is pinged every HeartbeatInterval seconds while the app
	// is healthy (healthchecks.io style). HeartbeatFailURL, if set, is
	// pinged while unhealthy; otherwise pings stop so the service alerts.
	HeartbeatURL      string
	HeartbeatFailURL  string
	HeartbeatInterval int
	// RemoteKill* let a message on a private ntfy topic ENGAGE the kill
	// switch from a phone ("kill <secret>" or "flatten <secret>"). It can
	// never release it.
	RemoteKillServer string
	RemoteKillTopic  string
	RemoteKillSecret string
	// MinFreeDiskMB: below this, the self-check reports a problem.
	MinFreeDiskMB int
}

// RiskLimits converts the configured limits to risk.Limits.
func (c Config) RiskLimits() risk.Limits {
	l := risk.DefaultLimits()
	l.MaxOpenPositions = c.RiskMaxOpenPositions
	l.MaxExposure = money.Nearest(c.RiskMaxExposure)
	l.MaxPositionValue = money.Nearest(c.RiskMaxPositionValue)
	l.RiskPerTradeMin = money.Nearest(c.RiskPerTradeMin)
	l.RiskPerTradeMax = money.Nearest(c.RiskPerTradeMax)
	l.DailyLossLimit = money.Nearest(c.RiskDailyLossLimit)
	l.MaxTradesPerDay = c.RiskMaxTradesPerDay
	l.FractionalShares = c.SimFractionalShares
	return l
}

// Addr returns host:port for the HTTP listener.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// EnvFileUsed is the .env file Load actually read ("" if none). It is for
// diagnostics only (never print its contents: it holds secrets).
var EnvFileUsed string

// EnvKeysFound lists the variable names (not values) found in that file.
var EnvKeysFound []string

// Load reads an optional .env file (path may be empty to skip) and then the
// process environment, applies defaults and validates the result. A
// non-empty process environment variable wins over the file; an empty one
// does not hide the file's value. A relative envFile that does not exist is
// also looked for one directory up, so commands work from backend/ too.
func Load(envFile string) (Config, error) {
	file := map[string]string{}
	EnvFileUsed, EnvKeysFound = "", nil
	if envFile != "" {
		candidates := []string{envFile}
		if !filepath.IsAbs(envFile) {
			candidates = append(candidates, filepath.Join("..", envFile))
		}
		for _, c := range candidates {
			m, err := godotenv.Read(c)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return Config{}, fmt.Errorf("load %s: %w", c, err)
			}
			file = m
			if abs, err := filepath.Abs(c); err == nil {
				c = abs
			}
			EnvFileUsed = c
			for k := range m {
				EnvKeysFound = append(EnvKeysFound, k)
			}
			sort.Strings(EnvKeysFound)
			break
		}
	}
	return FromLookup(func(k string) (string, bool) {
		if v, ok := os.LookupEnv(k); ok && strings.TrimSpace(v) != "" {
			return v, true
		}
		v, ok := file[k]
		return v, ok
	})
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
	atof := func(key, def string) float64 {
		v := get(key, def)
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be a number, got %q", key, v))
		}
		return f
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
		Env:                get("APP_ENV", "development"),
		Host:               get("APP_HOST", "127.0.0.1"),
		Port:               atoi("APP_PORT", "8080"),
		LogLevel:           strings.ToLower(get("LOG_LEVEL", "info")),
		DatabasePath:       get("DATABASE_PATH", "./data/gopher-capital.db"),
		APIToken:           get("API_TOKEN", ""),
		DashboardAutoToken: atob("DASHBOARD_AUTO_TOKEN", "true"),
		APIReadAuth:        atob("API_READ_AUTH", "false"),
		OllamaBaseURL:      get("OLLAMA_BASE_URL", "http://localhost:11434"),
		OllamaModel:        get("OLLAMA_MODEL", ""),
		OllamaNumCtx:       atoi("OLLAMA_NUM_CTX", "8192"),
		AIMinConfidence:    atof("AI_MIN_CONFIDENCE", "0.6"),
		AITimeout:          atoi("AI_TIMEOUT_SECONDS", "90"),
		// Alpaca's own docs and SDKs name these APCA_API_KEY_ID and
		// APCA_API_SECRET_KEY; both spellings are accepted.
		AlpacaAPIKey:              get("ALPACA_API_KEY", get("APCA_API_KEY_ID", get("ALPACA_API_KEY_ID", ""))),
		AlpacaSecretKey:           get("ALPACA_SECRET_KEY", get("APCA_API_SECRET_KEY", get("ALPACA_API_SECRET_KEY", get("ALPACA_SECRET", "")))),
		AlpacaDataFeed:            get("ALPACA_DATA_FEED", "iex"),
		AccountType:               strings.ToLower(get("ACCOUNT_TYPE", "cash")),
		AlpacaHistoryFeed:         get("ALPACA_HISTORY_FEED", "sip"),
		AlpacaDataURL:             strings.TrimRight(get("ALPACA_DATA_URL", "https://data.alpaca.markets"), "/"),
		AlpacaTradingURL:          strings.TrimRight(get("ALPACA_TRADING_URL", "https://paper-api.alpaca.markets"), "/"),
		MarketSymbols:             splitSymbols(get("MARKET_SYMBOLS", DefaultMarketSymbols)),
		MarketTimeframe:           get("MARKET_TIMEFRAME", "5Min"),
		MarketSyncEnabled:         atob("MARKET_SYNC_ENABLED", "false"),
		MarketSyncInterval:        atoi("MARKET_SYNC_INTERVAL_SECONDS", "60"),
		TradingMode:               get("TRADING_MODE", "simulation"),
		SimulationStartingCapital: atoi("SIMULATION_STARTING_CAPITAL", "1000"),
		SimulationDurationDays:    atoi("SIMULATION_DURATION_DAYS", "30"),
		LiveTradingEnabled:        atob("LIVE_TRADING_ENABLED", "false"),
		MarketDataMonthlyCost:     atof("MARKET_DATA_MONTHLY_COST", "99"),
		LiveMaxCapitalIgnored:     get("LIVE_MAX_CAPITAL", ""),
		LiveDryRun:                atob("LIVE_DRY_RUN", "true"),
		LiveKeychainService:       get("LIVE_KEYCHAIN_SERVICE", "gopher-capital-alpaca-live"),
		AutoinvestMode:            get("AUTOINVEST_MODE", "off"),
		AutoinvestDryRun:          atob("AUTOINVEST_DRY_RUN", "true"),
		AutoinvestPaperKeyID:      get("AUTOINVEST_PAPER_KEY_ID", ""),
		AutoinvestPaperSecretKey:  get("AUTOINVEST_PAPER_SECRET_KEY", ""),
		AutoinvestKeychainService: get("AUTOINVEST_KEYCHAIN_SERVICE", "gopher-capital-autoinvest-live"),
		PaperBrokerEnabled:        atob("PAPER_BROKER_ENABLED", "false"),
		PaperBrokerStops:          atob("BROKER_PROTECTIVE_STOPS", "true"),
		PaperTradeStream:          atob("BROKER_TRADE_STREAM", "true"),
		RiskMaxOpenPositions:      atoi("RISK_MAX_OPEN_POSITIONS", "2"),
		RiskMaxExposure:           atof("RISK_MAX_EXPOSURE", "500"),
		RiskMaxPositionValue:      atof("RISK_MAX_POSITION_VALUE", "250"),
		RiskPerTradeMin:           atof("RISK_PER_TRADE_MIN", "3"),
		RiskPerTradeMax:           atof("RISK_PER_TRADE_MAX", "5"),
		RiskDailyLossLimit:        atof("RISK_DAILY_LOSS_LIMIT", "10"),
		RiskMaxTradesPerDay:       atoi("RISK_MAX_TRADES_PER_DAY", "3"),
		SimSlippageBps:            atof("SIM_SLIPPAGE_BPS", "5"),
		SimSlippageAuto:           atob("SIM_SLIPPAGE_AUTO", "true"),
		SimCommission:             atof("SIM_COMMISSION", "0"),
		SimSellFeeBps:             atof("SIM_SELL_FEE_BPS", "0.3"),
		SimPartialFills:           atob("SIM_PARTIAL_FILLS", "true"),
		SimFractionalShares:       atob("SIM_FRACTIONAL_SHARES", "true"),
		SimFallbackSpreadBps:      atof("SIM_FALLBACK_SPREAD_BPS", "20"),
		SimEODExitMinutes:         atoi("SIM_EOD_EXIT_MINUTES", "10"),
		AlertsDesktop:             atob("ALERTS_DESKTOP", "true"),
		AlertsNtfyServer:          strings.TrimRight(get("ALERTS_NTFY_SERVER", "https://ntfy.sh"), "/"),
		AlertsNtfyTopic:           get("ALERTS_NTFY_TOPIC", ""),
		Email: mail.Config{Server: get("EMAIL_SERVER", "smtp.gmail.com:465"), User: get("EMAIL_USER", ""), To: get("EMAIL_TO", ""),
			// Google shows an app password in four groups.
			Password: strings.ReplaceAll(get("EMAIL_APP_PASSWORD", ""), " ", "")},
		BackupDir:         get("BACKUP_DIR", "./data/backups"),
		BackupKeep:        atoi("BACKUP_KEEP", "14"),
		BackupOffsiteDir:  get("BACKUP_OFFSITE_DIR", ""),
		BackupOffsiteKeep: atoi("BACKUP_OFFSITE_KEEP", "30"),
		LogRotateDir:      get("LOG_ROTATE_DIR", ""),
		LogMaxMB:          atoi("LOG_MAX_MB", "50"),
		LogKeep:           atoi("LOG_KEEP", "5"),
		ScreenerEnabled:   atob("SCREENER_ENABLED", "true"),
		ScreenerMaxPicks:  atoi("SCREENER_MAX_PICKS", "10"),
		FrontendDir:       get("FRONTEND_DIR", ""),
		HeartbeatURL:      get("HEARTBEAT_URL", ""),
		HeartbeatFailURL:  get("HEARTBEAT_FAIL_URL", ""),
		HeartbeatInterval: atoi("HEARTBEAT_INTERVAL_SECONDS", "60"),
		RemoteKillServer:  strings.TrimRight(get("REMOTE_KILL_NTFY_SERVER", "https://ntfy.sh"), "/"),
		RemoteKillTopic:   get("REMOTE_KILL_TOPIC", ""),
		RemoteKillSecret:  get("REMOTE_KILL_SECRET", ""),
		MinFreeDiskMB:     atoi("MIN_FREE_DISK_MB", "2048"),
	}

	// Without a model, AI is off by default; with one, it gates entries.
	defMode := "off"
	if c.OllamaModel != "" {
		defMode = "gate"
	}
	c.AIMode = strings.ToLower(get("AI_MODE", defMode))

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
	// Hard safety rules: live needs both TRADING_MODE=live and
	// LIVE_TRADING_ENABLED=true, and even then only Jason's arming lets a
	// real order out (D-057).
	switch c.TradingMode {
	case "simulation":
	case "paper":
		// Paper routes orders to Alpaca's paper host only (virtual money).
		if c.PaperBrokerEnabled && !c.AlpacaConfigured() {
			errs = append(errs, errors.New("TRADING_MODE=paper with PAPER_BROKER_ENABLED=true needs ALPACA_API_KEY and ALPACA_SECRET_KEY (paper keys)"))
		}
	case "live":
		// Real money (D-057): the live broker, locked behind arming.
		if !c.LiveTradingEnabled {
			errs = append(errs, errors.New("TRADING_MODE=live needs LIVE_TRADING_ENABLED=true"))
		}
		if c.PaperBrokerEnabled {
			errs = append(errs, errors.New("TRADING_MODE=live cannot be combined with PAPER_BROKER_ENABLED=true; set it to false"))
		}
		if !c.AlpacaConfigured() {
			errs = append(errs, errors.New("TRADING_MODE=live still needs ALPACA_API_KEY and ALPACA_SECRET_KEY (paper keys, for market data); live keys come from the Keychain"))
		}
		if c.LiveKeychainService == "" {
			errs = append(errs, errors.New("LIVE_KEYCHAIN_SERVICE must not be empty"))
		}
	default:
		errs = append(errs, fmt.Errorf("TRADING_MODE must be simulation, paper or live, got %q", c.TradingMode))
	}
	if c.LiveTradingEnabled && c.TradingMode != "live" {
		errs = append(errs, errors.New("LIVE_TRADING_ENABLED=true is only valid with TRADING_MODE=live"))
	}
	if m := c.AutoinvestMode; m != "off" && m != "paper" && m != "live" {
		errs = append(errs, fmt.Errorf("AUTOINVEST_MODE must be off, paper or live, got %q", m))
	}
	if err := c.Email.Validate(); err != nil {
		errs = append(errs, err)
	}
	if !(c.MarketDataMonthlyCost >= 0 && c.MarketDataMonthlyCost <= 10000) {
		errs = append(errs, fmt.Errorf("MARKET_DATA_MONTHLY_COST must be between 0 and 10000 dollars, got %v", c.MarketDataMonthlyCost))
	}
	if c.SimulationStartingCapital <= 0 {
		errs = append(errs, errors.New("SIMULATION_STARTING_CAPITAL must be positive"))
	}
	if c.SimulationDurationDays <= 0 {
		errs = append(errs, errors.New("SIMULATION_DURATION_DAYS must be positive"))
	}
	if c.AccountType != "cash" && c.AccountType != "margin" {
		errs = append(errs, fmt.Errorf("ACCOUNT_TYPE must be cash or margin, got %q", c.AccountType))
	}
	switch c.AlpacaDataFeed {
	case "iex", "sip":
	default:
		errs = append(errs, fmt.Errorf("ALPACA_DATA_FEED must be iex or sip, got %q", c.AlpacaDataFeed))
	}
	switch c.AlpacaHistoryFeed {
	case "iex", "sip":
	default:
		errs = append(errs, fmt.Errorf("ALPACA_HISTORY_FEED must be iex or sip, got %q", c.AlpacaHistoryFeed))
	}
	if err := checkURL("ALPACA_DATA_URL", c.AlpacaDataURL); err != nil {
		errs = append(errs, err)
	}
	if err := checkURL("ALPACA_TRADING_URL", c.AlpacaTradingURL); err != nil {
		errs = append(errs, err)
	} else if u, _ := url.Parse(c.AlpacaTradingURL); u.Scheme == "https" && u.Host != PaperTradingHost {
		// Only the paper host is allowed, so live trading credentials or
		// endpoints can never be reached through configuration.
		errs = append(errs, fmt.Errorf("ALPACA_TRADING_URL must be https://%s (paper), got %q", PaperTradingHost, c.AlpacaTradingURL))
	}
	if err := ai.CheckLocalURL(c.OllamaBaseURL); err != nil {
		errs = append(errs, fmt.Errorf("OLLAMA_BASE_URL: %w", err))
	}
	switch c.AIMode {
	case "off", "advisory":
	case "gate":
		if c.OllamaModel == "" {
			errs = append(errs, errors.New("AI_MODE=gate needs OLLAMA_MODEL (otherwise every entry would be blocked)"))
		}
	default:
		errs = append(errs, fmt.Errorf("AI_MODE must be off, advisory or gate, got %q", c.AIMode))
	}
	if !(c.AIMinConfidence >= 0 && c.AIMinConfidence <= 1) {
		errs = append(errs, errors.New("AI_MIN_CONFIDENCE must be between 0 and 1"))
	}
	if c.AITimeout < 5 || c.AITimeout > 600 {
		errs = append(errs, errors.New("AI_TIMEOUT_SECONDS must be between 5 and 600"))
	}
	if c.OllamaNumCtx < 2048 || c.OllamaNumCtx > 262144 {
		errs = append(errs, errors.New("OLLAMA_NUM_CTX must be between 2048 and 262144"))
	}
	if len(c.MarketSymbols) == 0 {
		errs = append(errs, errors.New("MARKET_SYMBOLS must list at least one symbol"))
	}
	for _, s := range c.MarketSymbols {
		if !symbolRE.MatchString(s) {
			errs = append(errs, fmt.Errorf("MARKET_SYMBOLS: invalid symbol %q", s))
		}
	}
	if !timeframeRE.MatchString(c.MarketTimeframe) {
		errs = append(errs, fmt.Errorf("MARKET_TIMEFRAME must look like 1Min, 5Min, 15Min or 1Hour, got %q", c.MarketTimeframe))
	}
	if err := c.RiskLimits().Validate(); err != nil {
		errs = append(errs, fmt.Errorf("RISK_*: %w", err))
	}
	if c.SimSlippageBps < 0 || c.SimSlippageBps > 500 || c.SimSellFeeBps < 0 || c.SimSellFeeBps > 100 ||
		c.SimCommission < 0 || c.SimFallbackSpreadBps < 0 || c.SimFallbackSpreadBps > 1000 {
		errs = append(errs, errors.New("SIM_* execution costs must be non-negative and sane (slippage <= 500 bps)"))
	}
	if c.SimEODExitMinutes < 1 || c.SimEODExitMinutes > 120 {
		errs = append(errs, errors.New("SIM_EOD_EXIT_MINUTES must be between 1 and 120"))
	}
	if c.LogMaxMB < 1 || c.LogMaxMB > 10000 || c.LogKeep < 1 || c.LogKeep > 100 {
		errs = append(errs, errors.New("LOG_MAX_MB must be 1-10000 and LOG_KEEP 1-100"))
	}
	if c.BackupOffsiteKeep < 1 || c.BackupOffsiteKeep > 365 {
		errs = append(errs, errors.New("BACKUP_OFFSITE_KEEP must be between 1 and 365"))
	}
	if c.BackupKeep < 1 || c.BackupKeep > 365 {
		errs = append(errs, errors.New("BACKUP_KEEP must be between 1 and 365"))
	}
	if c.ScreenerMaxPicks < 0 || c.ScreenerMaxPicks > 25 {
		errs = append(errs, errors.New("SCREENER_MAX_PICKS must be between 0 and 25"))
	}
	errs = append(errs, c.validateOps()...)
	if c.MarketSyncInterval < 15 {
		errs = append(errs, errors.New("MARKET_SYNC_INTERVAL_SECONDS must be at least 15"))
	}
	return errs
}

// PaperBrokerActive reports whether orders go to the Alpaca paper
// account: only with TRADING_MODE=paper AND PAPER_BROKER_ENABLED=true.
func (c Config) PaperBrokerActive() bool {
	return c.TradingMode == "paper" && c.PaperBrokerEnabled && !c.LiveTradingEnabled
}

// LiveBrokerActive reports whether the live broker is wired in: only with
// TRADING_MODE=live AND LIVE_TRADING_ENABLED=true (validated together).
// Real orders still need arming and LIVE_DRY_RUN=false.
func (c Config) LiveBrokerActive() bool {
	return c.TradingMode == "live" && c.LiveTradingEnabled
}

// EffectiveTradingMode is what the dashboard shows: "live" with the live
// broker, "paper" when the paper broker is active, otherwise "simulation".
func (c Config) EffectiveTradingMode() string {
	if c.LiveBrokerActive() {
		return "live"
	}
	if c.PaperBrokerActive() {
		return "paper"
	}
	return "simulation"
}

// AlpacaConfigured reports whether Alpaca credentials are present.
func (c Config) AlpacaConfigured() bool { return c.AlpacaAPIKey != "" && c.AlpacaSecretKey != "" }

// PaperTradingHost is the Alpaca trading host used for calendar and asset
// reads (ALPACA_TRADING_URL). Live orders use their own client (D-057).
const PaperTradingHost = "paper-api.alpaca.markets"

// DefaultMarketSymbols is the initial liquid stock/ETF universe.
const DefaultMarketSymbols = "SPY,QQQ,IWM,AAPL,MSFT,NVDA,AMZN,META,GOOGL,AMD,TSLA"

var (
	symbolRE    = regexp.MustCompile(`^[A-Z][A-Z0-9.]{0,9}$`)
	timeframeRE = regexp.MustCompile(`^([1-9]|[1-5][0-9])Min$|^([1-9]|1[0-9]|2[0-3])Hour$`)
)

func splitSymbols(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// checkURL requires https, except plain http to a loopback host (tests and
// local mocks).
func checkURL(key, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%s is not a valid URL: %q", key, raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		if ip := net.ParseIP(u.Hostname()); (ip != nil && ip.IsLoopback()) || u.Hostname() == "localhost" {
			return nil
		}
	}
	return fmt.Errorf("%s must use https (http is allowed only for localhost), got %q", key, raw)
}

var remoteTopicRE = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// validateOps checks the unattended-operation settings.
func (c Config) validateOps() []error {
	var errs []error
	if c.HeartbeatURL != "" {
		if err := checkURL("HEARTBEAT_URL", c.HeartbeatURL); err != nil {
			errs = append(errs, err)
		}
	}
	if c.HeartbeatFailURL != "" {
		if c.HeartbeatURL == "" {
			errs = append(errs, errors.New("HEARTBEAT_FAIL_URL needs HEARTBEAT_URL"))
		} else if err := checkURL("HEARTBEAT_FAIL_URL", c.HeartbeatFailURL); err != nil {
			errs = append(errs, err)
		}
	}
	if c.HeartbeatInterval < 15 || c.HeartbeatInterval > 3600 {
		errs = append(errs, errors.New("HEARTBEAT_INTERVAL_SECONDS must be between 15 and 3600"))
	}
	if (c.RemoteKillTopic == "") != (c.RemoteKillSecret == "") {
		errs = append(errs, errors.New("REMOTE_KILL_TOPIC and REMOTE_KILL_SECRET must be set together"))
	}
	if c.RemoteKillTopic != "" {
		if !remoteTopicRE.MatchString(c.RemoteKillTopic) {
			errs = append(errs, errors.New("REMOTE_KILL_TOPIC must be 16-64 letters, digits, - or _ (it is public on ntfy.sh, so make it hard to guess)"))
		}
		if len(c.RemoteKillSecret) < 12 || strings.ContainsAny(c.RemoteKillSecret, " \t\n") {
			errs = append(errs, errors.New("REMOTE_KILL_SECRET must be at least 12 characters with no spaces"))
		}
		if c.RemoteKillTopic == c.AlertsNtfyTopic {
			errs = append(errs, errors.New("REMOTE_KILL_TOPIC must differ from ALERTS_NTFY_TOPIC"))
		}
		if err := checkURL("REMOTE_KILL_NTFY_SERVER", c.RemoteKillServer); err != nil {
			errs = append(errs, err)
		}
	}
	if c.MinFreeDiskMB < 0 {
		errs = append(errs, errors.New("MIN_FREE_DISK_MB must not be negative"))
	}
	return errs
}
