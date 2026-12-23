// Package api exposes the REST API under /api/v1.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"github.com/jhedlund79/gopher-capital/backend/internal/autoinvest"
	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
	"github.com/jhedlund79/gopher-capital/backend/internal/rsu"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// Store is what the API needs from storage. Defined here (consumer side) so
// handlers can be tested without SQLite.
type Store interface {
	PingContext(ctx context.Context) error
	SchemaVersion(ctx context.Context) (version int, dirty bool, err error)
}

// Auditor records audit events. Optional.
type Auditor interface {
	Record(ctx context.Context, category, action, details string)
}

// Options configures the API handler.
type Options struct {
	Store    Store
	Auditor  Auditor
	Logger   *slog.Logger
	APIToken string
	// LocalToken lets the dashboard on this computer fetch APIToken (see localtoken.go).
	LocalToken bool
	// ReadAuth makes GET /api/v1/* (except health and the local token)
	// require the bearer token or the dashboard session cookie (D-056).
	ReadAuth           bool
	Version            string
	TradingMode        string
	LiveTradingEnabled bool
	// LiveDryRun is reported by /health (live mode with LIVE_DRY_RUN=true).
	LiveDryRun bool
	Now        func() time.Time
	Market     *MarketOptions
	Strategy   *StrategyOptions
	AI         *AIOptions
	Simulation *SimulationOptions
	Backtest   *BacktestOptions
	// Symbols, when set, returns the current symbol universe (it can change
	// at runtime from the Settings page) and overrides the static lists in
	// the per-area options.
	Symbols  func() []string
	Insights *InsightsOptions
	Screener *ScreenerOptions
	Profiles *ProfilesOptions
	// MarketContext serves the market regime and news (optional).
	MarketContext MarketContext
	// Events, when set, serves GET /api/v1/events/stream.
	Events *EventsOptions
	// Leaderboard, when set, serves GET /api/v1/ai/leaderboard.
	Leaderboard *LeaderboardOptions
	// Scoreboard, when set, serves GET /api/v1/scoreboard.
	Scoreboard ScoreboardFunc
	// Setup runs the first-run checks for GET /api/v1/setup/status. Optional.
	Setup SetupChecker
	// Safeguards serves /api/v1/safeguards (kill switch, reconciliation,
	// live readiness). Optional.
	Safeguards *SafeguardsOptions
	// Autopilot, when set, serves /api/v1/autopilot.
	Autopilot *AutopilotOptions
	// Lab is the AI strategy lab (optional).
	Lab *LabOptions
	// Ops, when set, serves GET /api/v1/ops: unattended-operation health
	// (heartbeat, phone kill switch, self-check). Never URLs or secrets.
	Ops func(ctx context.Context) any
	// Calibration, when set, serves GET /api/v1/calibration: real paper
	// fills against the simulator's slippage assumption.
	Calibration func(ctx context.Context) (any, error)
	// Stops, when set, serves GET /api/v1/broker/stops: the protective
	// stop orders held at Alpaca paper for the current account.
	Stops func(ctx context.Context) (any, error)
	// Metrics, when set, counts requests, 5xx responses and latency.
	Metrics *Metrics
	// Live serves the real-money arming lock (optional, live.go).
	Live *LiveOptions
	// Longterm serves the long-term picks (research only, optional).
	Longterm *longterm.Service
	// Daily serves the daily strategies on free data (research only, optional).
	Daily *daily.Service
	// RSU serves the company stock tracker (optional).
	RSU *rsu.Service
	// Invest serves the owner's paper portfolios (optional).
	Invest *invest.Service
	// Autoinvest serves monthly investing in its own account (optional).
	Autoinvest *autoinvest.Service
}

// symbols returns the live universe, or static when no provider is set.
func (s *server) symbols(static []string) []string {
	if s.o.Symbols != nil {
		return s.o.Symbols()
	}
	return static
}

