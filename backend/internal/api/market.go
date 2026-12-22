package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// Market is what the API needs from the market-data service.
type Market interface {
	Configured() bool
	Feed() market.Feed
	Limitations() []string
	HistoryFeed() market.Feed
	HistoryNote() string
	Status(ctx context.Context) (market.Status, error)
	SessionReport(ctx context.Context, symbol string, tf market.Timeframe, date string) (market.SeriesReport, []market.Bar, error)
	StoredQuote(ctx context.Context, symbol string) (market.QuoteResult, bool, error)
	Sync(ctx context.Context, r market.SyncRequest) market.SyncReport
}

// MarketOptions configures the market endpoints.
type MarketOptions struct {
	Service   Market
	Symbols   []string
	Timeframe market.Timeframe
	// LastSync returns the background poller's latest report (may be nil).
	LastSync func() *market.SyncReport
	// PollingEnabled reports whether background polling is on.
	PollingEnabled bool
}

var (
	symbolParamRE = regexp.MustCompile(`^[A-Z][A-Z0-9.]{0,9}$`)
	dateParamRE   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

func (s *server) registerMarket(mux *http.ServeMux) {
	if s.o.Market == nil || s.o.Market.Service == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/market/status", s.marketStatus)
	mux.HandleFunc("GET /api/v1/market/bars", s.marketBars)
	mux.HandleFunc("GET /api/v1/market/quotes/latest", s.marketQuote)
	mux.HandleFunc("POST /api/v1/market/sync", s.marketSync)
}

// MarketStatusResponse is the body of GET /api/v1/market/status.
type MarketStatusResponse struct {
	ProviderConfigured bool               `json:"provider_configured"`
	Provider           string             `json:"provider"`
	Feed               market.Feed        `json:"feed"`
	Limitations        []string           `json:"limitations"`
	HistoryFeed        market.Feed        `json:"history_feed"`
	HistoryNote        string             `json:"history_note"`
	Symbols            []string           `json:"symbols"`
	Timeframe          market.Timeframe   `json:"timeframe"`
	PollingEnabled     bool               `json:"polling_enabled"`
	Market             market.Status      `json:"market"`
	LastSync           *market.SyncReport `json:"last_sync,omitempty"`
}

func (s *server) marketStatus(w http.ResponseWriter, r *http.Request) {
	m := s.o.Market
	st, err := m.Service.Status(r.Context())
	if err != nil {
		s.o.Logger.Error("market status", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read market status")
		return
	}
	resp := MarketStatusResponse{
		ProviderConfigured: m.Service.Configured(),
		Provider:           "alpaca",
		Feed:               m.Service.Feed(),
		Limitations:        m.Service.Limitations(),
		HistoryFeed:        m.Service.HistoryFeed(),
		HistoryNote:        m.Service.HistoryNote(),
		Symbols:            s.symbols(m.Symbols),
		Timeframe:          m.Timeframe,
		PollingEnabled:     m.PollingEnabled,
		Market:             st,
	}
	if resp.Limitations == nil {
		resp.Limitations = []string{}
	}
	if m.LastSync != nil {
		resp.LastSync = m.LastSync()
	}
	writeJSON(w, http.StatusOK, resp)
}

// MarketBarsResponse is the body of GET /api/v1/market/bars.
type MarketBarsResponse struct {
	Report market.SeriesReport `json:"report"`
	Bars   []market.Bar        `json:"bars"`
}

func (s *server) marketBars(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sym := strings.ToUpper(q.Get("symbol"))
	if !symbolParamRE.MatchString(sym) {
		writeError(w, http.StatusBadRequest, "symbol is required (e.g. AAPL)")
		return
	}
	tf := market.Timeframe(q.Get("timeframe"))
	if tf == "" {
		tf = s.o.Market.Timeframe
	}
	if _, err := tf.Duration(); err != nil || !tf.Intraday() {
		writeError(w, http.StatusBadRequest, "timeframe must be an intraday bar size such as 5Min")
		return
	}
	date := q.Get("date")
	if date != "" && !dateParamRE.MatchString(date) {
		writeError(w, http.StatusBadRequest, "date must be YYYY-MM-DD")
		return
	}
	rep, bars, err := s.o.Market.Service.SessionReport(r.Context(), sym, tf, date)
	if errors.Is(err, market.ErrNoSession) {
		writeError(w, http.StatusNotFound, "no trading session for that date in the stored calendar (run a market sync first)")
		return
	}
	if err != nil {
		s.o.Logger.Error("market bars", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load bars")
		return
	}
	if bars == nil {
		bars = []market.Bar{}
	}
	writeJSON(w, http.StatusOK, MarketBarsResponse{Report: rep, Bars: bars})
}

func (s *server) marketQuote(w http.ResponseWriter, r *http.Request) {
	sym := strings.ToUpper(r.URL.Query().Get("symbol"))
	if !symbolParamRE.MatchString(sym) {
		writeError(w, http.StatusBadRequest, "symbol is required (e.g. AAPL)")
		return
	}
	qr, ok, err := s.o.Market.Service.StoredQuote(r.Context(), sym)
	if err != nil {
		s.o.Logger.Error("market quote", "err", err)
		writeError(w, http.StatusInternalServerError, "could not load quote")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "no stored quote for "+sym+" (run a market sync first)")
		return
	}
	writeJSON(w, http.StatusOK, qr)
}

// MarketSyncRequest is the optional body of POST /api/v1/market/sync.
type MarketSyncRequest struct {
	Symbols      []string `json:"symbols"`
	Timeframe    string   `json:"timeframe"`
	LookbackDays int      `json:"lookback_days"`
}

func (s *server) marketSync(w http.ResponseWriter, r *http.Request) {
	m := s.o.Market
	if !m.Service.Configured() {
		writeError(w, http.StatusServiceUnavailable, market.ErrNotConfigured.Error())
		return
	}
	var body MarketSyncRequest
	if r.ContentLength != 0 {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	req := market.SyncRequest{Symbols: s.symbols(m.Symbols), Timeframe: m.Timeframe, Lookback: 5 * 24 * time.Hour, Assets: true}
	if len(body.Symbols) > 0 {
		if len(body.Symbols) > 50 {
			writeError(w, http.StatusBadRequest, "at most 50 symbols per sync")
			return
		}
		req.Symbols = nil
		for _, sym := range body.Symbols {
			sym = strings.ToUpper(strings.TrimSpace(sym))
			if !symbolParamRE.MatchString(sym) {
				writeError(w, http.StatusBadRequest, "invalid symbol "+sym)
				return
			}
			req.Symbols = append(req.Symbols, sym)
		}
	}
	if body.Timeframe != "" {
		tf := market.Timeframe(body.Timeframe)
		if _, err := tf.Duration(); err != nil || !tf.Intraday() {
			writeError(w, http.StatusBadRequest, "timeframe must be an intraday bar size such as 5Min")
			return
		}
		req.Timeframe = tf
	}
	if body.LookbackDays != 0 {
		if body.LookbackDays < 1 || body.LookbackDays > 30 {
			writeError(w, http.StatusBadRequest, "lookback_days must be between 1 and 30")
			return
		}
		req.Lookback = time.Duration(body.LookbackDays) * 24 * time.Hour
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	rep := m.Service.Sync(ctx, req)
	if s.o.Auditor != nil {
		details, _ := json.Marshal(map[string]any{"symbols": req.Symbols, "timeframe": req.Timeframe, "ok": rep.OK})
		s.o.Auditor.Record(r.Context(), "market", "sync", string(details))
	}
	code := http.StatusOK
	if !rep.OK {
		code = http.StatusBadGateway
	}
	writeJSON(w, code, rep)
}
