package autopilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/candidates"
)

// SQLStore persists autopilot decisions, runs and state in the main
// SQLite database (autopilot_changes, autopilot_runs, autopilot_state,
// migration 000015). Hand-written SQL, independent of sqlc-generated code.
type SQLStore struct{ db *sql.DB }

var _ Store = (*SQLStore)(nil)

// NewSQLStore returns a store on db.
func NewSQLStore(db *sql.DB) *SQLStore { return &SQLStore{db: db} }

const tsLayout = "2006-01-02T15:04:05.000000000Z"

func ts(t time.Time) string { return t.UTC().Format(tsLayout) }

func parseTS(s string) (time.Time, error) { return time.Parse(time.RFC3339Nano, s) }

// State implements Store.
func (s *SQLStore) State(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM autopilot_state WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// PutState implements Store.
func (s *SQLStore) PutState(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO autopilot_state (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, value, ts(time.Now()))
	return err
}

func jsonOr(v any, empty string) string {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return empty
	}
	return string(b)
}

func rawOr(r json.RawMessage) string {
	if len(r) == 0 || !json.Valid(r) {
		return "{}"
	}
	return string(r)
}

// InsertChange implements Store.
func (s *SQLStore) InsertChange(ctx context.Context, c Change) (int64, error) {
	var related any
	if c.RelatedID != 0 {
		related = c.RelatedID
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO autopilot_changes (created_at, updated_at, action, status, run_id, related_id,
		source, kind, strategy_id, candidate, before_state, after_state, evidence, reasons, explanation, explanation_model)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ts(c.CreatedAt), ts(c.UpdatedAt), c.Action, c.Status, c.RunID, related, c.Source, string(c.Kind), c.StrategyID,
		jsonOr(c.Candidate, "{}"), rawOr(c.Before), rawOr(c.After), jsonOr(changeExtra{c.Evidence, c.Diff}, "{}"),
		jsonOr(c.Reasons, "[]"), c.Explanation, c.ExplanationModel)
	if err != nil {
		return 0, fmt.Errorf("insert autopilot change: %w", err)
	}
	return res.LastInsertId()
}

// changeExtra is stored in the evidence column (metrics and the diff).
type changeExtra struct {
	Evidence Evidence    `json:"evidence"`
	Diff     []ParamDiff `json:"diff"`
}

// UpdateChange implements Store (status, evidence, reasons).
func (s *SQLStore) UpdateChange(ctx context.Context, c Change) error {
	res, err := s.db.ExecContext(ctx, `UPDATE autopilot_changes SET updated_at = ?, status = ?, evidence = ?, reasons = ? WHERE id = ?`,
		ts(c.UpdatedAt), c.Status, jsonOr(changeExtra{c.Evidence, c.Diff}, "{}"), jsonOr(c.Reasons, "[]"), c.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const changeCols = `id, created_at, updated_at, action, status, run_id, coalesce(related_id, 0), source, kind, strategy_id,
	candidate, before_state, after_state, evidence, reasons, explanation, explanation_model`

func scanChange(sc interface{ Scan(...any) error }) (Change, error) {
	var c Change
	var created, updated, kind, cand, before, after, evidence, reasons string
	if err := sc.Scan(&c.ID, &created, &updated, &c.Action, &c.Status, &c.RunID, &c.RelatedID, &c.Source, &kind, &c.StrategyID,
		&cand, &before, &after, &evidence, &reasons, &c.Explanation, &c.ExplanationModel); err != nil {
		return c, err
	}
	c.CreatedAt, _ = parseTS(created)
	c.UpdatedAt, _ = parseTS(updated)
	c.Kind = candidates.Kind(kind)
	_ = json.Unmarshal([]byte(cand), &c.Candidate)
	c.Before, c.After = json.RawMessage(before), json.RawMessage(after)
	var ex changeExtra
	_ = json.Unmarshal([]byte(evidence), &ex)
	c.Evidence, c.Diff = ex.Evidence, ex.Diff
	if c.Diff == nil {
		c.Diff = []ParamDiff{}
	}
	_ = json.Unmarshal([]byte(reasons), &c.Reasons)
	if c.Reasons == nil {
		c.Reasons = []string{}
	}
	return c, nil
}

// Change implements Store.
func (s *SQLStore) Change(ctx context.Context, id int64) (Change, error) {
	c, err := scanChange(s.db.QueryRowContext(ctx, `SELECT `+changeCols+` FROM autopilot_changes WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// Changes implements Store (newest first).
func (s *SQLStore) Changes(ctx context.Context, limit int) ([]Change, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+changeCols+` FROM autopilot_changes ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		c, err := scanChange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveRun implements Store (insert or replace).
func (s *SQLStore) SaveRun(ctx context.Context, r Run) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO autopilot_runs (id, started_at, trigger, status, body) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET status = excluded.status, body = excluded.body`, r.ID, ts(r.StartedAt), r.Trigger, r.Status, string(body))
	return err
}

// Runs implements Store (newest first).
func (s *SQLStore) Runs(ctx context.Context, limit int) ([]Run, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx, `SELECT body FROM autopilot_runs ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		var r Run
		if err := json.Unmarshal([]byte(b), &r); err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
