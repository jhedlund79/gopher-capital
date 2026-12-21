package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/simulation"
)

// SimulationOptions configures the simulation, account, portfolio, order,
// position, trade and risk endpoints.
type SimulationOptions struct {
	Engine *simulation.Engine
}

func (s *server) registerSimulation(mux *http.ServeMux) {
	if s.o.Simulation == nil || s.o.Simulation.Engine == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/simulation", s.simStatus)
	mux.HandleFunc("POST /api/v1/simulation/start", s.simStart)
	mux.HandleFunc("POST /api/v1/simulation/pause", s.simControl("pause"))
	mux.HandleFunc("POST /api/v1/simulation/resume", s.simControl("resume"))
	mux.HandleFunc("POST /api/v1/simulation/emergency-stop", s.simControl("emergency-stop"))
	mux.HandleFunc("POST /api/v1/simulation/stop", s.simControl("stop"))
	mux.HandleFunc("GET /api/v1/account", s.account)
	mux.HandleFunc("GET /api/v1/portfolio", s.portfolio)
	mux.HandleFunc("GET /api/v1/positions", s.positions)
	mux.HandleFunc("GET /api/v1/orders", s.orders)
	mux.HandleFunc("GET /api/v1/trades", s.trades)
	mux.HandleFunc("GET /api/v1/risk", s.riskStatus)
	mux.HandleFunc("GET /api/v1/risk/events", s.riskEvents)
}

func (s *server) engine() *simulation.Engine { return s.o.Simulation.Engine }

func limitParam(r *http.Request, def, maxN int) (int, error) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxN {
		return 0, errors.New("limit must be 1.." + strconv.Itoa(maxN))
	}
	return n, nil
}

func (s *server) simStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.engine().Status(r.Context())
	if err != nil {
		s.o.Logger.Error("simulation status", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load simulation status")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *server) audit(r *http.Request, category, action string, details map[string]any) {
	if s.o.Auditor != nil {
		b, _ := json.Marshal(details)
		s.o.Auditor.Record(r.Context(), category, action, string(b))
	}
}

func (s *server) simStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		// Continuous: no planned end (production mode); otherwise the
		// configured SIMULATION_DURATION_DAYS.
		Continuous bool `json:"continuous"`
	}
	if r.ContentLength > 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	start := s.engine().Start
	if body.Continuous {
		start = s.engine().StartContinuous
	}
	sess, err := start(r.Context(), strings.TrimSpace(body.Name))
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, "simulation", "start", map[string]any{"session": sess.ID, "continuous": sess.Continuous})
	writeJSON(w, http.StatusCreated, map[string]any{"session": sess})
}

func (s *server) simControl(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Reason string `json:"reason"`
		}
		if r.ContentLength > 0 {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON body")
				return
			}
		}
		reason := strings.TrimSpace(body.Reason)
		if reason == "" {
			reason = "requested via API"
		}
		e, ctx := s.engine(), r.Context()
		var err error
		switch action {
		case "pause":
			err = e.Pause(ctx, reason)
		case "resume":
			err = e.Resume(ctx)
		case "emergency-stop":
			err = e.EmergencyStop(ctx, reason)
		case "stop":
			err = e.Stop(ctx, reason)
		}
		if err != nil {
			code := http.StatusConflict
			if errors.Is(err, simulation.ErrNoSession) {
				code = http.StatusNotFound
			}
			writeError(w, code, err.Error())
			return
		}
		s.audit(r, "simulation", action, map[string]any{"reason": reason})
		s.simStatus(w, r)
	}
}

func (s *server) account(w http.ResponseWriter, r *http.Request) {
	v, err := s.engine().Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load account")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": v.Account, "valuation": v.Valuation, "session": v.Session})
}

func (s *server) portfolio(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, err := s.engine().Status(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load portfolio")
		return
	}
	snaps := []simulation.Snapshot{}
	if acct := s.engine().AccountID(ctx); acct != "" {
		if snaps, err = s.engine().Store().Snapshots(ctx, acct, time.Time{}, 5000); err != nil {
			writeError(w, http.StatusInternalServerError, "could not load snapshots")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"valuation": v.Valuation, "day_pnl_cents": v.DayPnL, "snapshots": snaps})
}

func (s *server) positions(w http.ResponseWriter, r *http.Request) {
	v, err := s.engine().Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load positions")
		return
	}
	ps := []simulation.PositionView{}
	if v.Valuation != nil {
		ps = v.Valuation.Positions
	}
	writeJSON(w, http.StatusOK, map[string]any{"positions": ps})
}

func (s *server) orders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sym := strings.ToUpper(q.Get("symbol"))
	if sym != "" && !symbolParamRE.MatchString(sym) {
		writeError(w, http.StatusBadRequest, "invalid symbol")
		return
	}
	limit, err := limitParam(r, 100, 1000)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	os, err := s.engine().Orders(r.Context(), broker.OrderFilter{Symbol: sym, OpenOnly: q.Get("open") == "true", Limit: limit})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list orders")
		return
	}
	if os == nil {
		os = []broker.Order{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": os})
}

func (s *server) trades(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, err := limitParam(r, 100, 1000)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	trades := []broker.Trade{}
	fills := []broker.Fill{}
	if acct := s.engine().AccountID(ctx); acct != "" {
		if trades, err = s.engine().Store().Trades(ctx, acct, limit); err == nil {
			fills, err = s.engine().Store().Fills(ctx, acct, limit)
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not list trades")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"trades": trades, "fills": fills})
}

func (s *server) riskStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.engine().Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load risk state")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"limits": v.Limits, "day": v.Day, "day_pnl_cents": v.DayPnL,
		"trades_today": v.TradesToday, "open_orders": v.OpenOrders, "execution": v.Execution})
}

func (s *server) riskEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limit, err := limitParam(r, 100, 1000)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	evs, err := s.engine().Store().RiskEvents(ctx, s.engine().SessionID(ctx), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not list risk events")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": evs})
}
