package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage/sqlcdb"
)

// AIStore implements ai.Store.
type AIStore struct{ q *sqlcdb.Queries }

var _ ai.Store = (*AIStore)(nil)

// AI returns the AI analysis store.
func (db *DB) AI() *AIStore { return &AIStore{q: sqlcdb.New(db.DB)} }

func nullS(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func (s *AIStore) SaveAnalysis(ctx context.Context, a ai.Analysis, baseURL, options string) (int64, error) {
	var cfgID sql.NullInt64
	if a.Model != "" {
		id, err := s.q.UpsertModelConfig(ctx, sqlcdb.UpsertModelConfigParams{Provider: a.Provider, Model: a.Model, BaseUrl: baseURL, Options: options})
		if err != nil {
			return 0, err
		}
		cfgID = sql.NullInt64{Int64: id, Valid: true}
	}
	p := sqlcdb.InsertAnalysisParams{
		SignalUid: nullS(a.SignalUID), Symbol: a.Symbol, ModelConfigID: cfgID, Provider: a.Provider, Model: a.Model,
		PromptVersion: a.PromptVersion, SystemPrompt: a.SystemPrompt, Prompt: a.Prompt, ResponseRaw: a.ResponseRaw,
		Valid: b2i(a.Valid), Error: a.Error, RiskFlags: "[]", LatencyMs: a.LatencyMs,
		PromptTokens: int64(a.PromptTokens), CompletionTokens: int64(a.CompletionTokens), CreatedAt: fmtNanos(a.CreatedAt),
	}
	if r := a.Recommendation; r != nil {
		flags, _ := json.Marshal(r.RiskFlags)
		p.Action, p.Reasoning, p.HoldingPeriod = nullS(r.Action), nullS(r.Reasoning), nullS(r.SuggestedHoldingPeriod)
		p.Confidence = sql.NullFloat64{Float64: r.Confidence, Valid: true}
		p.RiskFlags = string(flags)
	}
	return s.q.InsertAnalysis(ctx, p)
}

func analysisFromRow(r sqlcdb.AiAnalysis) ai.Analysis {
	created, _ := parseTS(r.CreatedAt)
	a := ai.Analysis{
		ID: r.ID, SignalUID: r.SignalUid.String, Symbol: r.Symbol, Provider: r.Provider, Model: r.Model,
		PromptVersion: r.PromptVersion, SystemPrompt: r.SystemPrompt, Prompt: r.Prompt, ResponseRaw: r.ResponseRaw,
		Valid: r.Valid == 1, Error: r.Error, LatencyMs: r.LatencyMs, PromptTokens: int(r.PromptTokens),
		CompletionTokens: int(r.CompletionTokens), CreatedAt: created,
	}
	if a.Valid {
		rec := ai.Recommendation{Symbol: r.Symbol, Action: r.Action.String, Confidence: r.Confidence.Float64,
			Reasoning: r.Reasoning.String, SuggestedHoldingPeriod: r.HoldingPeriod.String}
		_ = json.Unmarshal([]byte(r.RiskFlags), &rec.RiskFlags)
		a.Recommendation = &rec
	}
	return a
}

func (s *AIStore) ListAnalyses(ctx context.Context, symbol string, limit int) ([]ai.Analysis, error) {
	rows, err := s.q.ListAnalyses(ctx, sqlcdb.ListAnalysesParams{Symbol: symbol, MaxRows: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]ai.Analysis, 0, len(rows))
	for _, r := range rows {
		out = append(out, analysisFromRow(r))
	}
	return out, nil
}

func (s *AIStore) AnalysisForSignal(ctx context.Context, uid string) (ai.Analysis, bool, error) {
	r, err := s.q.LatestAnalysisForSignal(ctx, nullS(uid))
	if errors.Is(err, sql.ErrNoRows) {
		return ai.Analysis{}, false, nil
	}
	if err != nil {
		return ai.Analysis{}, false, err
	}
	return analysisFromRow(r), true, nil
}

func (s *AIStore) ModelStats(ctx context.Context) ([]ai.ModelStats, error) {
	rows, err := s.q.ModelStats(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ai.ModelStats, 0, len(rows))
	for _, r := range rows {
		ms := ai.ModelStats{Model: r.Model, PromptVersion: r.PromptVersion, Analyses: r.Analyses, AvgLatencyMs: r.AvgLatencyMs,
			AvgConfidence: r.AvgConfidence, Buys: r.Buys, Sells: r.Sells, Holds: r.Holds, NoActions: r.NoActions}
		if r.Analyses > 0 {
			ms.ValidRate = float64(r.ValidCount) / float64(r.Analyses)
		}
		out = append(out, ms)
	}
	return out, nil
}

// AnalysesSince lists analyses created at or after since, oldest first.
func (s *AIStore) AnalysesSince(ctx context.Context, since time.Time, limit int) ([]ai.Analysis, error) {
	rows, err := s.q.AnalysesSince(ctx, sqlcdb.AnalysesSinceParams{Since: fmtNanos(since), MaxRows: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]ai.Analysis, 0, len(rows))
	for _, r := range rows {
		out = append(out, analysisFromRow(r))
	}
	return out, nil
}
