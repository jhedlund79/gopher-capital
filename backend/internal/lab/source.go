package lab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
	"github.com/jhedlund79/gopher-capital/backend/internal/rules"
)

// PromptVersion identifies the lab prompt.
const PromptVersion = "lab-v1"

// Bounds on what the model may produce and how often it is asked.
const (
	MaxProposals    = 6
	MaxAttempts     = 3
	maxRationale    = 1000
	maxResponseKeep = 20000
)

// AISource asks the local model for rule specs ("lab:ai"). The model's
// answer is untrusted data: every spec is parsed and validated by the rules
// package, invalid ones are dropped, and a bounded number of retries feed
// the validation errors back to the model.
type AISource struct {
	Provider ai.Provider
	Model    func() string
	NumCtx   func() int
	Now      func() time.Time
}

var _ candidates.Source = (*AISource)(nil)

func (s *AISource) Name() string { return "lab:ai" }

// Propose implements candidates.Source.
func (s *AISource) Propose(ctx context.Context, h candidates.History, maxN int) ([]candidates.Candidate, error) {
	c, _, err := s.ProposeTrace(ctx, h, maxN)
	return c, err
}

const systemPrompt = `You are a quantitative researcher designing long-only intraday stock strategies for a SIMULATED research account (no real money).
You design strategies only as JSON data in the rule language described by the user. You never write code.
Your strategies are tested on stored history with an out-of-sample split, so prefer few, robust, explainable conditions over curve-fitted ones.
Every strategy must differ meaningfully from the existing ones listed. Answer only with JSON matching the schema.`

type proposal struct {
	Strategies []struct {
		Rationale string          `json:"rationale"`
		Spec      json.RawMessage `json:"spec"`
	} `json:"strategies"`
}

func responseSchema(n int) json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"strategies": map[string]any{
				"type": "array", "minItems": 1, "maxItems": n,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"rationale": map[string]any{"type": "string", "maxLength": 600},
						"spec":      rules.Schema(),
					},
					"required": []string{"rationale", "spec"},
				},
			},
		},
		"required": []string{"strategies"},
	})
	return b
}

// BuildPrompt is the user prompt for a proposal request.
func BuildPrompt(h candidates.History, n int) string {
	var b strings.Builder
	b.WriteString("# Rule language\n")
	b.WriteString(rules.Guide())
	b.WriteString("\n# Data available for testing\n")
	fmt.Fprintf(&b, "Stored 5-minute bars from %s to %s for %d symbols: %s.\n", h.From, h.To, len(h.Symbols), strings.Join(h.Symbols, ", "))
	if len(h.Strategies) > 0 {
		b.WriteString("\n# Current strategies (built-in and active rule strategies)\n")
		for _, id := range slices.Sorted(maps.Keys(h.Strategies)) {
			pj, _ := json.Marshal(h.Strategies[id])
			fmt.Fprintf(&b, "- %s: %s\n", id, clip(string(pj), 600))
		}
	}
	if h.Summary != "" {
		b.WriteString("\n# What has been tested so far\n")
		b.WriteString(h.Summary)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\n# Task\nPropose %d new, distinct strategies as {\"strategies\": [{\"rationale\": \"why it should work and in which conditions\", \"spec\": {...}}]}. "+
		"Use version 1, a short descriptive name, 2 to 5 entry conditions, a stop and a target. Learn from the results above: avoid ideas that failed out-of-sample.\n", n)
	return b.String()
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// ProposeTrace is Propose plus the transcript of every model call.
func (s *AISource) ProposeTrace(ctx context.Context, h candidates.History, maxN int) ([]candidates.Candidate, []Attempt, error) {
	if s.Provider == nil {
		return nil, nil, errors.New("the local AI runtime is not available")
	}
	model := ""
	if s.Model != nil {
		model = s.Model()
	}
	if model == "" {
		return nil, nil, errors.New("no local model configured")
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	maxN = min(max(maxN, 1), MaxProposals)
	base := BuildPrompt(h, maxN)
	prompt := base
	var attempts []Attempt
	var out []candidates.Candidate
	seen := map[string]bool{}
	for n := 1; n <= MaxAttempts && len(out) == 0; n++ {
		if err := ctx.Err(); err != nil {
			return out, attempts, err
		}
		numCtx := 8192
		if s.NumCtx != nil {
			numCtx = max(s.NumCtx(), numCtx)
		}
		res, err := s.Provider.Chat(ctx, model, ai.ChatRequest{System: systemPrompt, User: prompt, Schema: responseSchema(maxN),
			Temperature: 0.7, Seed: int(now().UnixNano()%1_000_000) + n, NumCtx: numCtx})
		at := Attempt{N: n, Model: model, System: systemPrompt, Prompt: prompt, Errors: []string{}}
		if err != nil {
			at.Errors = append(at.Errors, err.Error())
			attempts = append(attempts, at)
			return out, attempts, fmt.Errorf("local model call failed: %w", err)
		}
		at.Response = clip(res.Content, maxResponseKeep)
		at.LatencyMs, at.PromptTokens, at.CompletionTokens = res.Latency.Milliseconds(), res.PromptTokens, res.CompletionTokens
		if res.Model != "" {
			at.Model = res.Model
		}
		cands, errs := ParseProposal(res.Content, at.Model, now(), maxN)
		for _, c := range cands {
			if !seen[c.StrategyID] {
				seen[c.StrategyID] = true
				out = append(out, c)
			}
		}
		at.Valid, at.Errors = len(cands), append(at.Errors, errs...)
		attempts = append(attempts, at)
		if len(out) == 0 {
			prompt = base + "\n# Your previous answer was rejected\nFix these problems and answer again with valid JSON only:\n- " +
				strings.Join(firstN(errs, 12), "\n- ") + "\n"
		}
	}
	if len(out) == 0 {
		return nil, attempts, fmt.Errorf("the model gave no valid strategy in %d attempts", MaxAttempts)
	}
	return out, attempts, nil
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ParseProposal validates a model answer. It returns the valid candidates
// and one error message per rejected item. It never trusts the answer: the
// JSON is size-limited, every spec goes through rules.Parse, and the
// rationale is cleaned and clipped.
func ParseProposal(content, model string, at time.Time, maxN int) ([]candidates.Candidate, []string) {
	if len(content) > 256<<10 {
		return nil, []string{"answer is too large"}
	}
	var p proposal
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &p); err != nil {
		return nil, []string{"answer is not the expected JSON object: " + err.Error()}
	}
	if len(p.Strategies) == 0 {
		return nil, []string{`"strategies" is empty`}
	}
	var out []candidates.Candidate
	var errs []string
	for i, item := range p.Strategies {
		if i >= maxN {
			errs = append(errs, fmt.Sprintf("strategies[%d]: more than the %d requested; ignored", i, maxN))
			continue
		}
		sp, err := rules.Parse(item.Spec)
		if err != nil {
			errs = append(errs, fmt.Sprintf("strategies[%d]: %s", i, strings.ReplaceAll(err.Error(), "\n", "; ")))
			continue
		}
		out = append(out, candidateFor(sp, "lab:ai", model, cleanText(item.Rationale, maxRationale), at))
	}
	return out, errs
}

// cleanText keeps printable text, collapses whitespace and clips it.
func cleanText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n]) + "…"
	}
	return s
}
