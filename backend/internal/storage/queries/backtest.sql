-- name: InsertBacktestRun :exec
INSERT INTO backtest_runs (id, name, created_at, from_date, to_date, symbols, strategy_id, params_hash, fingerprint,
                           net_pnl_cents, trades, summary, result)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListBacktestSummaries :many
SELECT summary FROM backtest_runs ORDER BY created_at DESC LIMIT ?;

-- name: GetBacktestResult :one
SELECT result FROM backtest_runs WHERE id = ?;

