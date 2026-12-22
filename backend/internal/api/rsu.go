package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/jhedlund79/gopher-capital/backend/internal/rsu"
)

// registerRSU serves the company stock tracker (D-069). The audit log records
// that something changed, never amounts.
//
//	GET    /api/v1/rsu             vests, sales, holding periods, share of savings
//	PUT    /api/v1/rsu/settings    {"symbol": "AXP", "other_savings_cents": 5000000}
//	POST   /api/v1/rsu/vests       add a vest (withheld null = not known yet)
//	PUT    /api/v1/rsu/vests/{id}  change it
//	DELETE /api/v1/rsu/vests/{id}  delete it and its sales
//	POST   /api/v1/rsu/sales       {"vest_id": 1, "date": "...", "shares": 5, "proceeds_cents": 150000}
//	DELETE /api/v1/rsu/sales/{id}
//	POST   /api/v1/rsu/import      {"content": "<base64>", "apply": false}: preview or import a downloaded file
func (s *server) registerRSU(mux *http.ServeMux) {
	t := s.o.RSU
	if t == nil {
		return
	}
	fail := func(w http.ResponseWriter, err error) {
		var in rsu.InputError
		switch {
		case errors.Is(err, rsu.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case errors.As(err, &in):
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			s.o.Logger.Error("company stock tracker", "err", err)
			writeError(w, http.StatusInternalServerError, "the company stock data could not be read or saved")
		}
	}
	view := func(w http.ResponseWriter, r *http.Request) {
		v, err := t.View(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
	done := func(w http.ResponseWriter, r *http.Request, action string, err error) {
		if err != nil {
			fail(w, err)
			return
		}
		if s.o.Auditor != nil {
			s.o.Auditor.Record(r.Context(), "rsu", action, "{}")
		}
		view(w, r)
	}
	decode := func(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return false
		}
		return true
	}
	withID := func(fn func(w http.ResponseWriter, r *http.Request, id int64)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id < 1 {
				writeError(w, http.StatusBadRequest, "bad id")
				return
			}
			fn(w, r, id)
		}
	}
	type vestBody struct {
		Date     string          `json:"date"`
		Grant    string          `json:"grant"`
		Shares   json.RawMessage `json:"shares"`
		Withheld json.RawMessage `json:"withheld"`
		Price    json.RawMessage `json:"price"`
	}
	vest := func(w http.ResponseWriter, r *http.Request) (rsu.Vest, bool) {
		var b vestBody
		if !decode(w, r, 4<<10, &b) {
			return rsu.Vest{}, false
		}
		v := rsu.Vest{Date: b.Date, Grant: b.Grant}
		for _, f := range []struct {
			raw json.RawMessage
			to  json.Unmarshaler
		}{{b.Shares, &v.Shares}, {b.Withheld, &v.Withheld}, {b.Price, &v.Price}} {
			if len(f.raw) == 0 || string(f.raw) == "null" {
				continue
			}
			if err := f.to.UnmarshalJSON(f.raw); err != nil {
				writeError(w, http.StatusBadRequest, "shares and price must be numbers")
				return rsu.Vest{}, false
			}
		}
		v.WithheldKnown = len(b.Withheld) > 0 && string(b.Withheld) != "null"
		return v, true
	}

	mux.HandleFunc("GET /api/v1/rsu", func(w http.ResponseWriter, r *http.Request) {
		// Private numbers: without read auth they need the token, unless the
		// request comes from this computer and under its own name (not from a
		// website that points its name here).
		if !s.o.ReadAuth && !(loopbackHost(r.Host) && loopbackRemote(r.RemoteAddr)) && !signedIn(r, s.o.APIToken) {
			writeError(w, http.StatusUnauthorized, "sign in with the API token to see this from another device")
			return
		}
		view(w, r)
	})
	mux.HandleFunc("PUT /api/v1/rsu/settings", func(w http.ResponseWriter, r *http.Request) {
		var b rsu.Settings
		if decode(w, r, 4<<10, &b) {
			done(w, r, "settings", t.SetSettings(r.Context(), b))
		}
	})
	mux.HandleFunc("POST /api/v1/rsu/vests", func(w http.ResponseWriter, r *http.Request) {
		if v, ok := vest(w, r); ok {
			done(w, r, "vest_added", t.SaveVest(r.Context(), v))
		}
	})
	mux.HandleFunc("PUT /api/v1/rsu/vests/{id}", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		if v, ok := vest(w, r); ok {
			v.ID = id
			done(w, r, "vest_changed", t.SaveVest(r.Context(), v))
		}
	}))
	mux.HandleFunc("DELETE /api/v1/rsu/vests/{id}", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		done(w, r, "vest_deleted", t.DeleteVest(r.Context(), id))
	}))
	mux.HandleFunc("POST /api/v1/rsu/sales", func(w http.ResponseWriter, r *http.Request) {
		var b rsu.Sale
		if decode(w, r, 4<<10, &b) {
			done(w, r, "sale_added", t.AddSale(r.Context(), b))
		}
	})
	mux.HandleFunc("DELETE /api/v1/rsu/sales/{id}", withID(func(w http.ResponseWriter, r *http.Request, id int64) {
		done(w, r, "sale_deleted", t.DeleteSale(r.Context(), id))
	}))
	mux.HandleFunc("POST /api/v1/rsu/import", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Content []byte `json:"content"` // base64
			Apply   bool   `json:"apply"`
		}
		if !decode(w, r, rsu.MaxFile*4/3+4<<10, &b) {
			return
		}
		p, err := t.Import(r.Context(), b.Content, b.Apply)
		if err != nil {
			fail(w, err)
			return
		}
		if b.Apply && s.o.Auditor != nil {
			s.o.Auditor.Record(r.Context(), "rsu", "imported", "{}")
		}
		writeJSON(w, http.StatusOK, p)
	})
}
