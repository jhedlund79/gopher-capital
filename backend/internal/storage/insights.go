package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/sim"
	"github.com/jhedlund79/microtrader-ai/backend/internal/simulation"
)

// InsightsStore serves read-mostly reporting queries (activity timeline,
// session list, trade journal, reports, settings). These are hand-written
// SQL because they are UNIONs and dynamic filters that sqlc handles poorly
// (DECISIONS.md D-028).
type InsightsStore struct {
	db  *DB
	sim *SimStore
}

// Insights returns the reporting store.
func (db *DB) Insights() *InsightsStore { return &InsightsStore{db: db, sim: db.Simulation()} }

// Sessions lists every simulation session, newest first.
func (s *InsightsStore) Sessions(ctx context.Context) ([]simulation.Session, error) {
	rows, err := s.sim.q.ListSimSessions(ctx, 1000)
	if err != nil {
		return nil, err
	}
	out := make([]simulation.Session, 0, len(rows))
	for _, r := range rows {
		out = append(out, sessionFromRow(r))
	}
	return out, nil
}

// Session returns one session.
func (s *InsightsStore) Session(ctx context.Context, id string) (simulation.Session, bool, error) {
	return s.sim.oneSession(s.sim.q.GetSimSession(ctx, id))
}

// AllTrades returns every closed trade for the account, oldest first.
func (s *InsightsStore) AllTrades(ctx context.Context, accountID string) ([]broker.Trade, error) {
	ts, err := s.sim.Trades(ctx, accountID, 1_000_000)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(ts)-1; i < j; i, j = i+1, j-1 {
		ts[i], ts[j] = ts[j], ts[i]
	}
	return ts, nil
}

// Trade returns one trade by id.
func (s *InsightsStore) Trade(ctx context.Context, id int64) (broker.Trade, error) {
	var t broker.Trade
	var opened, closed string
	err := s.db.QueryRowContext(ctx, `SELECT id, account_id, symbol, qty, entry_order_id, exit_order_id, entry_price,
		exit_price, gross_pnl_cents, fees_cents, net_pnl_cents, exit_reason, opened_at, closed_at FROM trades WHERE id = ?`, id).
		Scan(&t.ID, &t.AccountID, &t.Symbol, &t.Qty, &t.EntryOrderID, &t.ExitOrderID, &t.EntryPrice, &t.ExitPrice,
			&t.GrossPnL, &t.Fees, &t.NetPnL, &t.ExitReason, &opened, &closed)
	if err != nil {
		return t, notFound(err)
	}
	t.OpenedAt, t.ClosedAt = mustTS(opened), mustTS(closed)
	return t, nil
}

// Order returns one order by id.
func (s *InsightsStore) Order(ctx context.Context, id string) (broker.Order, error) {
	var o broker.Order
	err := s.sim.InTx(ctx, func(tx sim.Tx) (err error) { o, err = tx.Order(ctx, id); return })
	return o, err
}

