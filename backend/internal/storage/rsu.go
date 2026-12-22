package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/rsu"
)

// RSUStore keeps the company stock tracker (hand-written SQL).
type RSUStore struct{ db *DB }

// RSU returns the company stock store.
func (db *DB) RSU() *RSUStore { return &RSUStore{db: db} }

var _ rsu.Store = (*RSUStore)(nil)

// Settings returns the settings and latest price; false when never saved.
func (s *RSUStore) Settings(ctx context.Context) (rsu.Settings, rsu.Quote, bool, error) {
	var set rsu.Settings
	var q rsu.Quote
	var other sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT symbol, other_savings_cents, price_micro, price_date FROM rsu_settings WHERE id = 1`).
		Scan(&set.Symbol, &other, &q.Price, &q.Date)
	if errors.Is(err, sql.ErrNoRows) {
		return set, q, false, nil
	}
	if other.Valid {
		c := money.Cents(other.Int64)
		set.OtherSavings = &c
	}
	return set, q, err == nil, err
}

// SaveSettings upserts the settings and latest price.
func (s *RSUStore) SaveSettings(ctx context.Context, set rsu.Settings, q rsu.Quote, now time.Time) error {
	var other sql.NullInt64
	if set.OtherSavings != nil {
		other = sql.NullInt64{Int64: int64(*set.OtherSavings), Valid: true}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO rsu_settings (id, symbol, other_savings_cents, price_micro, price_date, updated_at) VALUES (1, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET symbol = excluded.symbol, other_savings_cents = excluded.other_savings_cents,
			price_micro = excluded.price_micro, price_date = excluded.price_date, updated_at = excluded.updated_at`,
		set.Symbol, other, int64(q.Price), q.Date, ts(now))
	return err
}

// Vests returns all vests, oldest first.
func (s *RSUStore) Vests(ctx context.Context) ([]rsu.Vest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, vest_date, grant_name, shares_micro, withheld_micro, withheld_known, price_micro, source, import_key, shares_at FROM rsu_vests ORDER BY vest_date, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rsu.Vest
	for rows.Next() {
		var v rsu.Vest
		var saved string
		if err := rows.Scan(&v.ID, &v.Date, &v.Grant, &v.Shares, &v.Withheld, &v.WithheldKnown, &v.Price, &v.Source, &v.Key, &saved); err != nil {
			return nil, err
		}
		v.Saved = market.ExchangeDate(mustTS(saved))
		out = append(out, v)
	}
	return out, rows.Err()
}

// Sales returns all sales, oldest first.
func (s *RSUStore) Sales(ctx context.Context) ([]rsu.Sale, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, vest_id, sale_date, shares_micro, proceeds_cents, source, import_key FROM rsu_sales ORDER BY sale_date, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rsu.Sale
	for rows.Next() {
		var x rsu.Sale
		if err := rows.Scan(&x.ID, &x.VestID, &x.Date, &x.Shares, &x.Proceeds, &x.Source, &x.Key); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SaveBatch inserts (ID 0) or updates vests and inserts sales, all or nothing.
func (s *RSUStore) SaveBatch(ctx context.Context, vests []rsu.Vest, sales []rsu.Sale, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	at := ts(now)
	for _, v := range vests {
		if v.ID == 0 {
			_, err = tx.ExecContext(ctx, `INSERT INTO rsu_vests (vest_date, grant_name, shares_micro, withheld_micro, withheld_known, price_micro, source, import_key, updated_at, shares_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				v.Date, v.Grant, int64(v.Shares), int64(v.Withheld), v.WithheldKnown, int64(v.Price), v.Source, v.Key, at, at)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE rsu_vests SET shares_at = CASE WHEN shares_micro = ? THEN shares_at ELSE ? END, vest_date = ?, grant_name = ?, shares_micro = ?, withheld_micro = ?, withheld_known = ?, price_micro = ?, source = ?, import_key = ?, updated_at = ? WHERE id = ?`,
				int64(v.Shares), at, v.Date, v.Grant, int64(v.Shares), int64(v.Withheld), v.WithheldKnown, int64(v.Price), v.Source, v.Key, at, v.ID)
		}
		if err != nil {
			return fmt.Errorf("save vest: %w", err)
		}
	}
	for _, x := range sales {
		if _, err := tx.ExecContext(ctx, `INSERT INTO rsu_sales (vest_id, sale_date, shares_micro, proceeds_cents, source, import_key, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			x.VestID, x.Date, int64(x.Shares), int64(x.Proceeds), x.Source, x.Key, at); err != nil {
			return fmt.Errorf("save sale: %w", err)
		}
	}
	return tx.Commit()
}

// DeleteVest removes a vest and, by cascade, its sales.
func (s *RSUStore) DeleteVest(ctx context.Context, id int64) (bool, error) {
	r, err := s.db.ExecContext(ctx, `DELETE FROM rsu_vests WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n > 0, err
}

// DeleteSale removes a sale and remembers an imported one as deleted.
func (s *RSUStore) DeleteSale(ctx context.Context, id int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO rsu_deleted_sales (import_key, vest_id)
		SELECT import_key, vest_id FROM rsu_sales WHERE id = ? AND import_key <> ''`, id); err != nil {
		return false, err
	}
	r, err := tx.ExecContext(ctx, `DELETE FROM rsu_sales WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, tx.Commit()
}

// DeletedSales returns the import keys of deleted sales.
func (s *RSUStore) DeletedSales(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT import_key FROM rsu_deleted_sales`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}
