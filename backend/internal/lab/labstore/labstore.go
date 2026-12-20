// Package labstore keeps the strategy lab's rule strategies and lab runs in
// SQLite (migration 000014). It is separate from package storage so that
// storage does not depend on the lab (and, through it, on backtest).
package labstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/lab"
	"github.com/jhedlund79/microtrader-ai/backend/internal/rules"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// LabStore implements lab.Store with hand-written SQL.
type LabStore struct{ db *sql.DB }

var _ lab.Store = (*LabStore)(nil)

// New returns the strategy-lab store of an open database.
func New(db *storage.DB) *LabStore { return &LabStore{db: db.DB} }

// Timestamps use the storage package's fixed-width UTC format so they sort
// as text.
const tsNanos = "2006-01-02T15:04:05.000000000Z"

func fmtNanos(t time.Time) string { return t.UTC().Format(tsNanos) }

func mustTS(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

const ruleCols = `id, spec_hash, name, spec, status, status_reason, source, model, rationale, lab_run_id, score,
	evaluation, evaluated_at, created_at, updated_at`

func scanRule(row interface{ Scan(...any) error }) (lab.RuleStrategy, error) {
	var r lab.RuleStrategy
	var spec, status, created, updated string
	var score sql.NullFloat64
	var eval, evaluatedAt sql.NullString
	if err := row.Scan(&r.ID, &r.SpecHash, &r.Name, &spec, &status, &r.StatusReason, &r.Source, &r.Model, &r.Rationale,
		&r.LabRunID, &score, &eval, &evaluatedAt, &created, &updated); err != nil {
		return r, err
	}
	// Stored specs were validated on insert; parse again anyway (fail safe).
	sp, err := rules.Parse([]byte(spec))
	if err != nil {
		return r, fmt.Errorf("stored spec of %s is invalid: %w", r.ID, err)
	}
	r.Spec, r.Status, r.CreatedAt, r.UpdatedAt = sp, lab.Status(status), mustTS(created), mustTS(updated)
	if score.Valid {
		v := score.Float64
		r.Score = &v
	}
	if eval.Valid {
		var ev lab.Evaluation
		if err := json.Unmarshal([]byte(eval.String), &ev); err == nil {
			r.Evaluation = &ev
		}
	}
	if evaluatedAt.Valid {
		t := mustTS(evaluatedAt.String)
		r.EvaluatedAt = &t
	}
	return r, nil
}

// InsertRule implements lab.Store.
func (s *LabStore) InsertRule(ctx context.Context, r lab.RuleStrategy) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO rule_strategies (id, spec_hash, name, spec, status, status_reason, source, model,
		rationale, lab_run_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		r.ID, r.SpecHash, r.Name, string(r.Spec.JSON()), string(r.Status), r.StatusReason, r.Source, r.Model, r.Rationale,
		r.LabRunID, fmtNanos(r.CreatedAt), fmtNanos(r.UpdatedAt))
	if err != nil {
		return false, fmt.Errorf("insert rule strategy: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// GetRule implements lab.Store.
func (s *LabStore) GetRule(ctx context.Context, id string) (lab.RuleStrategy, error) {
	r, err := scanRule(s.db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM rule_strategies WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, lab.ErrNotFound
	}
	return r, err
}

// RuleByHash implements lab.Store.
func (s *LabStore) RuleByHash(ctx context.Context, hash string) (lab.RuleStrategy, bool, error) {
	r, err := scanRule(s.db.QueryRowContext(ctx, `SELECT `+ruleCols+` FROM rule_strategies WHERE spec_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

// ListRules implements lab.Store: active first, then by score (unscored
// last), newest first among equals.
func (s *LabStore) ListRules(ctx context.Context, status lab.Status, limit int) ([]lab.RuleStrategy, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+ruleCols+` FROM rule_strategies WHERE (? = '' OR status = ?)
		ORDER BY status = 'active' DESC, score IS NULL, score DESC, created_at DESC LIMIT ?`, string(status), string(status), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []lab.RuleStrategy{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveEvaluation implements lab.Store.
func (s *LabStore) SaveEvaluation(ctx context.Context, id string, ev lab.Evaluation, status lab.Status, reason string) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	now := fmtNanos(time.Now())
	res, err := s.db.ExecContext(ctx, `UPDATE rule_strategies SET evaluation = ?, score = ?, evaluated_at = ?, status = ?,
		status_reason = ?, updated_at = ? WHERE id = ?`, string(b), ev.Score, fmtNanos(ev.EvaluatedAt), string(status), reason, now, id)
	return affected(res, err)
}

// SetStatus implements lab.Store.
func (s *LabStore) SetStatus(ctx context.Context, id string, status lab.Status, reason string) error {
	if !status.Valid() {
		return fmt.Errorf("invalid status %q", status)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE rule_strategies SET status = ?, status_reason = ?, updated_at = ? WHERE id = ?`,
		string(status), reason, fmtNanos(time.Now()), id)
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return lab.ErrNotFound
	}
	return nil
}

// SaveRun implements lab.Store.
func (s *LabStore) SaveRun(ctx context.Context, r lab.Run) error {
	sum, err := json.Marshal(r.Summary())
	if err != nil {
		return err
	}
	full, err := json.Marshal(r)
	if err != nil {
		return err
	}
	var finished sql.NullString
	if r.FinishedAt != nil {
		finished = sql.NullString{String: fmtNanos(*r.FinishedAt), Valid: true}
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO lab_runs (id, trigger, status, started_at, finished_at, summary, detail)
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (id) DO UPDATE SET status = excluded.status, finished_at = excluded.finished_at,
		summary = excluded.summary, detail = excluded.detail`, r.ID, r.Trigger, r.Status, fmtNanos(r.StartedAt), finished, string(sum), string(full))
	return err
}

// ListRuns implements lab.Store (summaries, newest first).
func (s *LabStore) ListRuns(ctx context.Context, limit int) ([]lab.Run, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT summary FROM lab_runs ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []lab.Run{}
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		var r lab.Run
		if err := json.Unmarshal([]byte(b), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRun implements lab.Store.
func (s *LabStore) GetRun(ctx context.Context, id string) (lab.Run, error) {
	var b string
	err := s.db.QueryRowContext(ctx, `SELECT detail FROM lab_runs WHERE id = ?`, id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return lab.Run{}, lab.ErrRunNotFound
	}
	if err != nil {
		return lab.Run{}, err
	}
	var r lab.Run
	return r, json.Unmarshal([]byte(b), &r)
}

// BarCoverage lists the stored bars per symbol for a timeframe (all feeds).
func (s *LabStore) BarCoverage(ctx context.Context, timeframe string) ([]lab.Coverage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT symbol, MIN(bar_start), MAX(bar_start), COUNT(*) FROM market_bars
		WHERE timeframe = ? GROUP BY symbol, feed`, timeframe)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []lab.Coverage{}
	for rows.Next() {
		var c lab.Coverage
		var first, last string
		if err := rows.Scan(&c.Symbol, &first, &last, &c.Bars); err != nil {
			return nil, err
		}
		c.First, c.Last = mustTS(first), mustTS(last)
		out = append(out, c)
	}
	return out, rows.Err()
}
