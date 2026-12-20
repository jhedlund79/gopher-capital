-- Phase 3: strategies, their parameters, and generated signals.

CREATE TABLE strategies (
    id          TEXT PRIMARY KEY,                 -- e.g. momentum
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    version     INTEGER NOT NULL CHECK (version > 0),
    enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE strategy_parameters (
    strategy_id TEXT NOT NULL REFERENCES strategies (id) ON DELETE CASCADE,
    key         TEXT NOT NULL,
    value       TEXT NOT NULL CHECK (json_valid(value)),   -- JSON scalar
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    PRIMARY KEY (strategy_id, key)
);

CREATE TABLE signals (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    signal_uid       TEXT NOT NULL UNIQUE,         -- deterministic: strategy|version|params|symbol|tf|bar → idempotent
    strategy_id      TEXT NOT NULL REFERENCES strategies (id),
    strategy_version INTEGER NOT NULL,
    params_hash      TEXT NOT NULL,
    symbol           TEXT NOT NULL REFERENCES symbols (symbol),
    timeframe        TEXT NOT NULL,
    bar_start        TEXT NOT NULL,                -- bar the decision was made on (UTC)
    generated_at     TEXT NOT NULL,
    action           TEXT NOT NULL CHECK (action IN ('ENTER_LONG', 'EXIT_LONG')),
    score            REAL NOT NULL,
    price            REAL NOT NULL CHECK (price > 0),
    stop_price       REAL,
    target_price     REAL,
    indicators       TEXT NOT NULL CHECK (json_valid(indicators)),
    reasons          TEXT NOT NULL CHECK (json_valid(reasons)),
    feed             TEXT NOT NULL,
    status           TEXT NOT NULL DEFAULT 'new'
                     CHECK (status IN ('new', 'ai_reviewed', 'accepted', 'rejected', 'expired', 'executed')),
    status_reason    TEXT NOT NULL DEFAULT '',
    updated_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX idx_signals_generated_at ON signals (generated_at);
CREATE INDEX idx_signals_symbol_bar ON signals (symbol, bar_start);
CREATE INDEX idx_signals_status ON signals (status);
