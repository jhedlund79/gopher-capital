package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/longterm"
)

// LongtermStore keeps the long-term picks state (hand-written SQL: one
// key/value row per item).
type LongtermStore struct{ db *DB }

// Longterm returns the long-term picks store.
func (db *DB) Longterm() *LongtermStore { return &LongtermStore{db: db} }

var _ longterm.Store = (*LongtermStore)(nil)

// LoadLongterm returns the saved JSON for key.
func (s *LongtermStore) LoadLongterm(ctx context.Context, key string) ([]byte, bool, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body FROM longterm_state WHERE key = ?`, key).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(body), true, nil
}

// SaveLongterm upserts the JSON for key.
func (s *LongtermStore) SaveLongterm(ctx context.Context, key string, body []byte, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO longterm_state (key, body, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at`, key, string(body), ts(now))
	return err
}
