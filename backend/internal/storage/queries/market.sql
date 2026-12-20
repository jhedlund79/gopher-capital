-- name: UpsertSymbol :exec
INSERT INTO symbols (symbol, name, exchange, asset_class, status, tradable, provider_id, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
ON CONFLICT (symbol) DO UPDATE SET
    name = excluded.name, exchange = excluded.exchange, asset_class = excluded.asset_class,
    status = excluded.status, tradable = excluded.tradable, provider_id = excluded.provider_id,
    updated_at = excluded.updated_at;

-- name: EnsureSymbol :exec
INSERT INTO symbols (symbol) VALUES (?) ON CONFLICT (symbol) DO NOTHING;

-- name: ListSymbols :many
SELECT * FROM symbols ORDER BY symbol;

-- name: UpsertBar :exec
INSERT INTO market_bars (symbol, timeframe, bar_start, open, high, low, close, volume, trade_count, vwap, feed, source, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (symbol, timeframe, feed, bar_start) DO UPDATE SET
    open = excluded.open, high = excluded.high, low = excluded.low, close = excluded.close,
    volume = excluded.volume, trade_count = excluded.trade_count, vwap = excluded.vwap,
    source = excluded.source, fetched_at = excluded.fetched_at;

-- name: ListBars :many
SELECT * FROM market_bars
WHERE symbol = ? AND timeframe = ? AND feed = ? AND bar_start >= sqlc.arg(from_start) AND bar_start < sqlc.arg(to_start)
ORDER BY bar_start;

-- name: LatestBarStart :one
SELECT CAST(COALESCE(MAX(bar_start), '') AS TEXT) AS latest
FROM market_bars WHERE symbol = ? AND timeframe = ? AND feed = ?;

-- name: InsertQuote :exec
INSERT INTO market_quotes (symbol, quoted_at, bid_price, bid_size, bid_exchange, ask_price, ask_size, ask_exchange, conditions, tape, feed, source, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (symbol, feed, quoted_at) DO NOTHING;

-- name: LatestQuote :one
SELECT * FROM market_quotes WHERE symbol = ? AND feed = ? ORDER BY quoted_at DESC LIMIT 1;

-- name: UpsertSession :exec
INSERT INTO market_calendar (session_date, market, open_at, close_at, early_close, source, fetched_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (session_date) DO UPDATE SET
    market = excluded.market, open_at = excluded.open_at, close_at = excluded.close_at,
    early_close = excluded.early_close, source = excluded.source, fetched_at = excluded.fetched_at;

-- name: DeleteSessionsBetween :exec
DELETE FROM market_calendar WHERE session_date >= sqlc.arg(from_date) AND session_date <= sqlc.arg(to_date);

-- name: ListSessions :many
SELECT * FROM market_calendar
WHERE session_date >= sqlc.arg(from_date) AND session_date <= sqlc.arg(to_date)
ORDER BY session_date;

-- name: InsertCalendarCoverage :exec
INSERT INTO market_calendar_coverage (market, start_date, end_date, fetched_at) VALUES (?, ?, ?, ?)
ON CONFLICT (market, start_date, end_date) DO UPDATE SET fetched_at = excluded.fetched_at;

-- name: ListCalendarCoverage :many
SELECT * FROM market_calendar_coverage WHERE market = ? ORDER BY start_date;
