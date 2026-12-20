package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/storage/sqlcdb"
)

// ErrBacktestNotFound is returned for an unknown backtest run.
var ErrBacktestNotFound = errors.New("backtest run not found")

// BacktestRecord is one completed backtest run. Summary and Result are the
// JSON forms of backtest.Summary and backtest.Result (kept opaque here so
// storage does not depend on the backtest package).
type BacktestRecord struct {
	ID          string
	Name        string
	CreatedAt   time.Time
	From, To    string
	Symbols     []string
	StrategyID  string
	ParamsHash  string
	Fingerprint string
	NetPnLCents int64
	Trades      int
	Summary     json.RawMessage
	Result      json.RawMessage
}

// BacktestStore persists backtest runs.
type BacktestStore struct{ q *sqlcdb.Queries }

// Backtests returns the backtest store.
func (db *DB) Backtests() *BacktestStore { return &BacktestStore{q: sqlcdb.New(db.DB)} }

// Save stores a run.
func (s *BacktestStore) Save(ctx context.Context, r BacktestRecord) error {
	syms, err := json.Marshal(r.Symbols)
	if err != nil {
		return err
	}
	return s.q.InsertBacktestRun(ctx, sqlcdb.InsertBacktestRunParams{
		ID: r.ID, Name: r.Name, CreatedAt: fmtNanos(r.CreatedAt), FromDate: r.From, ToDate: r.To, Symbols: string(syms),
		StrategyID: r.StrategyID, ParamsHash: r.ParamsHash, Fingerprint: r.Fingerprint, NetPnlCents: r.NetPnLCents,
		Trades: int64(r.Trades), Summary: string(r.Summary), Result: string(r.Result),
	})
}

// List returns run summaries, newest first.
func (s *BacktestStore) List(ctx context.Context, limit int) ([]json.RawMessage, error) {
	rows, err := s.q.ListBacktestSummaries(ctx, int64(limit))
	if err != nil {
		return nil, err
	}
	out := make([]json.RawMessage, len(rows))
	for i, r := range rows {
		out[i] = json.RawMessage(r)
	}
	return out, nil
}

// Get returns a run's full result.
func (s *BacktestStore) Get(ctx context.Context, id string) (json.RawMessage, error) {
	r, err := s.q.GetBacktestResult(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBacktestNotFound
	}
	if err != nil {
		return nil, err
	}
	return json.RawMessage(r), nil
}

// ComparisonRecord is one stored backtest comparison (JSON forms of
// backtest.ComparisonSummary and backtest.Comparison).
type ComparisonRecord struct {
	ID        string
	Name      string
	CreatedAt time.Time
	From, To  string
	Summary   json.RawMessage
	Result    json.RawMessage
}

// SaveComparison stores a comparison.
func (s *BacktestStore) SaveComparison(ctx context.Context, r ComparisonRecord) error {
	return s.q.InsertBacktestComparison(ctx, sqlcdb.InsertBacktestComparisonParams{
		ID: r.ID, Name: r.Name, CreatedAt: fmtNanos(r.CreatedAt), FromDate: r.From, ToDate: r.To,
		Summary: string(r.Summary), Result: string(r.Result),
	})
}

// ListComparisons returns comparison summaries, newest first.
func (s *BacktestStore) ListComparisons(ctx context.Context, limit int) ([]json.RawMessage, error) {
	rows, err := s.q.ListBacktestComparisonSummaries(ctx, int64(limit))
	if err != nil {
		return nil, err
	}
	out := make([]json.RawMessage, len(rows))
	for i, r := range rows {
		out[i] = json.RawMessage(r)
	}
	return out, nil
}

// GetComparison returns a comparison's full result.
func (s *BacktestStore) GetComparison(ctx context.Context, id string) (json.RawMessage, error) {
	r, err := s.q.GetBacktestComparisonResult(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBacktestNotFound
	}
	if err != nil {
		return nil, err
	}
	return json.RawMessage(r), nil
}
