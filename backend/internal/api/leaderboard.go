package api

import (
	"context"
	"net/http"
	"strconv"

	"github.com/jhedlund79/gopher-capital/backend/internal/leaderboard"
)

// LeaderboardOptions configures GET /api/v1/ai/leaderboard.
type LeaderboardOptions struct {
	Board func(ctx context.Context, days int) (leaderboard.Board, error)
}

func (s *server) registerLeaderboard(mux *http.ServeMux) {
	if s.o.Leaderboard == nil || s.o.Leaderboard.Board == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/ai/leaderboard", s.aiLeaderboard)
}

func (s *server) aiLeaderboard(w http.ResponseWriter, r *http.Request) {
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 365 {
			writeError(w, http.StatusBadRequest, "days must be between 1 and 365")
			return
		}
		days = n
	}
	b, err := s.o.Leaderboard.Board(r.Context(), days)
	if err != nil {
		s.o.Logger.Error("ai leaderboard", "err", err)
		writeError(w, http.StatusInternalServerError, "could not build the leaderboard")
		return
	}
	writeJSON(w, http.StatusOK, b)
}
