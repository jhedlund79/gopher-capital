-- name: UpsertStrategy :exec
INSERT INTO strategies (id, name, description, version, enabled)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    name = excluded.name, description = excluded.description, version = excluded.version,
    updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now');

-- name: ListStrategies :many
SELECT * FROM strategies ORDER BY id;

-- name: SetStrategyEnabled :exec
UPDATE strategies SET enabled = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE id = ?;

-- name: ListStrategyParameters :many
SELECT * FROM strategy_parameters WHERE strategy_id = ? ORDER BY key;

-- name: InsertStrategyParameterIfMissing :exec
INSERT INTO strategy_parameters (strategy_id, key, value) VALUES (?, ?, ?)
ON CONFLICT (strategy_id, key) DO NOTHING;

-- name: SetStrategyParameter :exec
INSERT INTO strategy_parameters (strategy_id, key, value) VALUES (?, ?, ?)
ON CONFLICT (strategy_id, key) DO UPDATE SET value = excluded.value, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now');

-- name: InsertSignal :execrows
INSERT INTO signals (signal_uid, strategy_id, strategy_version, params_hash, symbol, timeframe, bar_start, generated_at,
                     action, score, price, stop_price, target_price, indicators, reasons, feed)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (signal_uid) DO NOTHING;

-- name: ListSignals :many
SELECT * FROM signals
WHERE (CAST(sqlc.arg(symbol) AS TEXT) = '' OR symbol = CAST(sqlc.arg(symbol) AS TEXT))
  AND (CAST(sqlc.arg(since) AS TEXT) = '' OR generated_at >= CAST(sqlc.arg(since) AS TEXT))
ORDER BY generated_at DESC, id DESC
LIMIT sqlc.arg(max_rows);

-- name: GetSignalByUID :one
SELECT * FROM signals WHERE signal_uid = ?;

-- name: UpdateSignalStatus :exec
UPDATE signals SET status = ?, status_reason = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE id = ?;

-- name: UpdateSignalStatusByUID :exec
UPDATE signals SET status = ?, status_reason = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now') WHERE signal_uid = ?;
