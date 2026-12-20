-- name: InsertBacktestComparison :exec
INSERT INTO backtest_comparisons (id, name, created_at, from_date, to_date, summary, result)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListBacktestComparisonSummaries :many
SELECT summary FROM backtest_comparisons ORDER BY created_at DESC LIMIT ?;

-- name: GetBacktestComparisonResult :one
SELECT result FROM backtest_comparisons WHERE id = ?;
