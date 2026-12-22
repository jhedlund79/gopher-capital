package storage

import (
	"context"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/invest"
)

// InvestStore keeps the paper portfolios.
type InvestStore struct{ db *DB }

// Invest returns the paper portfolio store.
func (db *DB) Invest() *InvestStore { return &InvestStore{db: db} }

var _ invest.Store = (*InvestStore)(nil)

// Portfolios returns the saved JSON of every portfolio by ID.
func (s *InvestStore) Portfolios(ctx context.Context) (map[int64][]byte, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, body FROM paper_portfolios`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]byte{}
	for rows.Next() {
		var id int64
		var body string
		if err := rows.Scan(&id, &body); err != nil {
			return nil, err
		}
		out[id] = []byte(body)
	}
	return out, rows.Err()
}

// SavePortfolio upserts one portfolio.
func (s *InvestStore) SavePortfolio(ctx context.Context, id int64, body []byte, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO paper_portfolios (id, body, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET body = excluded.body, updated_at = excluded.updated_at`, id, string(body), ts(now))
	return err
}

// DeletePortfolio removes one portfolio.
func (s *InvestStore) DeletePortfolio(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM paper_portfolios WHERE id = ?`, id)
	return err
}
