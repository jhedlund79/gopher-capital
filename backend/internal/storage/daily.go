package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
)

// DailyStore keeps the daily-strategy state (one key/value row per item).
type DailyStore struct{ db *DB }

// Daily returns the daily-strategy store.
func (db *DB) Daily() *DailyStore { return &DailyStore{db: db} }

var _ daily.Store = (*DailyStore)(nil)

// LoadDaily returns the saved JSON for key.
func (s *DailyStore) LoadDaily(ctx context.Context, key string) ([]byte, bool, error) {
	var body string
	err := s.db.QueryRowContext(ctx, `SELECT body FROM daily_strategy_state WHERE key = ?`, key).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return []byte(body), err == nil, err
}

// SaveDaily upserts the JSON for key.
func (s *DailyStore) SaveDaily(ctx context.Context, key string, body []byte, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO daily_strategy_state (key, body, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at`, key, string(body), ts(now))
	return err
}
