package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// Mode controls how AI output is used.
type Mode string

const (
	ModeOff      Mode = "off"      // no AI calls (baseline for comparison)
	ModeAdvisory Mode = "advisory" // analyse and record; never affects decisions
	ModeGate     Mode = "gate"     // entries also need a valid BUY at or above MinConfidence; AI can only veto
)

// Analysis is one stored model call, successful or not.
type Analysis struct {
	ID               int64           `json:"id"`
	SignalUID        string          `json:"signal_uid,omitempty"`
	Symbol           string          `json:"symbol"`
	Provider         string          `json:"provider"`
	Model            string          `json:"model"`
	PromptVersion    string          `json:"prompt_version"`
	SystemPrompt     string          `json:"-"`
	Prompt           string          `json:"prompt"`
	ResponseRaw      string          `json:"response_raw"`
	Valid            bool            `json:"valid"`
	Error            string          `json:"error,omitempty"`
	Recommendation   *Recommendation `json:"recommendation,omitempty"`
	LatencyMs        int64           `json:"latency_ms"`
	PromptTokens     int             `json:"prompt_tokens"`
	CompletionTokens int             `json:"completion_tokens"`
	CreatedAt        time.Time       `json:"created_at"`
}

// ModelStats aggregates analyses per model for evaluation.
type ModelStats struct {
	Model         string  `json:"model"`
	PromptVersion string  `json:"prompt_version"`
	Analyses      int64   `json:"analyses"`
	ValidRate     float64 `json:"valid_rate"`
	AvgLatencyMs  float64 `json:"avg_latency_ms"`
	AvgConfidence float64 `json:"avg_confidence"`
	Buys          int64   `json:"buys"`
	Sells         int64   `json:"sells"`
	Holds         int64   `json:"holds"`
	NoActions     int64   `json:"no_actions"`
}

// Store persists analyses.
type Store interface {
	SaveAnalysis(ctx context.Context, a Analysis, baseURL, options string) (int64, error)
	ListAnalyses(ctx context.Context, symbol string, limit int) ([]Analysis, error)
	AnalysisForSignal(ctx context.Context, uid string) (Analysis, bool, error)
	ModelStats(ctx context.Context) ([]ModelStats, error)
}

// Config configures an Analyzer.
type Config struct {
	Mode          Mode
	Model         string
	BaseURL       string
	MinConfidence float64
	NumCtx        int
	Seed          int
	Now           func() time.Time
	Logger        *slog.Logger
}

// Analyzer runs and records model analyses.
type Analyzer struct {
	p     Provider
	store Store
	cfg   Config
}

// NewAnalyzer builds an Analyzer. p may be nil when Mode is off.
func NewAnalyzer(p Provider, store Store, cfg Config) *Analyzer {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if cfg.Seed == 0 {
		cfg.Seed = 42
	}
	if cfg.NumCtx == 0 {
		cfg.NumCtx = 8192
	}
	return &Analyzer{p: p, store: store, cfg: cfg}
}

// Mode returns the configured mode.
func (a *Analyzer) Mode() Mode { return a.cfg.Mode }

// Model returns the configured model name.
func (a *Analyzer) Model() string { return a.cfg.Model }

// MinConfidence returns the gate threshold.
func (a *Analyzer) MinConfidence() float64 { return a.cfg.MinConfidence }

// Enabled reports whether analyses run.
func (a *Analyzer) Enabled() bool { return a.cfg.Mode != ModeOff && a.p != nil && a.cfg.Model != "" }

// Models lists installed models from the runtime.
func (a *Analyzer) Models(ctx context.Context) ([]ModelInfo, error) {
	if a.p == nil {
		return nil, errors.New("AI runtime not configured")
	}
	return a.p.Models(ctx)
}

// Store returns the analysis store.
func (a *Analyzer) Store() Store { return a.store }

// Analyze asks the model about a candidate and records the outcome. It never
// returns an error for model problems: those are recorded as invalid
// analyses (fail safe). It errors only if the analysis cannot be stored.
func (a *Analyzer) Analyze(ctx context.Context, signalUID string, ev strategy.Evaluation, recent []market.Bar, sess market.Session, feed market.Feed) (Analysis, error) {
	now := a.cfg.Now()
	an := Analysis{
		SignalUID: signalUID, Symbol: ev.Symbol, Model: a.cfg.Model, PromptVersion: PromptVersion,
		SystemPrompt: SystemPrompt, Prompt: CandidatePrompt(ev, recent, sess, feed, now), CreatedAt: now.UTC(),
	}
	if a.p != nil {
		an.Provider = a.p.Name()
	}
	if !a.Enabled() {
		an.Error = "AI disabled"
	} else {
		res, err := a.p.Chat(ctx, a.cfg.Model, ChatRequest{System: SystemPrompt, User: an.Prompt, Schema: Schema, Temperature: 0, Seed: a.cfg.Seed, NumCtx: a.cfg.NumCtx})
		an.LatencyMs = res.Latency.Milliseconds()
		an.PromptTokens, an.CompletionTokens = res.PromptTokens, res.CompletionTokens
		if res.Model != "" {
			an.Model = res.Model
		}
		an.ResponseRaw = res.Content
		if err != nil {
			an.Error = err.Error()
		} else if rec, err := ParseRecommendation(res.Content, ev.Symbol); err != nil {
			an.Error = err.Error()
		} else {
			an.Valid, an.Recommendation = true, &rec
		}
	}
	opts, _ := json.Marshal(map[string]any{"temperature": 0, "seed": a.cfg.Seed, "num_ctx": a.cfg.NumCtx, "prompt_version": PromptVersion})
	id, err := a.store.SaveAnalysis(ctx, an, a.cfg.BaseURL, string(opts))
	if err != nil {
		return an, fmt.Errorf("store analysis: %w", err)
	}
	an.ID = id
	if !an.Valid {
		a.cfg.Logger.Warn("AI analysis invalid (fail safe: no AI approval)", "symbol", ev.Symbol, "err", an.Error)
	}
	return an, nil
}

// Verdict is how an analysis affects an entry decision.
type Verdict struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// EntryVerdict applies the mode to an analysis. Only entries are gated; exits
// are never blocked by AI. In gate mode a missing or invalid analysis blocks
// the entry (fail safe).
func (a *Analyzer) EntryVerdict(an *Analysis) Verdict {
	switch a.cfg.Mode {
	case ModeOff, ModeAdvisory:
		return Verdict{Allowed: true, Reason: "AI " + string(a.cfg.Mode) + ": strategy decides"}
	}
	if an == nil || !an.Valid || an.Recommendation == nil {
		reason := "no valid AI analysis"
		if an != nil && an.Error != "" {
			reason += ": " + an.Error
		}
		return Verdict{Allowed: false, Reason: reason}
	}
	r := an.Recommendation
	if r.Action != ActionBuy {
		return Verdict{Allowed: false, Reason: fmt.Sprintf("AI recommends %s (%.2f)", r.Action, r.Confidence)}
	}
	if r.Confidence < a.cfg.MinConfidence {
		return Verdict{Allowed: false, Reason: fmt.Sprintf("AI BUY confidence %.2f below %.2f", r.Confidence, a.cfg.MinConfidence)}
	}
	return Verdict{Allowed: true, Reason: fmt.Sprintf("AI BUY %.2f", r.Confidence)}
}
