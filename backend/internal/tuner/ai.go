package tuner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/candidates"
)

// AIName is the source name of local-model parameter suggestions.
const AIName = "tuner:ai"

// Chatter is the part of a local model runtime the AI source needs.
type Chatter interface {
	Chat(ctx context.Context, model string, req ai.ChatRequest) (ai.ChatResult, error)
}

// AISource asks the local model (Ollama, never a cloud API) for parameter
// sets. The model sees only current parameters, the allowed ranges and a
// text summary of results, never credentials or account identifiers. Its
// answer is parsed as data and every suggestion must pass Check; anything
// else is dropped. Suggestions are only candidates: the backtest decides.
type AISource struct {
	Chat Chatter
	// Model returns the local model to use; "" disables the source.
	Model func() string
	Step  func() float64
	Now   func() time.Time
	// Timeout bounds one model call (default 90s).
	Timeout time.Duration
	NumCtx  int
}

// Name implements candidates.Source.
func (s *AISource) Name() string { return AIName }

var aiSchema = json.RawMessage(`{"type":"object","properties":{"candidates":{"type":"array","items":{"type":"object",
"properties":{"strategy_id":{"type":"string"},"params":{"type":"object"},"rationale":{"type":"string"}},
"required":["strategy_id","params","rationale"]}}},"required":["candidates"]}`)

const aiSystem = `You tune a simulated intraday stock strategy. You may only propose new values for the listed tunable parameters, each inside its range and within the per-cycle step of its current value. You cannot change risk limits, position sizes or anything else. Reply with JSON only: {"candidates":[{"strategy_id":"...","params":{"key":value},"rationale":"one sentence"}]}. Include only the parameters you change.`

// Propose implements candidates.Source. A missing runtime or model, a
// timeout or an invalid answer yields no candidates (fail safe), with the
// error returned for the run log.
func (s *AISource) Propose(ctx context.Context, h candidates.History, max int) ([]candidates.Candidate, error) {
	if max <= 0 || s.Chat == nil || s.Model == nil {
		return nil, nil
	}
	model := s.Model()
	if model == "" {
		return nil, nil
	}
	step := DefaultStep
	if s.Step != nil {
		if v := s.Step(); v > 0 && v <= 1 {
			step = v
		}
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	prompt, ok := aiPrompt(h, step, max)
	if !ok {
		return nil, nil
	}
	res, err := s.Chat.Chat(ctx, model, ai.ChatRequest{System: aiSystem, User: prompt, Schema: aiSchema, Temperature: 0.4, Seed: 7, NumCtx: s.NumCtx})
	if err != nil {
		return nil, fmt.Errorf("local model: %w", err)
	}
	return ParseAI(res.Content, h, step, max, model, now().UTC())
}

func aiPrompt(h candidates.History, step float64, max int) (string, bool) {
	var b strings.Builder
	fmt.Fprintf(&b, "Propose up to %d parameter sets. History: %s to %s, symbols %s.\n", max, h.From, h.To, strings.Join(h.Symbols, ", "))
	if h.Summary != "" {
		fmt.Fprintf(&b, "Recent results: %s\n", clip(h.Summary, 1500))
	}
	hasAny := false
	for _, id := range sortedKeys(h.Strategies) {
		bd := bounds[id]
		if bd == nil {
			continue
		}
		hasAny = true
		fmt.Fprintf(&b, "\nStrategy %q tunable parameters (current, range, max move per cycle):\n", id)
		for _, k := range sortedKeys(bd) {
			r := bd[k]
			fmt.Fprintf(&b, "- %s: %v, %v..%v, ±%.4g\n", k, h.Strategies[id][k], r.Min, r.Max, r.MaxMove(step))
		}
	}
	return b.String(), hasAny
}

// ParseAI parses and validates a model answer. Invalid suggestions are
// dropped; if none survive, an error says why.
func ParseAI(content string, h candidates.History, step float64, max int, model string, now time.Time) ([]candidates.Candidate, error) {
	var resp struct {
		Candidates []struct {
			StrategyID string         `json:"strategy_id"`
			Params     map[string]any `json:"params"`
			Rationale  string         `json:"rationale"`
		} `json:"candidates"`
	}
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(content)))
	if err := dec.Decode(&resp); err != nil {
		return nil, fmt.Errorf("invalid model output: %w", err)
	}
	var out []candidates.Candidate
	var errs []error
	seen := map[string]bool{}
	for i, c := range resp.Candidates {
		if len(out) >= max {
			break
		}
		cur, ok := h.Strategies[c.StrategyID]
		if !ok || !Tunable(c.StrategyID) {
			errs = append(errs, fmt.Errorf("suggestion %d: unknown strategy %q", i+1, c.StrategyID))
			continue
		}
		if err := Check(c.StrategyID, cur, c.Params, step); err != nil {
			errs = append(errs, fmt.Errorf("suggestion %d: %w", i+1, err))
			continue
		}
		full := Merge(cur, c.Params)
		k := Key(c.StrategyID, full)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, candidates.Candidate{
			ID: fmt.Sprintf("ta_%d_%d", now.Unix(), len(out)+1), Kind: candidates.KindParams, StrategyID: c.StrategyID,
			Params: full, Source: AIName, Model: model, Rationale: clip(strings.TrimSpace(c.Rationale), 300), CreatedAt: now,
		})
	}
	if len(out) == 0 {
		if len(errs) == 0 {
			errs = append(errs, errors.New("the model proposed no candidates"))
		}
		return nil, errors.Join(errs...)
	}
	return out, nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
