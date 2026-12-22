package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
)

// AIOptions configures the AI endpoints.
type AIOptions struct {
	Analyzer *ai.Analyzer
	BaseURL  string
}

func (s *server) registerAI(mux *http.ServeMux) {
	if s.o.AI == nil || s.o.AI.Analyzer == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/ai/status", s.aiStatus)
	mux.HandleFunc("GET /api/v1/ai/analyses", s.aiAnalyses)
	mux.HandleFunc("GET /api/v1/ai/models/stats", s.aiModelStats)
}

// AIStatusResponse is the body of GET /api/v1/ai/status.
type AIStatusResponse struct {
	Mode           ai.Mode        `json:"mode"`
	Model          string         `json:"model"`
	Provider       string         `json:"provider"`
	MinConfidence  float64        `json:"min_confidence"`
	Reachable      bool           `json:"reachable"`
	ModelInstalled bool           `json:"model_installed"`
	Installed      []ai.ModelInfo `json:"installed_models"`
	Error          string         `json:"error,omitempty"`
	PromptVersion  string         `json:"prompt_version"`
	NumCtx         int            `json:"num_ctx"`
}

func (s *server) aiStatus(w http.ResponseWriter, r *http.Request) {
	a := s.o.AI.Analyzer
	resp := AIStatusResponse{Mode: a.Mode(), Model: a.Model(), Provider: "ollama", MinConfidence: a.MinConfidence(),
		Installed: []ai.ModelInfo{}, PromptVersion: ai.PromptVersion, NumCtx: a.NumCtx()}
	if a.Mode() != ai.ModeOff {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		models, err := a.Models(ctx)
		if err != nil {
			resp.Error = err.Error()
		} else {
			resp.Reachable, resp.Installed = true, models
			for _, m := range models {
				if m.Name == a.Model() || strings.TrimSuffix(m.Name, ":latest") == a.Model() {
					resp.ModelInstalled = true
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *server) aiAnalyses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sym := strings.ToUpper(q.Get("symbol"))
	if sym != "" && !symbolParamRE.MatchString(sym) {
		writeError(w, http.StatusBadRequest, "invalid symbol")
		return
	}
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, http.StatusBadRequest, "limit must be 1..500")
			return
		}
		limit = n
	}
	list, err := s.o.AI.Analyzer.Store().ListAnalyses(r.Context(), sym, limit)
	if err != nil {
		s.o.Logger.Error("list analyses", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list analyses")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"analyses": list})
}

func (s *server) aiModelStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.o.AI.Analyzer.Store().ModelStats(r.Context())
	if err != nil {
		s.o.Logger.Error("model stats", "err", err)
		writeError(w, http.StatusInternalServerError, "could not compute model stats")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": stats})
}
