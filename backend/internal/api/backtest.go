package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
)

// BacktestOptions configures the backtest endpoints.
type BacktestOptions struct {
	Manager *backtest.Manager
	// DefaultSymbols is offered to the dashboard (the configured universe).
	DefaultSymbols []string
	// CanFetch reports whether missing history can be downloaded (market
	// data keys configured).
	CanFetch bool
	// DefaultCapitalCents is the configured starting capital.
	DefaultCapitalCents int64
}

func (s *server) registerBacktest(mux *http.ServeMux) {
	if s.o.Backtest == nil || s.o.Backtest.Manager == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/backtests", s.backtestList)
	mux.HandleFunc("POST /api/v1/backtests", s.backtestStart)
	mux.HandleFunc("GET /api/v1/backtests/{id}", s.backtestGet)
}

func (s *server) backtestList(w http.ResponseWriter, r *http.Request) {
	limit, err := limitParam(r, 50, 500)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	runs, err := s.o.Backtest.Manager.List(r.Context(), limit)
	if err != nil {
		s.o.Logger.Error("list backtests", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list backtests")
		return
	}
	if runs == nil {
		runs = []json.RawMessage{}
	}
	syms := s.symbols(s.o.Backtest.DefaultSymbols)
	if syms == nil {
		syms = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"current": s.o.Backtest.Manager.Current(), "runs": runs,
		"default_symbols": syms, "can_fetch": s.o.Backtest.CanFetch,
		"default_capital_cents": s.o.Backtest.DefaultCapitalCents})
}

func (s *server) backtestStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		backtest.Request
		Fetch bool `json:"fetch"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req := body.Request
	req.Name = strings.TrimSpace(req.Name)
	for i, sym := range req.Symbols {
		req.Symbols[i] = strings.ToUpper(strings.TrimSpace(sym))
	}
	if body.Fetch && !s.o.Backtest.CanFetch {
		writeError(w, http.StatusBadRequest, "fetching history needs Alpaca keys in .env")
		return
	}
	job, err := s.o.Backtest.Manager.Start(req, body.Fetch)
	if errors.Is(err, backtest.ErrBusy) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "backtest", "start", map[string]any{"id": job.ID, "from": req.From, "to": req.To, "symbols": req.Symbols, "strategies": req.Strategies, "fetch": body.Fetch})
	writeJSON(w, http.StatusAccepted, job)
}

func (s *server) backtestGet(w http.ResponseWriter, r *http.Request) {
	res, err := s.o.Backtest.Manager.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, backtest.ErrNotFound) {
		writeError(w, http.StatusNotFound, "backtest run not found")
		return
	}
	if err != nil {
		s.o.Logger.Error("get backtest", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load backtest")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res)
}
