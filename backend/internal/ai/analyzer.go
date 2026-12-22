package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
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
	ShadowModels  []string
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
	mctx  ContextFunc // optional market context (regime, headlines)

	mu  sync.RWMutex
	cfg Config
}

// Runtime is the part of the configuration that can change while running
// (dashboard Settings page).
type Runtime struct {
	Mode          Mode    `json:"mode"`
	Model         string  `json:"model"`
	MinConfidence float64 `json:"min_confidence"`
	// ShadowModels are installed models that review the same entry
	// signals in shadow mode for the AI model leaderboard. Their verdicts
	// are recorded and scored but never used for a decision.
	ShadowModels []string `json:"shadow_models,omitempty"`
}

// MaxShadowModels bounds how many shadow models may be configured.
const MaxShadowModels = 3

var modelNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/+-]{0,127}$`)

// Validate checks a runtime configuration.
func (r Runtime) Validate() error {
	switch r.Mode {
	case ModeOff, ModeAdvisory, ModeGate:
	default:
		return fmt.Errorf("AI mode must be off, advisory or gate")
	}
	if r.Mode != ModeOff && r.Model == "" {
		return errors.New("an AI model is required unless AI is off")
	}
	if r.MinConfidence < 0 || r.MinConfidence > 1 {
		return errors.New("minimum confidence must be between 0 and 1")
	}
	if len(r.ShadowModels) > MaxShadowModels {
		return fmt.Errorf("at most %d shadow models", MaxShadowModels)
	}
	seen := map[string]bool{}
	for _, m := range r.ShadowModels {
		if !modelNameRE.MatchString(m) {
			return fmt.Errorf("shadow model %q is not a valid model name", m)
		}
		if seen[m] {
			return fmt.Errorf("shadow model %s is listed twice", m)
		}
		seen[m] = true
	}
	return nil
}

// SetRuntime changes mode, model and threshold for subsequent analyses.
func (a *Analyzer) SetRuntime(r Runtime) error {
	if err := r.Validate(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.Mode, a.cfg.Model, a.cfg.MinConfidence = r.Mode, r.Model, r.MinConfidence
	a.cfg.ShadowModels = slices.Clone(r.ShadowModels)
	return nil
}

// ShadowModels returns the configured shadow models, without the current
// primary model (it already reviews every signal).
func (a *Analyzer) ShadowModels() []string {
	c := a.conf()
	out := make([]string, 0, len(c.ShadowModels))
	for _, m := range c.ShadowModels {
		if m != c.Model {
			out = append(out, m)
		}
	}
	return out
}

// GetRuntime returns the current runtime configuration.
func (a *Analyzer) GetRuntime() Runtime {
	c := a.conf()
	return Runtime{Mode: c.Mode, Model: c.Model, MinConfidence: c.MinConfidence, ShadowModels: slices.Clone(c.ShadowModels)}
}

func (a *Analyzer) conf() Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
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

// SetContext sets the market-context supplier used in prompts. It must be
// called before analyses start (not synchronized).
func (a *Analyzer) SetContext(fn ContextFunc) { a.mctx = fn }

// Mode returns the configured mode.
func (a *Analyzer) Mode() Mode { return a.conf().Mode }

// Model returns the configured model name.
func (a *Analyzer) Model() string { return a.conf().Model }

// MinConfidence returns the gate threshold.
func (a *Analyzer) MinConfidence() float64 { return a.conf().MinConfidence }

// NumCtx returns the model context window size requested from Ollama.
func (a *Analyzer) NumCtx() int { return a.conf().NumCtx }

// Enabled reports whether analyses run.
func (a *Analyzer) Enabled() bool {
	c := a.conf()
	return c.Mode != ModeOff && a.p != nil && c.Model != ""
}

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
	return a.AnalyzeWith(ctx, "", signalUID, ev, recent, sess, feed)
}

// AnalyzeWith is Analyze with an explicit model ("" = the configured one).
// The AI leaderboard uses it to let a second model review the same signal
// in shadow mode (its verdict is recorded but never used).
func (a *Analyzer) AnalyzeWith(ctx context.Context, model, signalUID string, ev strategy.Evaluation, recent []market.Bar, sess market.Session, feed market.Feed) (Analysis, error) {
	cfg := a.conf()
	if model != "" {
		cfg.Model = model
		if cfg.Mode == ModeOff {
			cfg.Mode = ModeAdvisory
		}
	}
	now := cfg.Now()
	an := Analysis{
		SignalUID: signalUID, Symbol: ev.Symbol, Model: cfg.Model, PromptVersion: PromptVersion,
		SystemPrompt: SystemPrompt, Prompt: CandidatePrompt(ev, recent, sess, feed, now), CreatedAt: now.UTC(),
	}
	if a.mctx != nil {
		if extra := ContextPrompt(a.mctx(ctx, ev.Symbol, now)); extra != "" {
			an.Prompt = strings.Replace(an.Prompt, "\n\nReturn JSON with symbol", extra+"\n\nReturn JSON with symbol", 1)
		}
	}
	if a.p != nil {
		an.Provider = a.p.Name()
	}
	if cfg.Mode == ModeOff || a.p == nil || cfg.Model == "" {
		an.Error = "AI disabled"
	} else {
		res, err := a.p.Chat(ctx, cfg.Model, ChatRequest{System: SystemPrompt, User: an.Prompt, Schema: Schema, Temperature: 0, Seed: cfg.Seed, NumCtx: cfg.NumCtx})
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
	opts, _ := json.Marshal(map[string]any{"temperature": 0, "seed": cfg.Seed, "num_ctx": cfg.NumCtx, "prompt_version": PromptVersion})
	id, err := a.store.SaveAnalysis(ctx, an, cfg.BaseURL, string(opts))
	if err != nil {
		return an, fmt.Errorf("store analysis: %w", err)
	}
	an.ID = id
	if !an.Valid {
		cfg.Logger.Warn("AI analysis invalid (fail safe: no AI approval)", "symbol", ev.Symbol, "err", an.Error)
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
	cfg := a.conf()
	switch cfg.Mode {
	case ModeOff, ModeAdvisory:
		return Verdict{Allowed: true, Reason: "AI " + string(cfg.Mode) + ": strategy decides"}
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
	if r.Confidence < cfg.MinConfidence {
		return Verdict{Allowed: false, Reason: fmt.Sprintf("AI BUY confidence %.2f below %.2f", r.Confidence, cfg.MinConfidence)}
	}
	return Verdict{Allowed: true, Reason: fmt.Sprintf("AI BUY %.2f", r.Confidence)}
}
