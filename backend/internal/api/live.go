package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// LiveOptions serves the real-money lock (D-057): GET /api/v1/live,
// POST /api/v1/live/arm and POST /api/v1/live/disarm. The POSTs need the
// bearer token like every state-changing call; arming also needs the exact
// phrase and every readiness requirement met. Never returns keys.
// POST /api/v1/live/buy and /live/sell are the owner's own orders (D-072);
// buying needs live trading armed, or logs the order in dry run.
type LiveOptions struct {
	Status func(ctx context.Context) (any, error)
	Arm    func(ctx context.Context, phrase, source string) (any, error)
	Disarm func(ctx context.Context, reason, source string) (any, error)
	// Limits changes how much real money the strategy and purchases by hand
	// may each use; raising one disarms.
	Limits func(ctx context.Context, strategy, manual money.Cents) (any, error)
	Buy    func(ctx context.Context, id, symbol string, amount money.Cents) (LiveOrder, error)
	Sell   func(ctx context.Context, symbol string) (LiveOrder, error)
}

// LiveOrder is what became of an order by hand.
type LiveOrder struct {
	Status  string `json:"status"` // sent | dry_run
	Symbol  string `json:"symbol"`
	Qty     string `json:"qty,omitempty"`
	Filled  string `json:"filled_qty,omitempty"`
	Message string `json:"message"`
}

func (s *server) registerLive(mux *http.ServeMux) {
	o := s.o.Live
	if o == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/live", func(w http.ResponseWriter, r *http.Request) {
		v, err := o.Status(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "live status unavailable")
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	type body struct {
		Phrase string `json:"phrase"`
		Reason string `json:"reason"`
		Source string `json:"source"`
	}
	read := func(w http.ResponseWriter, r *http.Request) (body, bool) {
		var b body
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return b, false
		}
		if b.Source != "cli" {
			b.Source = "api"
		}
		return b, true
	}
	mux.HandleFunc("POST /api/v1/live/arm", func(w http.ResponseWriter, r *http.Request) {
		b, ok := read(w, r)
		if !ok {
			return
		}
		v, err := o.Arm(r.Context(), b.Phrase, b.Source)
		if err != nil {
			s.audit(r, "live", "live_arm_refused", map[string]any{"source": b.Source, "error": err.Error()})
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	mux.HandleFunc("POST /api/v1/live/disarm", func(w http.ResponseWriter, r *http.Request) {
		b, ok := read(w, r)
		if !ok {
			return
		}
		v, err := o.Disarm(r.Context(), b.Reason, b.Source)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "disarm failed: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	})
	if o.Limits != nil {
		mux.HandleFunc("PUT /api/v1/live/limits", func(w http.ResponseWriter, r *http.Request) {
			var b struct {
				Strategy *money.Cents `json:"strategy_cents"`
				Manual   *money.Cents `json:"manual_cents"`
			}
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&b); err != nil || b.Strategy == nil || b.Manual == nil {
				writeError(w, http.StatusBadRequest, "strategy_cents and manual_cents are required")
				return
			}
			v, err := o.Limits(r.Context(), *b.Strategy, *b.Manual)
			if err != nil {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, v)
		})
	}
	// Not cut short when the page is closed: an order must be booked.
	order := func(w http.ResponseWriter, r *http.Request, send func(ctx context.Context, id, symbol string, amount money.Cents) (LiveOrder, error)) {
		var b struct {
			ID     string      `json:"request_id"`
			Symbol string      `json:"symbol"`
			Amount money.Cents `json:"amount_cents"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&b); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 25*time.Second)
		defer cancel()
		v, err := send(ctx, b.ID, b.Symbol, b.Amount)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
	if o.Buy != nil {
		mux.HandleFunc("POST /api/v1/live/buy", func(w http.ResponseWriter, r *http.Request) { order(w, r, o.Buy) })
	}
	if o.Sell != nil {
		mux.HandleFunc("POST /api/v1/live/sell", func(w http.ResponseWriter, r *http.Request) {
			order(w, r, func(ctx context.Context, _, symbol string, _ money.Cents) (LiveOrder, error) {
				return o.Sell(ctx, symbol)
			})
		})
	}
}
