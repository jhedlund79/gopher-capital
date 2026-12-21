package storage

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
)

func TestAIStoreRoundTripAndStats(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t).AI()
	now := time.Now()
	ok := ai.Analysis{Symbol: "AAPL", Provider: "ollama", Model: "m1", PromptVersion: "v1", SystemPrompt: "s", Prompt: "p",
		ResponseRaw: "{}", Valid: true, LatencyMs: 900, CreatedAt: now,
		Recommendation: &ai.Recommendation{Symbol: "AAPL", Action: "BUY", Confidence: 0.8, Reasoning: "r", RiskFlags: []string{"late"}, SuggestedHoldingPeriod: "intraday"}}
	bad := ai.Analysis{Symbol: "AAPL", Provider: "ollama", Model: "m1", PromptVersion: "v1", SystemPrompt: "s", Prompt: "p",
		Error: "invalid model output", LatencyMs: 100, CreatedAt: now.Add(time.Second)}
	for _, a := range []ai.Analysis{ok, bad} {
		if _, err := s.SaveAnalysis(ctx, a, "http://localhost:11434", `{"seed":42}`); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.ListAnalyses(ctx, "AAPL", 10)
	if err != nil || len(list) != 2 || list[0].Valid || !list[1].Valid || list[1].Recommendation.RiskFlags[0] != "late" {
		t.Fatalf("%+v %v", list, err)
	}
	stats, err := s.ModelStats(ctx)
	if err != nil || len(stats) != 1 || stats[0].Analyses != 2 || stats[0].ValidRate != 0.5 || stats[0].Buys != 1 || stats[0].AvgConfidence != 0.8 {
		t.Fatalf("%+v %v", stats, err)
	}
}
