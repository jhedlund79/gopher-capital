package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

// diffText renders "rsi_min 50 → 52, stop_atr 1.5 → 1.6".
func diffText(d []ParamDiff) string {
	if len(d) == 0 {
		return "its rule set"
	}
	parts := make([]string, 0, len(d))
	for _, x := range d {
		parts = append(parts, fmt.Sprintf("%s %v → %v", x.Key, x.From, x.To))
	}
	return strings.Join(parts, ", ")
}

func signed(c money.Cents) string {
	if c > 0 {
		return "+" + c.String()
	}
	return c.String()
}

// summaryLine is the one-line description used in alerts and the audit log.
func summaryLine(ch Change) string {
	s := fmt.Sprintf("%s: %s", ch.StrategyID, diffText(ch.Diff))
	if c, b := ch.Evidence.Candidate.OutOfSample, ch.Evidence.Baseline.OutOfSample; c != nil && b != nil {
		s += fmt.Sprintf(" (out-of-sample %s vs %s)", signed(c.NetPnL), signed(b.NetPnL))
	}
	return s
}

// TemplateText explains a promotion without a model.
func TemplateText(ch Change) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The autopilot changed %s: %s.", ch.StrategyID, diffText(ch.Diff))
	c, base := ch.Evidence.Candidate, ch.Evidence.Baseline
	if c.OutOfSample != nil && base.OutOfSample != nil {
		o, bo := c.OutOfSample, base.OutOfSample
		fmt.Fprintf(&b, " On the most recent %d sessions of stored history, which were held out while choosing, it made %s over %d trades versus %s for the previous settings, with a maximum drawdown of %s (previously %s).",
			o.Sessions, signed(o.NetPnL), o.Trades, signed(bo.NetPnL), o.MaxDrawdown, bo.MaxDrawdown)
	}
	if c.InSample != nil && base.InSample != nil {
		fmt.Fprintf(&b, " In-sample it made %s versus %s.", signed(c.InSample.NetPnL), signed(base.InSample.NetPnL))
	}
	fmt.Fprintf(&b, " Proposed by %s. It will be watched in the simulation and rolled back automatically if it underperforms.", ch.Source)
	return b.String()
}

// RejectionText explains why nothing changed.
func RejectionText(ch Change) string {
	return fmt.Sprintf("No change. The best candidate (%s, from %s: %s) did not pass: %s.",
		ch.StrategyID, ch.Source, diffText(ch.Diff), strings.Join(ch.Reasons, "; "))
}

// UndoText explains a rollback or revert.
func UndoText(ch Change) string {
	verb := "rolled back"
	if ch.Action == ActionRevert {
		verb = "reverted"
	}
	return fmt.Sprintf("Change #%d was %s: %s restored to %s. Reason: %s.", ch.RelatedID, verb, ch.StrategyID,
		diffText(ch.Diff), strings.Join(ch.Reasons, "; "))
}

func validExplanation(s string) bool {
	s = strings.TrimSpace(s)
	return len(s) >= 20 && len(s) <= 1200 && !strings.ContainsAny(s, "<>")
}

// Chatter is the part of a local model runtime the explainer needs.
type Chatter interface {
	Chat(ctx context.Context, model string, req ai.ChatRequest) (ai.ChatResult, error)
}

// AIExplainer asks the local model to describe a change from its metrics.
// It never sees credentials; its text is shown as an explanation only.
type AIExplainer struct {
	Chat   Chatter
	Model  func() string
	NumCtx int
}

var explainSchema = json.RawMessage(`{"type":"object","properties":{"explanation":{"type":"string"}},"required":["explanation"]}`)

// Explain implements Explainer.
func (e *AIExplainer) Explain(ctx context.Context, ch Change) (string, string, error) {
	if e.Chat == nil || e.Model == nil || e.Model() == "" {
		return "", "", fmt.Errorf("no local model")
	}
	model := e.Model()
	facts := map[string]any{"strategy": ch.StrategyID, "changes": ch.Diff, "proposed_by": ch.Source,
		"baseline": ch.Evidence.Baseline, "candidate": ch.Evidence.Candidate, "split": ch.Evidence.Split}
	fb, _ := json.Marshal(facts)
	res, err := e.Chat.Chat(ctx, model, ai.ChatRequest{
		System: "You explain an automatic change to a simulated trading strategy to its owner in plain English. Use only the facts given. " +
			"Money values are integer cents; write them as dollars. In-sample is the data the change was chosen on; out-of-sample is newer data it had not seen. " +
			`Write at most three short sentences, no advice, no hype. Reply as JSON: {"explanation":"..."}`,
		User: string(fb), Schema: explainSchema, Temperature: 0.2, Seed: 11, NumCtx: e.NumCtx,
	})
	if err != nil {
		return "", "", err
	}
	var out struct {
		Explanation string `json:"explanation"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(res.Content)), &out); err != nil {
		return "", "", fmt.Errorf("invalid model output: %w", err)
	}
	if !validExplanation(out.Explanation) {
		return "", "", fmt.Errorf("model explanation rejected")
	}
	return strings.TrimSpace(out.Explanation), model, nil
}