// FillsForOrders returns the fills of the given orders, oldest first.
func (s *InsightsStore) FillsForOrders(ctx context.Context, ids ...string) ([]broker.Fill, error) {
	if len(ids) == 0 {
		return []broker.Fill{}, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, order_id, account_id, symbol, side, qty, price_cents, fee_cents,
		slippage_cents, bid, ask, price_source, filled_at FROM fills WHERE order_id IN (?`+strings.Repeat(",?", len(ids)-1)+
		`) ORDER BY filled_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []broker.Fill{}
	for rows.Next() {
		var f broker.Fill
		var side, at string
		if err := rows.Scan(&f.ID, &f.OrderID, &f.AccountID, &f.Symbol, &side, &f.Qty, &f.Price, &f.Fee, &f.Slippage,
			&f.Bid, &f.Ask, &f.PriceSource, &at); err != nil {
			return nil, err
		}
		f.Side, f.FilledAt = broker.Side(side), mustTS(at)
		out = append(out, f)
	}
	return out, rows.Err()
}

// RiskEventsForSignal lists risk events recorded for a signal.
func (s *InsightsStore) RiskEventsForSignal(ctx context.Context, uid string) ([]simulation.RiskEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, account_id, session_id, occurred_at, kind, symbol, signal_uid, blocking,
		message, details FROM risk_events WHERE signal_uid = ? ORDER BY occurred_at, id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRiskEvents(rows)
}

// RiskEventsBetween lists a session's risk events in [from, to), oldest first.
func (s *InsightsStore) RiskEventsBetween(ctx context.Context, sessionID string, from, to time.Time) ([]simulation.RiskEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, account_id, session_id, occurred_at, kind, symbol, signal_uid, blocking,
		message, details FROM risk_events WHERE session_id = ? AND occurred_at >= ? AND occurred_at < ? ORDER BY occurred_at, id`,
		sessionID, ts(from), ts(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRiskEvents(rows)
}

func scanRiskEvents(rows *sql.Rows) ([]simulation.RiskEvent, error) {
	out := []simulation.RiskEvent{}
	for rows.Next() {
		var e simulation.RiskEvent
		var at, details string
		var blocking int64
		if err := rows.Scan(&e.ID, &e.AccountID, &e.SessionID, &at, &e.Kind, &e.Symbol, &e.SignalUID, &blocking,
			&e.Message, &details); err != nil {
			return nil, err
		}
		e.OccurredAt, e.Blocking, e.Details = mustTS(at), blocking == 1, json.RawMessage(details)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ActivityItem is one row of the unified activity timeline.
type ActivityItem struct {
	ID       string          `json:"id"` // source-prefixed, unique
	Time     time.Time       `json:"time"`
	Category string          `json:"category"` // system, security, simulation, settings, market, risk, order, signal, ai
	Action   string          `json:"action"`
	Symbol   string          `json:"symbol,omitempty"`
	Summary  string          `json:"summary"`
	Severity string          `json:"severity"` // info, warn, critical
	Ref      string          `json:"ref,omitempty"`
	Details  json.RawMessage `json:"details,omitempty"`
}

// ActivityFilter narrows the timeline.
type ActivityFilter struct {
	Categories []string
	Symbol     string
	Query      string    // case-insensitive substring of summary/action
	Before     time.Time // exclusive; zero = now
	Since      time.Time // inclusive; zero = all
	Limit      int
}

// activitySQL merges every source into one shape. Each branch yields:
// id, time, category, action, symbol, summary, severity, ref, details.
const activitySQL = `
SELECT 'audit:' || id AS id, occurred_at AS t, category AS category, action AS action, '' AS symbol,
       CASE WHEN category = 'alert' THEN coalesce(json_extract(details, '$.title'), action) || ': ' || coalesce(json_extract(details, '$.body'), '')
            WHEN category = 'settings' THEN 'Settings ' || action || coalesce(' (' || (SELECT group_concat(value, ', ') FROM json_each(details, '$.sections')) || ')', '')
            WHEN category = 'screener' THEN 'Screener (' || action || '): ' ||
                 CASE WHEN json_array_length(details, '$.picks') > 0
                      THEN 'watching ' || (SELECT group_concat(value, ', ') FROM json_each(details, '$.picks'))
                      ELSE 'no new symbols' END
            WHEN category = 'security' THEN 'Refused ' || coalesce(json_extract(details, '$.method'), '') || ' ' ||
                 coalesce(json_extract(details, '$.path'), '') || coalesce(' (' || json_extract(details, '$.reason') || ')', '')
            ELSE upper(substr(action, 1, 1)) || replace(substr(action, 2), '_', ' ') ||
                 coalesce(': ' || json_extract(details, '$.reason'), '') END AS summary,
       CASE WHEN category = 'security' THEN 'warn' ELSE 'info' END AS severity, subject AS ref, details AS details
  FROM audit_events
UNION ALL
SELECT 'risk:' || id, occurred_at, 'risk', kind, symbol, message,
       CASE WHEN kind IN ('daily_loss_halt', 'emergency_stop', 'reconcile_mismatch') THEN 'critical'
            WHEN blocking = 1 THEN 'warn' ELSE 'info' END, signal_uid, details
  FROM risk_events
UNION ALL
SELECT 'order:' || id, created_at, 'order', status, symbol,
       upper(side) || ' ' || printf('%g', qty / 1000000.0) || ' ' || symbol || ' (' || intent || ', ' || reason || ')' ||
       CASE WHEN status = 'rejected' THEN ': ' || reject_reason
            WHEN filled_qty > 0 THEN ' filled ' || printf('%g', filled_qty / 1000000.0) || ' @ ' || printf('%.2f', avg_fill_price_cents / 100.0) ELSE '' END,
       CASE WHEN status = 'rejected' THEN 'warn' ELSE 'info' END, id, '{}'
  FROM orders
UNION ALL
SELECT 'signal:' || id, generated_at, 'signal', action, symbol,
       action || ' ' || symbol || ' @ ' || printf('%.2f', price) || ' score ' || printf('%.2f', score) ||
       CASE WHEN status_reason != '' THEN ' → ' || status || ': ' || status_reason ELSE ' → ' || status END,
       'info', signal_uid, '{}'
  FROM signals
UNION ALL
SELECT 'ai:' || id, created_at, 'ai', CASE WHEN valid = 1 THEN coalesce(action, '') ELSE 'invalid' END, symbol,
       model || ': ' || CASE WHEN valid = 1 THEN coalesce(action, '') || ' (' || printf('%.0f', coalesce(confidence, 0) * 100) ||
       '%) ' || coalesce(reasoning, '') ELSE 'invalid response: ' || error END,
       CASE WHEN valid = 1 THEN 'info' ELSE 'warn' END, coalesce(signal_uid, ''), '{}'
  FROM ai_analyses`

// Activity returns the merged timeline, newest first.
func (s *InsightsStore) Activity(ctx context.Context, f ActivityFilter) ([]ActivityItem, error) {
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	var where []string
	var args []any
	if len(f.Categories) > 0 {
		where = append(where, "category IN (?"+strings.Repeat(",?", len(f.Categories)-1)+")")
		for _, c := range f.Categories {
			args = append(args, c)
		}
	}
	if f.Symbol != "" {
		where = append(where, "symbol = ?")
		args = append(args, f.Symbol)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		where = append(where, "(lower(summary) LIKE ? ESCAPE '\\' OR lower(action) LIKE ? ESCAPE '\\')")
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(q)) + "%"
		args = append(args, like, like)
	}
	if !f.Before.IsZero() {
		where = append(where, "t < ?")
		args = append(args, ts(f.Before))
	}
	if !f.Since.IsZero() {
		where = append(where, "t >= ?")
		args = append(args, ts(f.Since))
	}
	q := `SELECT id, t, category, action, symbol, summary, severity, ref, details FROM (` + activitySQL + `) AS a`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY t DESC, id DESC LIMIT ?"
	args = append(args, f.Limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("activity: %w", err)
	}
	defer rows.Close()
	out := []ActivityItem{}
	for rows.Next() {
		var it ActivityItem
		var at, details string
		if err := rows.Scan(&it.ID, &at, &it.Category, &it.Action, &it.Symbol, &it.Summary, &it.Severity, &it.Ref, &details); err != nil {
			return nil, err
		}
		it.Time = mustTS(at)
		if details != "" && details != "{}" && json.Valid([]byte(details)) {
			it.Details = json.RawMessage(details)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// --- reports ---

// SaveReport upserts a report (one per session, kind and period).
func (s *InsightsStore) SaveReport(ctx context.Context, id, sessionID, kind, period string, body any, now time.Time) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO reports (id, session_id, kind, period, created_at, body) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (session_id, kind, period) DO UPDATE SET body = excluded.body, created_at = excluded.created_at`,
		id, sessionID, kind, period, ts(now), string(b))
	return err
}

