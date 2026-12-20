-- name: ListTradeEntrySignals :many
-- The signal UID behind each closed trade's entry order (its first field is
-- the strategy ID), for per-strategy attribution.
SELECT t.id, o.signal_uid
FROM trades t
JOIN orders o ON o.id = t.entry_order_id
WHERE t.account_id = ?;
