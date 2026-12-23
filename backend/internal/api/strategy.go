package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/scanner"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Strategies manages the built-in strategies, their parameters and which
// of them are enabled.
type Strategies interface {
	All() []strategy.Strategy
	IsEnabled(id string) bool
	DefaultsFor(id string) any
	UpdateParams(ctx context.Context, id string, changes map[string]json.RawMessage) (strategy.Strategy, error)
	SetEnabled(ctx context.Context, id string, on bool) (strategy.Strategy, error)
}

// Signals lists recorded signals.
type Signals interface {
	ListSignals(ctx context.Context, symbol string, since time.Time, limit int) ([]strategy.Signal, error)
}

// Scanner runs scans.
type Scanner interface {
	Last() *scanner.Result
	Run(ctx context.Context, symbols []string) scanner.Result
}

// StrategyOptions configures the strategy, signal and scanner endpoints.
type StrategyOptions struct {
	Strategies Strategies
	Signals    Signals
	Scanner    Scanner
	Symbols    []string
}

func (s *server) registerStrategy(mux *http.ServeMux) {
	o := s.o.Strategy
	if o == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/strategies", s.listStrategies)
	mux.HandleFunc("PUT /api/v1/strategies/{id}/params", s.updateStrategyParams)
	mux.HandleFunc("PUT /api/v1/strategies/{id}/enabled", s.setStrategyEnabled)
	mux.HandleFunc("GET /api/v1/signals", s.listSignals)
	mux.HandleFunc("GET /api/v1/scanner", s.lastScan)
	mux.HandleFunc("POST /api/v1/scanner/run", s.runScan)
}

// StrategyView describes a strategy for the API.
type StrategyView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     int    `json:"version"`
	Active      bool   `json:"active"`  // same as enabled (kept for older clients)
	Enabled     bool   `json:"enabled"` // signals from this strategy are generated and traded
	Params      any    `json:"params"`
	Defaults    any    `json:"defaults"`
	ParamsHash  string `json:"params_hash"`
	WarmupBars  int    `json:"warmup_bars"`
	// Retired says why the strategy may never trade real money (empty = in use).
	Retired string `json:"retired,omitempty"`
}

func (s *server) strategyView(st strategy.Strategy) StrategyView {
	on := s.o.Strategy.Strategies.IsEnabled(st.ID())
	why, _ := strategy.Retired(st.ID())
	return StrategyView{Retired: why, ID: st.ID(), Name: st.Name(), Description: st.Description(), Version: st.Version(), Active: on, Enabled: on,
		Params: st.Params(), Defaults: s.o.Strategy.Strategies.DefaultsFor(st.ID()), ParamsHash: st.ParamsHash(), WarmupBars: st.WarmupBars()}
}

func (s *server) listStrategies(w http.ResponseWriter, r *http.Request) {
	all := s.o.Strategy.Strategies.All()
	out := make([]StrategyView, 0, len(all))
	for _, st := range all {
		out = append(out, s.strategyView(st))
	}
	writeJSON(w, http.StatusOK, map[string]any{"strategies": out})
}

// setStrategyEnabled turns a strategy on or off. Every entry from any
// strategy still passes the same risk engine.
func (s *server) setStrategyEnabled(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil || body.Enabled == nil {
		writeError(w, http.StatusBadRequest, `body must be {"enabled": true|false}`)
		return
	}
	st, err := s.o.Strategy.Strategies.SetEnabled(r.Context(), id, *body.Enabled)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, strategy.ErrLastEnabled) {
			code = http.StatusConflict
		}
		writeError(w, code, err.Error())
		return
	}
	if s.o.Auditor != nil {
		details, _ := json.Marshal(map[string]any{"strategy": id, "enabled": *body.Enabled})
		s.o.Auditor.Record(r.Context(), "strategy", "enabled_changed", string(details))
	}
	writeJSON(w, http.StatusOK, s.strategyView(st))
}

func (s *server) updateStrategyParams(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var changes map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&changes); err != nil || len(changes) == 0 {
		writeError(w, http.StatusBadRequest, "body must be a JSON object of parameter changes")
		return
	}
	st, err := s.o.Strategy.Strategies.UpdateParams(r.Context(), id, changes)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.o.Auditor != nil {
		details, _ := json.Marshal(map[string]any{"strategy": id, "changes": changes, "params_hash": st.ParamsHash()})
		s.o.Auditor.Record(r.Context(), "strategy", "params_updated", string(details))
	}
	writeJSON(w, http.StatusOK, s.strategyView(st))
}

func (s *server) listSignals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sym := strings.ToUpper(q.Get("symbol"))
	if sym != "" && !symbolParamRE.MatchString(sym) {
		writeError(w, http.StatusBadRequest, "invalid symbol")
		return
	}
	limit := 100
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeError(w, http.StatusBadRequest, "limit must be 1..1000")
			return
		}
		limit = n
	}
	var since time.Time
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "since must be RFC 3339")
			return
		}
		since = t
	}
	sigs, err := s.o.Strategy.Signals.ListSignals(r.Context(), sym, since, limit)
	if err != nil {
		s.o.Logger.Error("list signals", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list signals")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"signals": sigs})
}

func (s *server) lastScan(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"scan": s.o.Strategy.Scanner.Last()})
}

func (s *server) runScan(w http.ResponseWriter, r *http.Request) {
	res := s.o.Strategy.Scanner.Run(r.Context(), s.symbols(s.o.Strategy.Symbols))
	if s.o.Auditor != nil {
		details, _ := json.Marshal(map[string]any{"live": res.Live, "session": res.SessionDate, "error": res.Error})
		s.o.Auditor.Record(r.Context(), "scanner", "manual_run", string(details))
	}
	writeJSON(w, http.StatusOK, map[string]any{"scan": res})
}
