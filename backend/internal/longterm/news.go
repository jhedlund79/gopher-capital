package longterm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/news"
)

// NewsScorer reads a stock's recent headlines and returns a bounded score.
type NewsScorer interface {
	ScoreNews(ctx context.Context, symbol string, headlines []string) NewsScore
}

// AIScorer scores headlines with the local model. It only sees public
// headline text: no credentials, balances or order tools.
type AIScorer struct {
	P       ai.Provider
	Model   func() string
	NumCtx  int
	Timeout time.Duration
}

var newsSchema = json.RawMessage(`{"type":"object","properties":{
"score":{"type":"number","minimum":-1,"maximum":1},
"red_flag":{"type":"boolean"},
"summary":{"type":"string","maxLength":240}},
"required":["score","red_flag","summary"]}`)

const newsSystem = `You are a cautious equity research assistant. You read recent news headlines about one large US company and judge what they mean for owning the stock over the next 6-12 months.
Answer only with JSON: {"score": number from -1 (clearly bad) to 1 (clearly good), 0 when mixed, routine or unclear, "red_flag": true only for serious, specific trouble such as fraud, a major lawsuit or investigation, a guidance cut, a dividend cut, bankruptcy risk, or a failed key product, "summary": one plain sentence under 30 words}.
Ignore price-target chatter, generic market commentary and headlines about other companies. Do not invent facts that are not in the headlines.`

// ScoreNews implements NewsScorer. Any failure returns Error set (no nudge).
func (s AIScorer) ScoreNews(ctx context.Context, symbol string, headlines []string) NewsScore {
	out := NewsScore{Headlines: headlines}
	if len(headlines) == 0 {
		out.Summary = "No headlines in the window."
		return out
	}
	model := s.Model()
	out.Model = model
	if s.P == nil || model == "" {
		out.Error = "local AI is not configured"
		return out
	}
	if s.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.Timeout)
		defer cancel()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Company ticker: %s\nRecent headlines, newest first:\n", symbol)
	for _, h := range headlines {
		fmt.Fprintf(&b, "- %s\n", h)
	}
	res, err := s.P.Chat(ctx, model, ai.ChatRequest{System: newsSystem, User: b.String(), Schema: newsSchema, Temperature: 0, Seed: 7, NumCtx: max(s.NumCtx, 4096)})
	if err != nil {
		out.Error = err.Error()
		return out
	}
	ns, err := ParseNewsReply(res.Content)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	ns.Headlines, ns.Model = headlines, model
	return ns
}

// ParseNewsReply validates the model's JSON. Anything off is an error.
func ParseNewsReply(content string) (NewsScore, error) {
	var r struct {
		Score   *float64 `json:"score"`
		RedFlag *bool    `json:"red_flag"`
		Summary *string  `json:"summary"`
	}
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(content)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return NewsScore{}, fmt.Errorf("invalid AI reply: %w", err)
	}
	if r.Score == nil || r.RedFlag == nil || r.Summary == nil {
		return NewsScore{}, errors.New("invalid AI reply: missing fields")
	}
	if math.IsNaN(*r.Score) || *r.Score < -1 || *r.Score > 1 {
		return NewsScore{}, errors.New("invalid AI reply: score out of range")
	}
	sum := news.Sanitize(*r.Summary)
	if rs := []rune(sum); len(rs) > 240 {
		sum = string(rs[:240])
	}
	return NewsScore{Score: *r.Score, RedFlag: *r.RedFlag, Summary: sum}, nil
}
