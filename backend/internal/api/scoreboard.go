package api

import (
	"context"
	"net/http"

	"github.com/jhedlund79/gopher-capital/backend/internal/scoreboard"
)

// ScoreboardFunc builds the scoreboard.
type ScoreboardFunc func(ctx context.Context) (scoreboard.Board, error)

// registerScoreboard serves GET /api/v1/scoreboard: every strategy next to
// the S&P 500, and how much of the difference luck explains (D-077).
func (s *server) registerScoreboard(mux *http.ServeMux) {
	if s.o.Scoreboard == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/scoreboard", func(w http.ResponseWriter, r *http.Request) {
		b, err := s.o.Scoreboard(r.Context())
		if err != nil {
			s.o.Logger.Error("scoreboard", "err", err)
			writeError(w, http.StatusInternalServerError, "could not build the scoreboard")
			return
		}
		writeJSON(w, http.StatusOK, b)
	})
}
