package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/invest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// registerInvest serves the owner's paper portfolios (virtual money, D-070):
//
//	GET    /api/v1/portfolios                        all portfolios and the ready-made mixes
//	POST   /api/v1/portfolios                        start one; its mix is bought at the next close
//	DELETE /api/v1/portfolios/{id}                   delete one with its history
//	POST   /api/v1/portfolios/{id}/orders            buy or sell at the next close, or buy now
//	POST   /api/v1/portfolios/{id}/orders/now        make the waiting purchases at current prices
//	DELETE /api/v1/portfolios/{id}/orders/{order}    cancel a waiting order
//	POST   /api/v1/portfolios/simulate               what a mix would have done in the past
func (s *server) registerInvest(mux *http.ServeMux) {
	v := s.o.Invest
	if v == nil {
		return
	}
	fail := func(w http.ResponseWriter, err error) {
		var in invest.InputError
		switch {
		case errors.As(err, &in):
			writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, invest.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, invest.ErrBusy):
			writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, invest.ErrUnavailable):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		default:
			s.o.Logger.Error("paper portfolios", "err", err)
			writeError(w, http.StatusBadGateway, "that did not work: "+err.Error())
		}
	}
	done := func(w http.ResponseWriter, r *http.Request, action string, err error) {
		if err != nil {
			fail(w, err)
			return
		}
		if s.o.Auditor != nil {
			s.o.Auditor.Record(r.Context(), "portfolio", action, "{}")
		}
		writeJSON(w, http.StatusOK, v.View())
	}
	decode := func(w http.ResponseWriter, r *http.Request, body any) bool {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return false
		}
		return true
	}
	id := func(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
		n, err := strconv.ParseInt(r.PathValue(name), 10, 64)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid "+name)
			return 0, false
		}
		return n, true
	}
	// Prices are downloaded within the request, inside the server's write timeout.
	limit := func(r *http.Request) (context.Context, context.CancelFunc) {
		return context.WithTimeout(r.Context(), 25*time.Second)
	}

	mux.HandleFunc("GET /api/v1/portfolios", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, v.View())
	})
	mux.HandleFunc("POST /api/v1/portfolios", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name      string          `json:"name"`
			Capital   money.Cents     `json:"capital_cents"`
			Days      int             `json:"days"` // 0 = no end
			Holdings  []invest.Target `json:"holdings"`
			Rebalance string          `json:"rebalance"`
			Now       bool            `json:"now"` // buy at current prices
		}
		b.Rebalance = "none"
		if !decode(w, r, &b) {
			return
		}
		ctx, cancel := limit(r)
		defer cancel()
		create := v.Create
		if b.Now {
			create = v.CreateNow
		}
		_, err := create(ctx, b.Name, b.Capital, b.Holdings, b.Rebalance, b.Days)
		done(w, r, "created", err)
	})
	mux.HandleFunc("DELETE /api/v1/portfolios/{id}", func(w http.ResponseWriter, r *http.Request) {
		if n, ok := id(w, r, "id"); ok {
			done(w, r, "deleted", v.Delete(r.Context(), n))
		}
	})
	mux.HandleFunc("POST /api/v1/portfolios/{id}/orders", func(w http.ResponseWriter, r *http.Request) {
		n, ok := id(w, r, "id")
		if !ok {
			return
		}
		var b struct {
			Symbol string      `json:"symbol"`
			Side   string      `json:"side"`
			Amount money.Cents `json:"amount_cents"`
			All    bool        `json:"all"`
			Now    bool        `json:"now"` // buy at the current price
			// Request makes a purchase right away safe to repeat.
			Request string `json:"request_id"`
		}
		if !decode(w, r, &b) {
			return
		}
		if b.Now && (b.Side != "buy" || b.All) {
			writeError(w, http.StatusBadRequest, "only a purchase of an amount can be made right now; sales are made at the next close")
			return
		}
		ctx, cancel := limit(r)
		defer cancel()
		if b.Now {
			done(w, r, "bought_now", v.BuyNow(ctx, n, b.Symbol, b.Amount, b.Request))
			return
		}
		done(w, r, "order_placed", v.Place(ctx, n, invest.Order{Symbol: b.Symbol, Side: b.Side, Amount: b.Amount, All: b.All}))
	})
	mux.HandleFunc("POST /api/v1/portfolios/{id}/orders/now", func(w http.ResponseWriter, r *http.Request) {
		if n, ok := id(w, r, "id"); ok {
			ctx, cancel := limit(r)
			defer cancel()
			done(w, r, "bought_now", v.FillNow(ctx, n))
		}
	})
	mux.HandleFunc("DELETE /api/v1/portfolios/{id}/orders/{order}", func(w http.ResponseWriter, r *http.Request) {
		n, ok := id(w, r, "id")
		if !ok {
			return
		}
		if o, ok := id(w, r, "order"); ok {
			done(w, r, "order_cancelled", v.Cancel(r.Context(), n, o))
		}
	})
	mux.HandleFunc("POST /api/v1/portfolios/simulate", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Holdings  []invest.Target `json:"holdings"`
			Rebalance string          `json:"rebalance"`
			Years     int             `json:"years"`
		}
		b.Rebalance, b.Years = "none", 5
		if !decode(w, r, &b) {
			return
		}
		ctx, cancel := limit(r)
		defer cancel()
		res, err := v.Simulate(ctx, b.Holdings, b.Rebalance, b.Years)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
}
