package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// MonthlyReport is one stored monthly report.
type MonthlyReport struct {
	Month  string          `json:"month"`
	SentAt string          `json:"sent_at,omitempty"` // empty until the alert went out
	Phone  bool            `json:"phone"`             // it also reached the phone
	Report json.RawMessage `json:"report"`
}

// SaveMonthly stores a report, keeping sent_at of an earlier version.
func (s *InsightsStore) SaveMonthly(ctx context.Context, month string, body any, now time.Time) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO monthly_reports (month, body, created_at) VALUES (?, ?, ?)
		ON CONFLICT (month) DO UPDATE SET body = excluded.body, created_at = excluded.created_at`, month, string(b), ts(now))
	return err
}

// MarkMonthlySent records that a month's alert went out, and whether it
// reached the phone.
func (s *InsightsStore) MarkMonthlySent(ctx context.Context, month string, phone bool, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE monthly_reports SET sent_at = ?, phone = ? WHERE month = ?`, ts(now), phone, month)
	return err
}

// MonthlySent reports whether a month's alert already went out.
func (s *InsightsStore) MonthlySent(ctx context.Context, month string) (bool, error) {
	var at string
	err := s.db.QueryRowContext(ctx, `SELECT sent_at FROM monthly_reports WHERE month = ?`, month).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return at != "", err
}

// MonthlyReports lists stored reports, newest month first.
func (s *InsightsStore) MonthlyReports(ctx context.Context) ([]MonthlyReport, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT month, body, sent_at, phone FROM monthly_reports ORDER BY month DESC LIMIT 120`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonthlyReport{}
	for rows.Next() {
		var r MonthlyReport
		var body string
		if err := rows.Scan(&r.Month, &body, &r.SentAt, &r.Phone); err != nil {
			return nil, err
		}
		r.Report = json.RawMessage(body)
		out = append(out, r)
	}
	return out, rows.Err()
}
