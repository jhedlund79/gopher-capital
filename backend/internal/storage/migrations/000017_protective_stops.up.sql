-- Stop orders the paper (later: live) broker keeps resting at the broker
-- for every open position, so a position stays protected while the app
-- is down, asleep or offline (D-044). One row per placed stop order.
CREATE TABLE protective_stops (
    client_id     TEXT PRIMARY KEY,           -- the broker's client_order_id
    account_id    TEXT NOT NULL REFERENCES accounts (id),
    symbol        TEXT NOT NULL,
    seq           INTEGER NOT NULL,
    qty           INTEGER NOT NULL CHECK (qty > 0),   -- micro-shares
    stop_cents    INTEGER NOT NULL CHECK (stop_cents > 0),
    status        TEXT NOT NULL CHECK (status IN ('pending', 'working', 'done')),
    broker_status TEXT NOT NULL DEFAULT '',
    filled_qty    INTEGER NOT NULL DEFAULT 0,
    note          TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    UNIQUE (account_id, symbol, seq)
);
CREATE INDEX idx_protective_stops_active ON protective_stops (account_id, status) WHERE status <> 'done';
