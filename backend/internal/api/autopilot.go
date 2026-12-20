package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/jhedlund79/microtrader-ai/backend/internal/autopilot"
)

// AutopilotService is what the autopilot endpoints need.
type AutopilotService interface {
	Status(ctx context.Context) (autopilot.Status, error)
	Changes(ctx context.Context, limit int) ([]autopilot.Change, error)
	Runs(ctx context.Context, limit int) ([]autopilot.Run, error)
	Running() (*autopilot.Run, string)
	Start(base context.Context, trigger string) (string, error)
	Cancel() bool
	Revert(ctx context.Context, id int64, actor string) (autopilot.Change, error)
	Settings() autopilot.Settings
	SetSettings(ctx context.Context, s autopilot.Settings) (autopilot.Settings, error)
	Approve(ctx context.Context, id int64, actor string) (autopilot.Change, error)
	Dismiss(ctx context.Context, id int64, actor string) (autopilot.Change, error)
	Reanchor(ctx context.Context, strategyIDs []string) error
}

// AutopilotOptions configures the /api/v1/autopilot endpoints.
type AutopilotOptions struct {
	Service AutopilotService
	// Base is the context background runs live in (cancelled on shutdown).
	Base context.Context
}

func (s *server) registerAutopilot(mux *http.ServeMux) {
	if s.o.Autopilot == nil || s.o.Autopilot.Service == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/autopilot", s.autopilotStatus)
	mux.HandleFunc("GET /api/v1/autopilot/history", s.autopilotHistory)
	mux.HandleFunc("GET /api/v1/autopilot/candidates", s.autopilotCandidates)
	mux.HandleFunc("GET /api/v1/autopilot/runs", s.autopilotRuns)
	mux.HandleFunc("POST /api/v1/autopilot/run", s.autopilotRun)
	mux.HandleFunc("POST /api/v1/autopilot/cancel", s.autopilotCancel)
	mux.HandleFunc("POST /api/v1/autopilot/revert/{id}", s.autopilotRevert)
	mux.HandleFunc("PUT /api/v1/autopilot/settings", s.autopilotSettings)
	mux.HandleFunc("POST /api/v1/autopilot/approve/{id}", s.autopilotDecide(true))
	mux.HandleFunc("POST /api/v1/autopilot/dismiss/{id}", s.autopilotDecide(false))
	mux.HandleFunc("POST /api/v1/autopilot/reanchor", s.autopilotReanchor)
}

func (s *server) autopilotStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.o.Autopilot.Service.Status(r.Context())
	if err != nil {
		s.o.Logger.Error("autopilot status", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the autopilot status")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func apLimit(r *http.Request, def, hi int) (int, bool) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > hi {
		return 0, false
	}
	return n, true
}