// NewHandler returns the root HTTP handler.
func NewHandler(o Options) http.Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	s := &server{o: o}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /api/v1/auth/local-token", s.localToken)
	mux.HandleFunc("POST /api/v1/auth/session", s.startSession)
	s.registerMarket(mux)
	s.registerStrategy(mux)
	s.registerAI(mux)
	s.registerSimulation(mux)
	s.registerBacktest(mux)
	s.registerInsights(mux)
	s.registerScreener(mux)
	s.registerProfiles(mux)
	s.registerMarketContext(mux)
	s.registerEvents(mux)
	s.registerLeaderboard(mux)
	s.registerScoreboard(mux)
	s.registerSetup(mux)
	s.registerSafeguards(mux)
	s.registerAutopilot(mux)
	s.registerLab(mux)
	s.registerLive(mux)
	s.registerLongterm(mux)
	s.registerDaily(mux)
	s.registerRSU(mux)
	s.registerInvest(mux)
	s.registerAutoinvest(mux)
	if o.Ops != nil {
		mux.HandleFunc("GET /api/v1/ops", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, o.Ops(r.Context()))
		})
	}
	if o.Calibration != nil {
		mux.HandleFunc("GET /api/v1/calibration", func(w http.ResponseWriter, r *http.Request) {
			v, err := o.Calibration(r.Context())
			if err != nil {
				writeError(w, http.StatusInternalServerError, "calibration unavailable")
				return
			}
			writeJSON(w, http.StatusOK, v)
		})
	}
	if o.Stops != nil {
		mux.HandleFunc("GET /api/v1/broker/stops", func(w http.ResponseWriter, r *http.Request) {
			v, err := o.Stops(r.Context())
			if err != nil {
				writeError(w, http.StatusInternalServerError, "stops unavailable")
				return
			}
			writeJSON(w, http.StatusOK, v)
		})
	}
	// Unknown /api/v1 routes return JSON 404s rather than the default text.
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	var h http.Handler = mux
	h = RequireToken(o.APIToken, o.Auditor, o.Logger)(h)
	h = requireReadAuth(o.ReadAuth, o.APIToken, o.Auditor, o.Logger)(h)
	h = securityHeaders(h)
	h = logRequests(o.Logger, o.Metrics)(h)
	return h
}

type server struct{ o Options }

// HealthResponse is the body of GET /api/v1/health.
type HealthResponse struct {
	Status             string `json:"status"` // ok | degraded
	Version            string `json:"version"`
	Time               string `json:"time"`
	Database           string `json:"database"` // ok | error
	SchemaVersion      int    `json:"schema_version"`
	TradingMode        string `json:"trading_mode"`
	LiveTradingEnabled bool   `json:"live_trading_enabled"`
	// LiveDryRun: live mode that logs orders and sends none (D-057).
	LiveDryRun bool `json:"live_dry_run"`
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	resp := HealthResponse{
		Status:             "ok",
		Version:            s.o.Version,
		Time:               s.o.Now().UTC().Format(time.RFC3339),
		Database:           "ok",
		TradingMode:        s.o.TradingMode,
		LiveTradingEnabled: s.o.LiveTradingEnabled,
		LiveDryRun:         s.o.LiveDryRun,
	}
	code := http.StatusOK
	if err := s.o.Store.PingContext(ctx); err != nil {
		s.o.Logger.Error("health: database ping failed", "err", err)
		resp.Status, resp.Database, code = "degraded", "error", http.StatusServiceUnavailable
	} else if v, dirty, err := s.o.Store.SchemaVersion(ctx); err != nil || dirty {
		s.o.Logger.Error("health: schema version check failed", "err", err, "dirty", dirty)
		resp.Status, resp.Database, code = "degraded", "error", http.StatusServiceUnavailable
	} else {
		resp.SchemaVersion = v
	}
	writeJSON(w, code, resp)
}

// RequireToken protects state-changing requests (anything other than GET,
// HEAD and OPTIONS) with a bearer token. An empty configured token refuses
// all state-changing requests (fail closed).
func RequireToken(token string, auditor Auditor, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			if token == "" {
				deny(w, r, auditor, log, http.StatusForbidden, "state-changing requests are disabled: API_TOKEN is not configured", "no_token_configured")
				return
			}
			got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
				deny(w, r, auditor, log, http.StatusUnauthorized, "missing or invalid bearer token", "invalid_token")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func deny(w http.ResponseWriter, r *http.Request, auditor Auditor, log *slog.Logger, code int, msg, reason string) {
	log.Warn("auth denied", "method", r.Method, "path", r.URL.Path, "reason", reason, "remote", r.RemoteAddr)
	if auditor != nil {
		details, _ := json.Marshal(map[string]string{"method": r.Method, "path": r.URL.Path, "reason": reason})
		auditor.Record(r.Context(), "security", "auth_denied", string(details))
	}
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="gopher-capital"`)
	}
	writeError(w, code, msg)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach Flush and deadlines (SSE).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func logRequests(log *slog.Logger, m *Metrics) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			d := time.Since(start)
			m.record(r, rec.status, d, time.Now())
			log.Info("http request", "method", r.Method, "path", r.URL.Path,
				"status", rec.status, "duration_ms", d.Milliseconds())
		})
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
