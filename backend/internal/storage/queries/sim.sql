-- name: InsertSimSession :exec
INSERT INTO simulation_sessions (id, name, status, starting_capital_cents, duration_days, market_data_feed,
                                 started_at, ends_at, notes, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSimSession :one
SELECT * FROM simulation_sessions WHERE id = ?;

-- name: ActiveSimSession :one
SELECT * FROM simulation_sessions WHERE status IN ('running', 'paused')
ORDER BY created_at DESC LIMIT 1;

-- name: LatestSimSession :one
SELECT * FROM simulation_sessions ORDER BY created_at DESC LIMIT 1;

-- name: ListSimSessions :many
SELECT * FROM simulation_sessions ORDER BY created_at DESC LIMIT ?;

-- name: UpdateSimSessionStatus :exec
UPDATE simulation_sessions
SET status = CAST(sqlc.arg(status) AS TEXT), ended_at = CAST(sqlc.arg(ended_at) AS TEXT),
    notes = CAST(sqlc.arg(notes) AS TEXT), updated_at = CAST(sqlc.arg(updated_at) AS TEXT)
WHERE id = CAST(sqlc.arg(id) AS TEXT);

-- name: InsertAccount :exec
INSERT INTO accounts (id, session_id, broker, starting_cash_cents, cash_cents, realized_pnl_cents, fees_cents,
                      created_at, updated_at)
VALUES (?, ?, ?, ?, ?, 0, 0, ?, ?);

-- name: GetAccount :one
SELECT * FROM accounts WHERE id = ?;

-- name: AccountForSession :one
SELECT * FROM accounts WHERE session_id = ?;

-- name: UpdateAccount :exec
UPDATE accounts SET cash_cents = ?, realized_pnl_cents = ?, fees_cents = ?, updated_at = ? WHERE id = ?;

-- name: InsertOrder :exec
INSERT INTO orders (id, client_order_id, account_id, symbol, side, type, qty, filled_qty, limit_price_cents,
                    avg_fill_price_cents, filled_value_cents, fees_cents, status, reject_reason, intent, reason,
                    signal_uid, stop_cents, target_cents, worst_price_cents, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateOrder :exec
UPDATE orders
SET filled_qty = ?, avg_fill_price_cents = ?, filled_value_cents = ?, fees_cents = ?, status = ?,
    reject_reason = ?, updated_at = ?
WHERE id = ?;

-- name: GetOrder :one
SELECT * FROM orders WHERE id = ?;

-- name: OrderByClientID :one
SELECT * FROM orders WHERE account_id = ? AND client_order_id = ?;

-- name: ListOrders :many
SELECT * FROM orders
WHERE account_id = sqlc.arg(account_id)
  AND (CAST(sqlc.arg(symbol) AS TEXT) = '' OR symbol = CAST(sqlc.arg(symbol) AS TEXT))
  AND (CAST(sqlc.arg(open_only) AS INTEGER) = 0 OR status IN ('accepted', 'partially_filled'))
  AND created_at >= CAST(sqlc.arg(since) AS TEXT)
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(max_rows);

-- name: CountEntriesSince :one
SELECT COUNT(*) FROM orders
WHERE account_id = CAST(sqlc.arg(account_id) AS TEXT) AND intent = 'entry' AND created_at >= CAST(sqlc.arg(since) AS TEXT)
  AND (filled_qty > 0 OR status IN ('accepted', 'partially_filled'))
  AND signal_uid NOT LIKE 'manual|%';

-- name: InsertFill :one
INSERT INTO fills (order_id, account_id, symbol, side, qty, price_cents, fee_cents, slippage_cents, bid, ask,
                   price_source, filled_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: ListFills :many
SELECT * FROM fills WHERE account_id = ? ORDER BY filled_at DESC, id DESC LIMIT ?;

-- name: AllFills :many
SELECT * FROM fills WHERE account_id = ? ORDER BY id;

-- name: GetPosition :one
SELECT * FROM positions WHERE account_id = ? AND symbol = ?;

-- name: ListPositions :many
SELECT * FROM positions WHERE account_id = ? ORDER BY symbol;

-- name: UpsertPosition :exec
INSERT INTO positions (account_id, symbol, qty, cost_basis_cents, stop_cents, target_cents, entry_order_id,
                       entry_qty, entry_value_cents, exit_qty, exit_value_cents, fees_cents, realized_cents,
                       opened_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (account_id, symbol) DO UPDATE SET
    qty = excluded.qty, cost_basis_cents = excluded.cost_basis_cents, stop_cents = excluded.stop_cents,
    target_cents = excluded.target_cents, entry_qty = excluded.entry_qty,
    entry_value_cents = excluded.entry_value_cents, exit_qty = excluded.exit_qty,
    exit_value_cents = excluded.exit_value_cents, fees_cents = excluded.fees_cents,
    realized_cents = excluded.realized_cents, updated_at = excluded.updated_at;

-- name: DeletePosition :exec
DELETE FROM positions WHERE account_id = ? AND symbol = ?;

-- name: InsertTrade :one
INSERT INTO trades (account_id, symbol, qty, entry_order_id, exit_order_id, entry_price, exit_price,
                    gross_pnl_cents, fees_cents, net_pnl_cents, exit_reason, opened_at, closed_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: ListTrades :many
SELECT * FROM trades WHERE account_id = ? ORDER BY closed_at DESC, id DESC LIMIT ?;

-- name: InsertSnapshot :exec
INSERT INTO portfolio_snapshots (account_id, taken_at, cash_cents, positions_value_cents, equity_cents,
                                 realized_pnl_cents, unrealized_pnl_cents, open_positions)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListSnapshots :many
SELECT * FROM portfolio_snapshots
WHERE account_id = CAST(sqlc.arg(account_id) AS TEXT) AND taken_at >= CAST(sqlc.arg(since) AS TEXT)
ORDER BY taken_at
LIMIT sqlc.arg(max_rows);

-- name: LatestSnapshot :one
SELECT * FROM portfolio_snapshots WHERE account_id = ? ORDER BY taken_at DESC, id DESC LIMIT 1;

-- name: GetDailyState :one
SELECT * FROM daily_risk_state WHERE account_id = ? AND date = ?;

-- name: InsertDailyState :exec
INSERT INTO daily_risk_state (account_id, date, start_equity_cents, created_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (account_id, date) DO NOTHING;

-- name: HaltDay :exec
UPDATE daily_risk_state SET halted = 1, halt_reason = ?, halted_at = ?
WHERE account_id = ? AND date = ? AND halted = 0;

-- name: InsertRiskEvent :exec
INSERT INTO risk_events (account_id, session_id, occurred_at, kind, symbol, signal_uid, blocking, message, details)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListRiskEvents :many
SELECT * FROM risk_events
WHERE (CAST(sqlc.arg(session_id) AS TEXT) = '' OR session_id = CAST(sqlc.arg(session_id) AS TEXT))
ORDER BY occurred_at DESC, id DESC
LIMIT sqlc.arg(max_rows);
