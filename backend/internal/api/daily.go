package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// registerDaily serves the daily strategies on free data (research with
// virtual money, D-067):
//
//	GET  /api/v1/daily              rules, job status, latest backtest and paper run
//	POST /api/v1/daily/backtest     test every rule on all daily history (background)
//	POST /api/v1/daily/paper/start  follow a rule forward {"rule": "rotation", "capital_cents": 100000, "replace": false}
//	POST /api/v1/daily/paper/stop   stop it (history is kept)
func (s *server) registerDaily(mux *http.ServeMux) {
	d := s.o.Daily
	if d == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/daily", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, d.View())
	})
	reply := func(w http.ResponseWriter, err error) {
		switch {
		case errors.Is(err, daily.ErrUnavailable):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, daily.ErrBusy), errors.Is(err, daily.ErrPaperExists), errors.Is(err, daily.ErrNoPaper):
			writeError(w, http.StatusConflict, err.Error())
		case err != nil:
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			writeJSON(w, http.StatusAccepted, d.View())
		}
	}
	mux.HandleFunc("POST /api/v1/daily/backtest", func(w http.ResponseWriter, r *http.Request) {
		reply(w, d.StartBacktest())
	})
	mux.HandleFunc("POST /api/v1/daily/paper/start", func(w http.ResponseWriter, r *http.Request) {
		body := struct {
			Rule         string      `json:"rule"`
			CapitalCents money.Cents `json:"capital_cents"`
			Replace      bool        `json:"replace"`
		}{Rule: daily.Rules[0].ID, CapitalCents: 100_000}
		if r.ContentLength != 0 {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
				return
			}
		}
		reply(w, d.StartPaper(r.Context(), body.Rule, body.CapitalCents, body.Replace))
	})
	mux.HandleFunc("POST /api/v1/daily/paper/stop", func(w http.ResponseWriter, r *http.Request) {
		reply(w, d.StopPaper(r.Context()))
	})
}
