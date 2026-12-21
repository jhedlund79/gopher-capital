package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/jhedlund79/microtrader-ai/backend/internal/screener"
)

// ScreenerUniverse explains where the symbols being scanned come from.
type ScreenerUniverse struct {
	Pinned    []string `json:"pinned"`    // the watchlist from Settings / MARKET_SYMBOLS
	Picks     []string `json:"picks"`     // today's screener picks in use
	Positions []string `json:"positions"` // open positions (always kept)
	Effective []string `json:"effective"` // what the scanner and poller use
}

// ScreenerView is the GET /api/v1/screener response.
type ScreenerView struct {
	// Available is false when no market-data provider with a screener is
	// configured (e.g. Alpaca keys missing).
	Available bool             `json:"available"`
	Config    screener.Config  `json:"config"`
	Last      *screener.Result `json:"last"`
	Universe  ScreenerUniverse `json:"universe"`
	// NextRun describes the next scheduled run (exchange time), if any.
	NextRun string `json:"next_run,omitempty"`
	Running bool   `json:"running"`
}

// ScreenerOptions wires the screener endpoints.
type ScreenerOptions struct {
	View func(ctx context.Context) ScreenerView
	Run  func(ctx context.Context) (*screener.Result, error)
}

func (s *server) registerScreener(mux *http.ServeMux) {
	o := s.o.Screener
	if o == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/screener", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, o.View(r.Context()))
	})
	mux.HandleFunc("POST /api/v1/screener/run", func(w http.ResponseWriter, r *http.Request) {
		res, err := o.Run(r.Context())
		switch {
		case errors.Is(err, screener.ErrUnavailable):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, screener.ErrDisabled), errors.Is(err, screener.ErrBusy):
			writeError(w, http.StatusConflict, err.Error())
		case err != nil:
			writeError(w, http.StatusInternalServerError, err.Error())
		default:
			writeJSON(w, http.StatusOK, map[string]any{"result": res, "screener": o.View(r.Context())})
		}
	})
}
