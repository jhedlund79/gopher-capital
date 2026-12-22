package storage

import (
	"context"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// StopStore persists broker-held protective stops (alpacapaper.StopStore).
type StopStore struct{ db *DB }

// Stops returns the protective stop store.
func (db *DB) Stops() *StopStore { return &StopStore{db: db} }

var _ alpacapaper.StopStore = (*StopStore)(nil)

// ActiveStops lists the account's stops that are not done.
func (s *StopStore) ActiveStops(ctx context.Context, accountID string) ([]alpacapaper.ProtectiveStop, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT client_id, account_id, symbol, seq, qty, stop_cents, status, broker_status, filled_qty, note, created_at, updated_at
		FROM protective_stops WHERE account_id = ? AND status <> 'done' ORDER BY symbol, seq`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []alpacapaper.ProtectiveStop
	for rows.Next() {
		var p alpacapaper.ProtectiveStop
		var qty, filled, stop int64
		var created, updated string
		if err := rows.Scan(&p.ClientID, &p.AccountID, &p.Symbol, &p.Seq, &qty, &stop, &p.Status, &p.BrokerStatus, &filled, &p.Note, &created, &updated); err != nil {
			return nil, err
		}
		p.Qty, p.FilledQty, p.StopCents = money.Shares(qty), money.Shares(filled), money.Cents(stop)
		p.CreatedAt, p.UpdatedAt = mustTS(created), mustTS(updated)
		out = append(out, p)
	}
	return out, rows.Err()
}

// NextStopSeq returns the next sequence number for (account, symbol).
func (s *StopStore) NextStopSeq(ctx context.Context, accountID, symbol string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM protective_stops WHERE account_id = ? AND symbol = ?`, accountID, symbol).Scan(&n)
	return n, err
}

// SaveStop inserts or updates a stop by client id.
func (s *StopStore) SaveStop(ctx context.Context, p alpacapaper.ProtectiveStop) error {
	now := time.Now().UTC()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = now
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO protective_stops (client_id, account_id, symbol, seq, qty, stop_cents, status, broker_status, filled_qty, note, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (client_id) DO UPDATE SET status = excluded.status, broker_status = excluded.broker_status,
			filled_qty = excluded.filled_qty, note = excluded.note, updated_at = excluded.updated_at`,
		p.ClientID, p.AccountID, p.Symbol, p.Seq, int64(p.Qty), int64(p.StopCents), p.Status, p.BrokerStatus, int64(p.FilledQty), p.Note,
		ts(p.CreatedAt), ts(p.UpdatedAt))
	return err
}

// RecentStops lists the account's latest stops (any status), newest first.
func (s *StopStore) RecentStops(ctx context.Context, accountID string, limit int) ([]alpacapaper.ProtectiveStop, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT client_id, account_id, symbol, seq, qty, stop_cents, status, broker_status, filled_qty, note, created_at, updated_at
		FROM protective_stops WHERE account_id = ? ORDER BY created_at DESC LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []alpacapaper.ProtectiveStop{}
	for rows.Next() {
		var p alpacapaper.ProtectiveStop
		var qty, filled, stop int64
		var created, updated string
		if err := rows.Scan(&p.ClientID, &p.AccountID, &p.Symbol, &p.Seq, &qty, &stop, &p.Status, &p.BrokerStatus, &filled, &p.Note, &created, &updated); err != nil {
			return nil, err
		}
		p.Qty, p.FilledQty, p.StopCents = money.Shares(qty), money.Shares(filled), money.Cents(stop)
		p.CreatedAt, p.UpdatedAt = mustTS(created), mustTS(updated)
		out = append(out, p)
	}
	return out, rows.Err()
}
