package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jhedlund79/microtrader-ai/backend/internal/longterm"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// registerLongterm serves the long-term picks (research only, D-058):
//
//	GET  /api/v1/longterm           config, job status, latest ranking and backtest
//	PUT  /api/v1/longterm/config    replace the config
//	POST /api/v1/longterm/refresh   start a ranking refresh (background)
//	POST /api/v1/longterm/backtest  start a backtest {"years": 5} (background)
//	POST /api/v1/longterm/portfolio/start  start the paper portfolio {"capital_cents": 100000, "replace": false}
//	POST /api/v1/longterm/portfolio/stop   stop it (history is kept)
func (s *server) registerLongterm(mux *http.ServeMux) {
	lt := s.o.Longterm
	if lt == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/longterm", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, lt.View())
	})
	mux.HandleFunc("PUT /api/v1/longterm/config", func(w http.ResponseWriter, r *http.Request) {
		var c longterm.Config
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		if err := lt.SetConfig(r.Context(), c); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, lt.View())
	})
	start := func(w http.ResponseWriter, err error) {
		switch {
		case errors.Is(err, longterm.ErrUnavailable):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, longterm.ErrBusy), errors.Is(err, longterm.ErrPortfolioExists), errors.Is(err, longterm.ErrNoPortfolio):
			writeError(w, http.StatusConflict, err.Error())
		case err != nil:
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			writeJSON(w, http.StatusAccepted, lt.View())
		}
	}
	mux.HandleFunc("POST /api/v1/longterm/refresh", func(w http.ResponseWriter, r *http.Request) {
		start(w, lt.StartRanking())
	})
	mux.HandleFunc("POST /api/v1/longterm/backtest", func(w http.ResponseWriter, r *http.Request) {
		body := struct {
			Years int `json:"years"`
		}{Years: 5}
		if r.ContentLength != 0 {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
				return
			}
		}
		start(w, lt.StartBacktest(body.Years))
	})
	mux.HandleFunc("POST /api/v1/longterm/portfolio/start", func(w http.ResponseWriter, r *http.Request) {
		body := struct {
			CapitalCents money.Cents `json:"capital_cents"`
			Replace      bool        `json:"replace"`
		}{CapitalCents: 100_000}
		if r.ContentLength != 0 {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
				return
			}
		}
		start(w, lt.StartPortfolio(r.Context(), body.CapitalCents, body.Replace))
	})
	mux.HandleFunc("POST /api/v1/longterm/portfolio/stop", func(w http.ResponseWriter, r *http.Request) {
		start(w, lt.StopPortfolio(r.Context()))
	})
}