func (s *server) autopilotHistory(w http.ResponseWriter, r *http.Request) {
	limit, ok := apLimit(r, 100, 500)
	if !ok {
		writeError(w, http.StatusBadRequest, "limit must be between 1 and 500")
		return
	}
	list, err := s.o.Autopilot.Service.Changes(r.Context(), limit)
	if err != nil {
		s.o.Logger.Error("autopilot history", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the autopilot history")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"changes": list})
}

// autopilotCandidates returns the run in progress, or the latest finished
// run, with its candidate leaderboard.
func (s *server) autopilotCandidates(w http.ResponseWriter, r *http.Request) {
	svc := s.o.Autopilot.Service
	if run, step := svc.Running(); run != nil {
		writeJSON(w, http.StatusOK, map[string]any{"run": run, "running": true, "step": step})
		return
	}
	runs, err := svc.Runs(r.Context(), 1)
	if err != nil {
		s.o.Logger.Error("autopilot candidates", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the autopilot runs")
		return
	}
	var run *autopilot.Run
	if len(runs) > 0 {
		run = &runs[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run, "running": false})
}

func (s *server) autopilotRuns(w http.ResponseWriter, r *http.Request) {
	limit, ok := apLimit(r, 20, 200)
	if !ok {
		writeError(w, http.StatusBadRequest, "limit must be between 1 and 200")
		return
	}
	runs, err := s.o.Autopilot.Service.Runs(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the autopilot runs")
		return
	}
	for i := range runs { // the list view leaves out the per-candidate detail
		runs[i].Candidates = nil
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *server) autopilotRun(w http.ResponseWriter, r *http.Request) {
	base := s.o.Autopilot.Base
	if base == nil {
		base = context.Background()
	}
	id, err := s.o.Autopilot.Service.Start(base, "manual")
	if errors.Is(err, autopilot.ErrBusy) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "autopilot", "run_requested", map[string]any{"run_id": id, "reason": "run now from the dashboard"})
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": id})
}

func (s *server) autopilotCancel(w http.ResponseWriter, r *http.Request) {
	if !s.o.Autopilot.Service.Cancel() {
		writeError(w, http.StatusConflict, "no autopilot run is in progress")
		return
	}
	s.audit(r, "autopilot", "run_cancelled", map[string]any{"reason": "cancelled from the dashboard"})
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": true})
}

func (s *server) autopilotRevert(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "invalid change id")
		return
	}
	ch, err := s.o.Autopilot.Service.Revert(r.Context(), id, "user")
	switch {
	case errors.Is(err, autopilot.ErrNotFound):
		writeError(w, http.StatusNotFound, "autopilot change not found")
		return
	case errors.Is(err, autopilot.ErrSuperseded):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *server) autopilotSettings(w http.ResponseWriter, r *http.Request) {
	before := s.o.Autopilot.Service.Settings()
	next := before
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&next); err != nil {
		writeError(w, http.StatusBadRequest, "invalid autopilot settings: "+err.Error())
		return
	}
	if next.Paused && !before.Paused && next.PausedReason == before.PausedReason {
		next.PausedReason = "paused from the dashboard"
	}
	saved, err := s.o.Autopilot.Service.SetSettings(r.Context(), next)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	action := "settings_updated"
	switch {
	case saved.Paused && !before.Paused:
		action = "paused"
	case !saved.Paused && before.Paused:
		action = "resumed"
	case saved.Enabled != before.Enabled && !saved.Enabled:
		action = "disabled"
	case saved.Enabled != before.Enabled:
		action = "enabled"
	}
	s.audit(r, "autopilot", action, map[string]any{"reason": "changed from the dashboard", "before": before, "after": saved})
	writeJSON(w, http.StatusOK, saved)
}

// autopilotDecide approves or dismisses a proposal (approval mode).
func (s *server) autopilotDecide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeError(w, http.StatusBadRequest, "invalid change id")
			return
		}
		do, verb := s.o.Autopilot.Service.Dismiss, "dismiss"
		if approve {
			do, verb = s.o.Autopilot.Service.Approve, "approve"
		}
		ch, err := do(r.Context(), id, "user")
		switch {
		case errors.Is(err, autopilot.ErrNotFound):
			writeError(w, http.StatusNotFound, "autopilot change not found")
			return
		case err != nil:
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.audit(r, "autopilot", verb, map[string]any{"change_id": id})
		writeJSON(w, http.StatusOK, ch)
	}
}

// autopilotReanchor accepts the current strategy settings as the drift anchor.
func (s *server) autopilotReanchor(w http.ResponseWriter, r *http.Request) {
	st, err := s.o.Autopilot.Service.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the autopilot status")
		return
	}
	ids := make([]string, 0, len(st.Bounds))
	for id := range st.Bounds {
		ids = append(ids, id)
	}
	if err := s.o.Autopilot.Service.Reanchor(r.Context(), ids); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "autopilot", "reanchor", map[string]any{"strategies": ids})
	st, _ = s.o.Autopilot.Service.Status(r.Context())
	writeJSON(w, http.StatusOK, st)
}
