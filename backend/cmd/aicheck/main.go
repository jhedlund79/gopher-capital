// Command aicheck sends one canned trade candidate to the local Ollama model
// configured in .env and validates the structured answer. It touches no
// market data, orders or database. Run from the repository root: make ai-check
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/config"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

func main() {
	envFile := flag.String("env-file", ".env", "optional .env file")
	runs := flag.Int("runs", 3, "number of identical requests (checks consistency)")
	flag.Parse()
	if err := run(os.Stdout, *envFile, *runs); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
}

func run(w io.Writer, envFile string, runs int) error {
	cfg, err := config.Load(envFile)
	if err != nil {
		return err
	}
	if cfg.OllamaModel == "" {
		return errors.New("OLLAMA_MODEL is not set in .env (install a model with `ollama pull <model>` first)")
	}
	o, err := ai.NewOllama(cfg.OllamaBaseURL, time.Duration(cfg.AITimeout)*time.Second)
	if err != nil {
		return err
	}
	ctx := context.Background()
	models, err := o.Models(ctx)
	if err != nil {
		return fmt.Errorf("%w (is `ollama serve` running?)", err)
	}
	fmt.Fprintf(w, "Ollama at %s has %d model(s):\n", cfg.OllamaBaseURL, len(models))
	found := false
	for _, m := range models {
		fmt.Fprintf(w, "  %s  %s %s\n", m.Name, m.ParameterSize, m.Quantization)
		if m.Name == cfg.OllamaModel || m.Name == cfg.OllamaModel+":latest" {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("model %q is not installed: run `ollama pull %s`", cfg.OllamaModel, cfg.OllamaModel)
	}

	open := time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC)
	sess := market.Session{Date: "2026-12-18", Open: open, Close: open.Add(390 * time.Minute)}
	ev := strategy.Evaluation{Symbol: "AAPL", Price: 251.05, Action: strategy.ActionEnterLong, Score: 0.62, Stop: 250.6, Target: 251.95,
		Indicators: map[string]float64{"close": 251.05, "ema_fast": 250.7, "ema_slow": 250.3, "vwap": 250.6, "rsi": 63.4, "atr": 0.3, "momentum": 0.0031, "relative_volume": 2.1},
		Entry:      []strategy.Check{{Name: "trend", Passed: true, Detail: "EMA9 250.70 > EMA21 250.30"}, {Name: "relative_volume", Passed: true, Detail: "2.10 ≥ 1.50"}}}
	var bars []market.Bar
	p := 250.0
	for i := range 12 {
		c := p + 0.1
		bars = append(bars, market.Bar{Start: open.Add(time.Duration(i) * 5 * time.Minute), Open: p, High: c + 0.05, Low: p - 0.05, Close: c, Volume: 40000 + int64(i)*1500})
		p = c
	}
	prompt := ai.CandidatePrompt(ev, bars, sess, market.FeedIEX, open.Add(65*time.Minute))

	fmt.Fprintf(w, "\nAsking %s %d time(s) (temperature 0, fixed seed)...\n", cfg.OllamaModel, runs)
	var first *ai.Recommendation
	failures := 0
	for i := range runs {
		res, err := o.Chat(ctx, cfg.OllamaModel, ai.ChatRequest{System: ai.SystemPrompt, User: prompt, Schema: ai.Schema, Seed: 42, NumCtx: cfg.OllamaNumCtx})
		if err != nil {
			fmt.Fprintf(w, "[!!] run %d: %v\n", i+1, err)
			failures++
			continue
		}
		rec, err := ai.ParseRecommendation(res.Content, "AAPL")
		if err != nil {
			fmt.Fprintf(w, "[!!] run %d (%s): %v\n     raw: %.300s\n", i+1, res.Latency.Round(time.Millisecond), err, res.Content)
			failures++
			continue
		}
		same := ""
		if first == nil {
			first = &rec
		} else if rec.Action != first.Action {
			same = "  (differs from run 1)"
		}
		fmt.Fprintf(w, "[ok] run %d: %s %.2f in %s, %d+%d tokens%s\n     %s\n", i+1, rec.Action, rec.Confidence,
			res.Latency.Round(time.Millisecond), res.PromptTokens, res.CompletionTokens, same, rec.Reasoning)
	}
	if failures > 0 {
		return fmt.Errorf("%d of %d runs failed validation; with AI_MODE=gate those would block entries (fail safe)", failures, runs)
	}
	fmt.Fprintln(w, "\nAll runs returned valid structured output.")
	return nil
}
