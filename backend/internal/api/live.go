package api

import (
	"context"
	"encoding/json"
	"net/http"
)

// LiveOptions serves the real-money lock (D-057): GET /api/v1/live,
// POST /api/v1/live/arm and POST /api/v1/live/disarm. The POSTs need the
// bearer token like every state-changing call; arming also needs the exact
// phrase and every readiness requirement met. Never returns keys.
type LiveOptions struct {
	Status func(ctx context.Context) (any, error)
	Arm    func(ctx context.Context, phrase, source string) (any, error)
	Disarm func(ctx context.Context, reason, source string) (any, error)
}

func (s *server) registerLive(mux *http.ServeMux) {
	o := s.o.Live
	if o == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/live", func(w http.ResponseWriter, r *http.Request) {
		v, err := o.Status(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "live status unavailable")
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	type body struct {
		Phrase string `json:"phrase"`
		Reason string `json:"reason"`
		Source string `json:"source"`
	}
	read := func(w http.ResponseWriter, r *http.Request) (body, bool) {
		var b body
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return b, false
		}
		if b.Source != "cli" {
			b.Source = "api"
		}
		return b, true
	}
	mux.HandleFunc("POST /api/v1/live/arm", func(w http.ResponseWriter, r *http.Request) {
		b, ok := read(w, r)
		if !ok {
			return
		}
		v, err := o.Arm(r.Context(), b.Phrase, b.Source)
		if err != nil {
			s.audit(r, "live", "live_arm_refused", map[string]any{"source": b.Source, "error": err.Error()})
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("POST /api/v1/live/disarm", func(w http.ResponseWriter, r *http.Request) {
		b, ok := read(w, r)
		if !ok {
			return
		}
		v, err := o.Disarm(r.Context(), b.Reason, b.Source)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "disarm failed: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
}
