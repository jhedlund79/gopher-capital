package ai

import (
	"fmt"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// PromptVersion identifies the prompt template; bump it on any change so
// analyses stay comparable.
const PromptVersion = "candidate-review-v1"

// SystemPrompt frames the model's role and limits.
const SystemPrompt = `You are a cautious equity analyst reviewing an intraday trade candidate for a SIMULATED research account.
You only give an opinion. You cannot place orders, change risk limits, or see account details; deterministic code decides and enforces risk.
Judge whether the long setup looks sound given the indicators and recent bars. Prefer NO_ACTION or HOLD when evidence is weak or mixed.
Use BUY only if the momentum setup looks genuinely strong. Use SELL if the data suggests the move is failing.
Flag risks such as overextension, thin or unusual volume, wide ranges, nearness to the session close, or data-quality limitations.
Respond with a single JSON object matching the provided schema. Confidence is between 0 and 1. Keep reasoning under 80 words.`

// CandidatePrompt builds the user prompt from strategy output and recent
// bars. It contains market data only: no credentials, balances or orders.
func CandidatePrompt(ev strategy.Evaluation, recent []market.Bar, sess market.Session, feed market.Feed, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Symbol: %s\n", ev.Symbol)
	fmt.Fprintf(&b, "Strategy proposal: %s at %.4f (stop %.4f, target %.4f, strategy score %.2f)\n", ev.Action, ev.Price, ev.Stop, ev.Target, ev.Score)
	fmt.Fprintf(&b, "Session: %s, minutes to close: %.0f\n", sess.Date, sess.Close.Sub(now).Minutes())
	fmt.Fprintf(&b, "Data feed: %s", feed)
	if feed == market.FeedIEX {
		b.WriteString(" (IEX exchange only; volume understates the whole market)")
	}
	b.WriteString("\n\nIndicators:\n")
	// Momentum and opening-range-breakout indicators; a strategy's prompt
	// only lists the ones it computed (momentum prompts are unchanged).
	for _, k := range []string{"close", "ema_fast", "ema_slow", "vwap", "rsi", "atr", "momentum", "relative_volume",
		"range_high", "range_low", "range_pct", "breakout_level", "volume_ratio"} {
		if v, ok := ev.Indicators[k]; ok {
			fmt.Fprintf(&b, "- %s: %.4f\n", k, v)
		}
	}
	b.WriteString("\nStrategy checks:\n")
	for _, c := range ev.Entry {
		mark := "pass"
		if !c.Passed {
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "- [%s] %s: %s\n", mark, c.Name, c.Detail)
	}
	if len(recent) > 0 {
		b.WriteString("\nRecent 5-minute bars (time ET, open, high, low, close, volume):\n")
		for _, x := range recent {
			fmt.Fprintf(&b, "%s %.2f %.2f %.2f %.2f %d\n", x.Start.In(market.Exchange).Format("15:04"), x.Open, x.High, x.Low, x.Close, x.Volume)
		}
	}
	fmt.Fprintf(&b, "\nReturn JSON with symbol %q.", ev.Symbol)
	return b.String()
}
