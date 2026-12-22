package api

import (
	"context"
	"net/http"

	"github.com/jhedlund79/gopher-capital/backend/internal/profiles"
	"github.com/jhedlund79/gopher-capital/backend/internal/settings"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// ProfilesOptions configures the risk-profile endpoints.
type ProfilesOptions struct {
	// Current returns the live risk settings and strategy parameters.
	Current func() (settings.Risk, strategy.MomentumParams)
	// Bounds are the settings hard bounds (exposure ≤ starting capital).
	Bounds settings.Bounds
	// Apply sets a profile's risk limits and strategy parameters.
	Apply func(ctx context.Context, p profiles.Profile) error
}

// ProfileView is a profile with exactly what applying it would change.
type ProfileView struct {
	profiles.Profile
	Preview           []profiles.Change `json:"preview"`
	Available         bool              `json:"available"`
	UnavailableReason string            `json:"unavailable_reason,omitempty"`
}

// ProfilesResponse is the body of GET /api/v1/profiles.
type ProfilesResponse struct {
	Profiles []ProfileView  `json:"profiles"`
	Match    profiles.Match `json:"match"`
}

func (s *server) registerProfiles(mux *http.ServeMux) {
	if s.o.Profiles == nil || s.o.Profiles.Current == nil || s.o.Profiles.Apply == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/profiles", s.profilesGet)
	mux.HandleFunc("POST /api/v1/profiles/{id}/apply", s.profilesApply)
}

func (s *server) profilesView() ProfilesResponse {
	r, p := s.o.Profiles.Current()
	out := ProfilesResponse{Profiles: []ProfileView{}, Match: profiles.Detect(r, p)}
	for _, pr := range profiles.All() {
		v := ProfileView{Profile: pr, Preview: pr.Preview(r, p), Available: true}
		if err := pr.Validate(s.o.Profiles.Bounds); err != nil {
			v.Available, v.UnavailableReason = false, err.Error()
		}
		out.Profiles = append(out.Profiles, v)
	}
	return out
}

func (s *server) profilesGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.profilesView())
}

func (s *server) profilesApply(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := profiles.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown profile")
		return
	}
	before := s.profilesView().Match
	if err := s.o.Profiles.Apply(r.Context(), p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cur, params := s.o.Profiles.Current()
	s.audit(r, "settings", "apply_profile", map[string]any{"profile": id, "before": before.Profile, "risk": cur, "params": params})
	writeJSON(w, http.StatusOK, s.profilesView())
}
