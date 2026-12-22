package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jhedlund79/gopher-capital/backend/internal/safeguards"
)

// SafeguardsOptions serves the kill switch, reconciliation, pre-trade
// safeguard settings and the live-readiness checklist.
type SafeguardsOptions struct {
	Manager *safeguards.Manager
}

func (s *server) registerSafeguards(mux *http.ServeMux) {
	if s.o.Safeguards == nil || s.o.Safeguards.Manager == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/safeguards", s.safeguardsStatus)
	mux.HandleFunc("PUT /api/v1/safeguards/settings", s.safeguardsSettings)
	mux.HandleFunc("GET /api/v1/safeguards/kill-switch", s.killSwitchStatus)
	mux.HandleFunc("POST /api/v1/safeguards/kill-switch", s.killSwitch)
	mux.HandleFunc("POST /api/v1/safeguards/reconcile", s.reconcileNow)
	mux.HandleFunc("POST /api/v1/safeguards/reconcile/clear", s.reconcileClear)
	mux.HandleFunc("GET /api/v1/safeguards/readiness", s.liveReadiness)
}

func (s *server) guards() *safeguards.Manager { return s.o.Safeguards.Manager }

func (s *server) safeguardsStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.guards().Status(r.Context())
	if err != nil {
		s.o.Logger.Error("safeguards status", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load safeguards")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *server) safeguardsSettings(w http.ResponseWriter, r *http.Request) {
	c := s.guards().Config() // fields the client leaves out keep their current value
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := s.guards().SetConfig(r.Context(), c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "safeguards", "settings_updated", map[string]any{"config": c})
	s.safeguardsStatus(w, r)
}

func (s *server) killSwitchStatus(w http.ResponseWriter, r *http.Request) {
	k, err := s.guards().KillSwitchState(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the kill switch")
		return
	}
	writeJSON(w, http.StatusOK, k)
}

func (s *server) killSwitch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Engaged *bool  `json:"engaged"`
		Reason  string `json:"reason"`
		Flatten *bool  `json:"flatten"`
		Source  string `json:"source"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || body.Engaged == nil {
		writeError(w, http.StatusBadRequest, `body must be {"engaged": true|false, "reason": "...", "flatten": true|false}`)
		return
	}
	src := body.Source
	if src != "cli" && src != "dashboard" {
		src = "api"
	}
	reason := strings.TrimSpace(body.Reason)
	if len(reason) > 200 {
		reason = reason[:200]
	}
	var (
		k   safeguards.KillSwitch
		err error
	)
	if *body.Engaged {
		flatten := s.guards().Config().FlattenOnKill
		if body.Flatten != nil {
			flatten = *body.Flatten
		}
		k, err = s.guards().Engage(r.Context(), reason, src, flatten)
		s.audit(r, "safeguards", "kill_switch_engaged", map[string]any{"reason": reason, "flatten": flatten, "source": src})
	} else {
		k, err = s.guards().Release(r.Context(), src)
		s.audit(r, "safeguards", "kill_switch_released", map[string]any{"source": src})
	}
	if err != nil {
		s.o.Logger.Error("kill switch", "err", err)
		// The switch itself is stored before flattening; report both.
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "kill_switch": k})
		return
	}
	writeJSON(w, http.StatusOK, k)
}

func (s *server) reconcileNow(w http.ResponseWriter, r *http.Request) {
	st, err := s.guards().Reconcile(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "reconciliation failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *server) reconcileClear(w http.ResponseWriter, r *http.Request) {
	st, err := s.guards().ClearHalt(r.Context())
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, "safeguards", "reconcile_halt_cleared", nil)
	writeJSON(w, http.StatusOK, st)
}

func (s *server) liveReadiness(w http.ResponseWriter, r *http.Request) {
	rd, err := s.guards().Readiness(r.Context())
	if err != nil {
		s.o.Logger.Error("live readiness", "err", err)
		writeError(w, http.StatusInternalServerError, "could not build the readiness checklist")
		return
	}
	writeJSON(w, http.StatusOK, rd)
}
