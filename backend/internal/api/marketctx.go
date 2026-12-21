package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jhedlund79/microtrader-ai/backend/internal/news"
	"github.com/jhedlund79/microtrader-ai/backend/internal/regime"
)

// MarketContext is the market regime filter and news cache.
type MarketContext interface {
	Regime(ctx context.Context) regime.Regime
	RegimeConfig() regime.Config
	NewsConfig() news.Config
	NewsAvailable() bool
	UpdateConfig(ctx context.Context, rc *regime.Config, nc *news.Config) error
	News(ctx context.Context, symbols []string, limit int) ([]news.SymbolNews, error)
	RefreshNews(ctx context.Context, symbols []string) news.RefreshReport
}

func (s *server) registerMarketContext(mux *http.ServeMux) {
	if s.o.MarketContext == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/market-context", s.getMarketContext)
	mux.HandleFunc("PUT /api/v1/market-context/settings", s.putMarketContextSettings)
	mux.HandleFunc("GET /api/v1/news", s.listNews)
	mux.HandleFunc("GET /api/v1/news/{symbol}", s.symbolNews)
	mux.HandleFunc("POST /api/v1/news/refresh", s.refreshNews)
}

// MarketContextView is the body of GET /api/v1/market-context.
type MarketContextView struct {
	Regime        regime.Regime `json:"regime"`
	RegimeConfig  regime.Config `json:"regime_config"`
	NewsConfig    news.Config   `json:"news_config"`
	NewsAvailable bool          `json:"news_available"`
}

func (s *server) marketContextView(ctx context.Context) MarketContextView {
	m := s.o.MarketContext
	return MarketContextView{Regime: m.Regime(ctx), RegimeConfig: m.RegimeConfig(), NewsConfig: m.NewsConfig(), NewsAvailable: m.NewsAvailable()}
}

func (s *server) getMarketContext(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.marketContextView(r.Context()))
}

func (s *server) putMarketContextSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Regime *regime.Config `json:"regime"`
		News   *news.Config   `json:"news"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14))
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "body must be {\"regime\": {...}, \"news\": {...}}: "+err.Error())
		return
	}
	if err := s.o.MarketContext.UpdateConfig(r.Context(), body.Regime, body.News); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.o.Auditor != nil {
		b, _ := json.Marshal(body)
		s.o.Auditor.Record(r.Context(), "settings", "market_context_updated", string(b))
	}
	writeJSON(w, http.StatusOK, s.marketContextView(r.Context()))
}

var newsSymbolRE = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)

func (s *server) newsSymbols(raw string) ([]string, error) {
	if raw == "" {
		return s.symbols(nil), nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		if !newsSymbolRE.MatchString(p) {
			return nil, fmt.Errorf("invalid symbol %q", p)
		}
		out = append(out, p)
	}
	if len(out) > 50 {
		return nil, fmt.Errorf("at most 50 symbols")
	}
	return out, nil
}

func newsLimit(r *http.Request, def, maxV int) int {
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		return min(n, maxV)
	}
	return def
}

func (s *server) listNews(w http.ResponseWriter, r *http.Request) {
	syms, err := s.newsSymbols(r.URL.Query().Get("symbols"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := s.o.MarketContext.News(r.Context(), syms, newsLimit(r, 5, 50))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"symbols": out, "available": s.o.MarketContext.NewsAvailable(),
		"config": s.o.MarketContext.NewsConfig()})
}

func (s *server) symbolNews(w http.ResponseWriter, r *http.Request) {
	sym := strings.ToUpper(r.PathValue("symbol"))
	if !newsSymbolRE.MatchString(sym) {
		writeError(w, http.StatusBadRequest, "invalid symbol")
		return
	}
	out, err := s.o.MarketContext.News(r.Context(), []string{sym}, newsLimit(r, 20, 100))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}

func (s *server) refreshNews(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Symbols []string `json:"symbols"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "body must be {\"symbols\": [...]}")
			return
		}
	}
	syms, err := s.newsSymbols(strings.Join(body.Symbols, ","))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !s.o.MarketContext.NewsAvailable() {
		writeError(w, http.StatusConflict, "news needs Alpaca API keys in .env")
		return
	}
	writeJSON(w, http.StatusOK, s.o.MarketContext.RefreshNews(r.Context(), syms))
}