// Report returns a stored report body.
func (s *InsightsStore) Report(ctx context.Context, sessionID, kind, period string) (json.RawMessage, time.Time, bool, error) {
	var body, at string
	err := s.db.QueryRowContext(ctx, `SELECT body, created_at FROM reports WHERE session_id = ? AND kind = ? AND period = ?`,
		sessionID, kind, period).Scan(&body, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, err
	}
	return json.RawMessage(body), mustTS(at), true, nil
}

// ReportPeriods lists the periods stored for a session and kind, oldest first.
func (s *InsightsStore) ReportPeriods(ctx context.Context, sessionID, kind string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT period FROM reports WHERE session_id = ? AND kind = ? ORDER BY period`, sessionID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- application settings ---

// Settings returns every stored application setting.
func (s *InsightsStore) Settings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM application_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// PutSettings upserts settings in one transaction.
func (s *InsightsStore) PutSettings(ctx context.Context, kv map[string]string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	for k, v := range kv {
		if _, err := tx.ExecContext(ctx, `INSERT INTO application_settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, v, ts(now)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteSettings removes settings (reverting them to the .env value).
func (s *InsightsStore) DeleteSettings(ctx context.Context, keys []string) error {
	for _, k := range keys {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM application_settings WHERE key = ?`, k); err != nil {
			return err
		}
	}
	return nil
}

// AccountIDForSession returns the account id of a session.
func (s *InsightsStore) AccountIDForSession(ctx context.Context, sessionID string) (string, error) {
	a, err := s.sim.AccountForSession(ctx, sessionID)
	return a.ID, err
}

// --- alert watcher feeds ---

// MaxIDs returns the current max ids of risk_events, trades and fills, so a
// watcher started now only reports what happens next.
func (s *InsightsStore) MaxIDs(ctx context.Context) (risk, trade, fill int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT (SELECT coalesce(max(id), 0) FROM risk_events),
		(SELECT coalesce(max(id), 0) FROM trades), (SELECT coalesce(max(id), 0) FROM fills)`).Scan(&risk, &trade, &fill)
	return
}

// RiskEventsAfter lists risk events with id > after, oldest first.
func (s *InsightsStore) RiskEventsAfter(ctx context.Context, after int64) ([]simulation.RiskEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, account_id, session_id, occurred_at, kind, symbol, signal_uid, blocking,
		message, details FROM risk_events WHERE id > ? ORDER BY id LIMIT 200`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRiskEvents(rows)
}

// TradesAfter lists trades with id > after, oldest first.
func (s *InsightsStore) TradesAfter(ctx context.Context, after int64) ([]broker.Trade, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM trades WHERE id > ? ORDER BY id LIMIT 200`, after)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := make([]broker.Trade, 0, len(ids))
	for _, id := range ids {
		t, err := s.Trade(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// EntryFillsAfter lists buy fills with id > after, oldest first.
func (s *InsightsStore) EntryFillsAfter(ctx context.Context, after int64) ([]broker.Fill, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, order_id, account_id, symbol, side, qty, price_cents, fee_cents,
		slippage_cents, bid, ask, price_source, filled_at FROM fills WHERE id > ? AND side = 'buy' ORDER BY id LIMIT 200`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []broker.Fill{}
	for rows.Next() {
		var f broker.Fill
		var side, at string
		if err := rows.Scan(&f.ID, &f.OrderID, &f.AccountID, &f.Symbol, &side, &f.Qty, &f.Price, &f.Fee, &f.Slippage,
			&f.Bid, &f.Ask, &f.PriceSource, &at); err != nil {
			return nil, err
		}
		f.Side, f.FilledAt = broker.Side(side), mustTS(at)
		out = append(out, f)
	}
	return out, rows.Err()
}
