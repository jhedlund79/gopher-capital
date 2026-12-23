package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/autoinvest"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// registerAutoinvest serves monthly investing in its own account (D-077):
//
//	GET  /api/v1/autoinvest          plan, lock, holdings, purchases
//	PUT  /api/v1/autoinvest/plan     save the plan; raising it disarms
//	POST /api/v1/autoinvest/arm      allow real purchases (exact phrase)
//	POST /api/v1/autoinvest/disarm   stop them
//	POST /api/v1/autoinvest/buy      this month's purchase right away
//	POST /api/v1/autoinvest/sell     sell one holding and pause the plan
//	POST /api/v1/autoinvest/accept   take the account as it is after a halt
func (s *server) registerAutoinvest(mux *http.ServeMux) {
	v := s.o.Autoinvest
	if v == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/autoinvest", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, v.View(r.Context()))
	})
	// Not cut short when the page is closed: an order must be booked.
	change := func(pattern string, run func(ctx context.Context, dec *json.Decoder) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 25*time.Second)
			defer cancel()
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
			dec.DisallowUnknownFields()
			err := run(ctx, dec)
			var in autoinvest.InputError
			var bad badJSON
			switch {
			case errors.As(err, &bad):
				writeError(w, http.StatusBadRequest, "invalid JSON: "+bad.Error())
			case errors.As(err, &in):
				writeError(w, http.StatusConflict, in.Error())
			case err != nil:
				s.o.Logger.Error("monthly investing", "err", err)
				writeError(w, http.StatusBadGateway, "that did not work: "+err.Error())
			default:
				writeJSON(w, http.StatusOK, v.View(ctx))
			}
		})
	}
	simple := func(run func(ctx context.Context) error) func(context.Context, *json.Decoder) error {
		return func(ctx context.Context, _ *json.Decoder) error { return run(ctx) }
	}
	change("PUT /api/v1/autoinvest/plan", func(ctx context.Context, dec *json.Decoder) error {
		var b struct {
			Holdings []invest.Target `json:"holdings"`
			Amount   money.Cents     `json:"amount_cents"`
			Limit    money.Cents     `json:"limit_cents"`
			Day      int             `json:"day"`
			On       bool            `json:"on"`
		}
		if err := dec.Decode(&b); err != nil {
			return badJSON{err}
		}
		return v.SavePlan(ctx, autoinvest.Plan{Targets: b.Holdings, Amount: b.Amount, Limit: b.Limit, Day: b.Day, On: b.On})
	})
	change("POST /api/v1/autoinvest/arm", func(ctx context.Context, dec *json.Decoder) error {
		var b struct {
			Phrase   string          `json:"phrase"`
			Holdings []invest.Target `json:"holdings"` // as shown to the owner
		}
		if err := dec.Decode(&b); err != nil {
			return badJSON{err}
		}
		return v.Arm(ctx, b.Phrase, autoinvest.Plan{Targets: b.Holdings})
	})
	change("POST /api/v1/autoinvest/disarm", simple(func(ctx context.Context) error { return v.Disarm(ctx, "api") }))
	change("POST /api/v1/autoinvest/buy", func(ctx context.Context, dec *json.Decoder) error {
		var b struct { // as shown to the owner
			Holdings []invest.Target `json:"holdings"`
			Amount   money.Cents     `json:"amount_cents"`
		}
		if err := dec.Decode(&b); err != nil {
			return badJSON{err}
		}
		return v.BuyNow(ctx, autoinvest.Plan{Targets: b.Holdings, Amount: b.Amount})
	})
	change("POST /api/v1/autoinvest/accept", simple(v.Accept))
	change("POST /api/v1/autoinvest/sell", func(ctx context.Context, dec *json.Decoder) error {
		var b struct {
			Symbol string `json:"symbol"`
		}
		if err := dec.Decode(&b); err != nil {
			return badJSON{err}
		}
		return v.Sell(ctx, b.Symbol)
	})
}

type badJSON struct{ error }
