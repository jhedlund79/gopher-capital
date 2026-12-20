package api

import (
	"context"
	"net/http"
	"time"
)

// SetupStep is one first-run check. It carries booleans and short messages
// only: never key values, tokens or other secrets.
type SetupStep struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	OK       bool   `json:"ok"`
	Required bool   `json:"required"`
	// Skipped is true when the check could not run because an earlier
	// step failed (for example market data without Alpaca keys).
	Skipped bool   `json:"skipped,omitempty"`
	Message string `json:"message"`
}

// SetupStatus is the body of GET /api/v1/setup/status.
type SetupStatus struct {
	// Complete is true when every required step passes.
	Complete bool `json:"complete"`
	// AllOK is true when every step, including recommended ones, passes.
	AllOK     bool        `json:"all_ok"`
	CheckedAt string      `json:"checked_at"`
	Steps     []SetupStep `json:"steps"`
}

// SetupChecker runs the first-run checks. It must bound its own network
// calls; the handler adds an overall timeout as well.
type SetupChecker func(ctx context.Context) []SetupStep

func (s *server) registerSetup(mux *http.ServeMux) {
	if s.o.Setup == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/setup/status", s.setupStatus)
}

func (s *server) setupStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	steps := s.o.Setup(ctx)
	if steps == nil {
		steps = []SetupStep{}
	}
	writeJSON(w, http.StatusOK, Summarize(steps, s.o.Now()))
}

// Summarize computes Complete and AllOK for steps.
func Summarize(steps []SetupStep, now time.Time) SetupStatus {
	st := SetupStatus{Complete: true, AllOK: true, CheckedAt: now.UTC().Format(time.RFC3339), Steps: steps}
	for _, x := range steps {
		if !x.OK {
			st.AllOK = false
			if x.Required {
				st.Complete = false
			}
		}
	}
	return st
}
