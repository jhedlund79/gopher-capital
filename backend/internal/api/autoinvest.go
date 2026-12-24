package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/autoinvest"
	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// registerAutoinvest serves monthly investing in its own account (D-077):
//
//	GET  /api/v1/autoinvest          plans, lock, holdings, purchases
//	PUT  /api/v1/autoinvest/plan     save one plan and the total limit; more disarms
//	DELETE /api/v1/autoinvest/plan/{id}  remove a plan that holds nothing
//	POST /api/v1/autoinvest/arm      allow real purchases (exact phrase)
//	POST /api/v1/autoinvest/disarm   stop them
//	POST /api/v1/autoinvest/buy      one plan's purchase of this month right away
//	POST /api/v1/autoinvest/sell     sell one holding of a plan and pause that plan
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
	serve := func(w http.ResponseWriter, r *http.Request, run func(ctx context.Context, dec *json.Decoder) error) {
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
	}
	change := func(pattern string, run func(ctx context.Context, dec *json.Decoder) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { serve(w, r, run) })
	}
	simple := func(run func(ctx context.Context) error) func(context.Context, *json.Decoder) error {
		return func(ctx context.Context, _ *json.Decoder) error { return run(ctx) }
	}
	change("PUT /api/v1/autoinvest/plan", func(ctx context.Context, dec *json.Decoder) error {
		var b struct {
			ID       int             `json:"id"` // 0 for a new plan
			Name     string          `json:"name"`
			Holdings []invest.Target `json:"holdings"`
			Amount   money.Cents     `json:"amount_cents"`
			Limit    money.Cents     `json:"limit_cents"` // of all plans together
			Day      int             `json:"day"`
			On       bool            `json:"on"`
		}
		if err := dec.Decode(&b); err != nil {
			return badJSON{err}
		}
		return v.SavePlan(ctx, autoinvest.Plan{ID: b.ID, Name: b.Name, Targets: b.Holdings, Amount: b.Amount, Day: b.Day, On: b.On}, b.Limit)
	})
	mux.HandleFunc("DELETE /api/v1/autoinvest/plan/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusNotFound, "no such plan")
			return
		}
		serve(w, r, func(ctx context.Context, _ *json.Decoder) error { return v.RemovePlan(ctx, id) })
	})
	change("POST /api/v1/autoinvest/arm", func(ctx context.Context, dec *json.Decoder) error {
		var b struct {
			Phrase string  `json:"phrase"`
			Plans  []shown `json:"plans"`
		}
		if err := dec.Decode(&b); err != nil {
			return badJSON{err}
		}
		seen := make([]autoinvest.Plan, len(b.Plans))
		for i, p := range b.Plans {
			seen[i] = p.plan()
		}
		return v.Arm(ctx, b.Phrase, seen)
	})
	change("POST /api/v1/autoinvest/disarm", simple(func(ctx context.Context) error { return v.Disarm(ctx, "api") }))
	change("POST /api/v1/autoinvest/buy", func(ctx context.Context, dec *json.Decoder) error {
		var b shown
		if err := dec.Decode(&b); err != nil {
			return badJSON{err}
		}
		return v.BuyNow(ctx, b.plan())
	})
	change("POST /api/v1/autoinvest/accept", simple(v.Accept))
	change("POST /api/v1/autoinvest/sell", func(ctx context.Context, dec *json.Decoder) error {
		var b struct {
			Plan   int    `json:"plan"`
			Symbol string `json:"symbol"`
		}
		if err := dec.Decode(&b); err != nil {
			return badJSON{err}
		}
		return v.Sell(ctx, b.Plan, b.Symbol)
	})
}

type badJSON struct{ error }

// shown is a plan as the owner saw it when they confirmed something.
type shown struct {
	ID       int             `json:"id"`
	Holdings []invest.Target `json:"holdings"`
	Amount   money.Cents     `json:"amount_cents"`
}

func (p shown) plan() autoinvest.Plan {
	return autoinvest.Plan{ID: p.ID, Targets: p.Holdings, Amount: p.Amount}
}
