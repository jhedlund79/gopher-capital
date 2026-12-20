-- Phase 5: simulated account, orders, fills, positions, trades, snapshots
-- and risk state. All money is integer cents (DECISIONS.md D-023).
-- Timestamps are fixed-width UTC RFC 3339 text so they sort.

CREATE TABLE accounts (
    id                  TEXT PRIMARY KEY,
    session_id          TEXT NOT NULL UNIQUE REFERENCES simulation_sessions (id),
    broker              TEXT NOT NULL DEFAULT 'simulator',
    starting_cash_cents INTEGER NOT NULL CHECK (starting_cash_cents > 0),
    cash_cents          INTEGER NOT NULL,
    realized_pnl_cents  INTEGER NOT NULL DEFAULT 0,
    fees_cents          INTEGER NOT NULL DEFAULT 0,
    created_at          TEXT NOT NULL,
    updated_at          TEXT NOT NULL
);

CREATE TABLE orders (
    id                   TEXT PRIMARY KEY,
    client_order_id      TEXT NOT NULL,
    account_id           TEXT NOT NULL REFERENCES accounts (id),
    symbol               TEXT NOT NULL,
    side                 TEXT NOT NULL CHECK (side IN ('buy', 'sell')),
    type                 TEXT NOT NULL CHECK (type IN ('market', 'limit')),
    qty                  INTEGER NOT NULL CHECK (qty > 0),
    filled_qty           INTEGER NOT NULL DEFAULT 0 CHECK (filled_qty >= 0 AND filled_qty <= qty),
    limit_price_cents    INTEGER NOT NULL DEFAULT 0,
    avg_fill_price_cents INTEGER NOT NULL DEFAULT 0,
    filled_value_cents   INTEGER NOT NULL DEFAULT 0,
    fees_cents           INTEGER NOT NULL DEFAULT 0,
    status               TEXT NOT NULL
                         CHECK (status IN ('accepted', 'partially_filled', 'filled', 'canceled', 'rejected')),
    reject_reason        TEXT NOT NULL DEFAULT '',
    intent               TEXT NOT NULL CHECK (intent IN ('entry', 'exit')),
    reason               TEXT NOT NULL DEFAULT '',
    signal_uid           TEXT NOT NULL DEFAULT '',
    stop_cents           INTEGER NOT NULL DEFAULT 0,
    target_cents         INTEGER NOT NULL DEFAULT 0,
    worst_price_cents    INTEGER NOT NULL DEFAULT 0,
    created_at           TEXT NOT NULL,
    updated_at           TEXT NOT NULL,
    UNIQUE (account_id, client_order_id)
);
CREATE INDEX idx_orders_account_created ON orders (account_id, created_at);
CREATE INDEX idx_orders_open ON orders (account_id, status) WHERE status IN ('accepted', 'partially_filled');

CREATE TABLE fills (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    order_id       TEXT NOT NULL REFERENCES orders (id),
    account_id     TEXT NOT NULL REFERENCES accounts (id),
    symbol         TEXT NOT NULL,
    side           TEXT NOT NULL CHECK (side IN ('buy', 'sell')),
    qty            INTEGER NOT NULL CHECK (qty > 0),
    price_cents    INTEGER NOT NULL CHECK (price_cents > 0),
    fee_cents      INTEGER NOT NULL DEFAULT 0,
    slippage_cents INTEGER NOT NULL DEFAULT 0,
    bid            REAL NOT NULL DEFAULT 0,
    ask            REAL NOT NULL DEFAULT 0,
    price_source   TEXT NOT NULL,
    filled_at      TEXT NOT NULL
);
CREATE INDEX idx_fills_account_time ON fills (account_id, filled_at);
CREATE INDEX idx_fills_order ON fills (order_id);

CREATE TABLE positions (
    account_id        TEXT NOT NULL REFERENCES accounts (id),
    symbol            TEXT NOT NULL,
    qty               INTEGER NOT NULL CHECK (qty > 0),
    cost_basis_cents  INTEGER NOT NULL,
    stop_cents        INTEGER NOT NULL DEFAULT 0,
    target_cents      INTEGER NOT NULL DEFAULT 0,
    entry_order_id    TEXT NOT NULL REFERENCES orders (id),
    entry_qty         INTEGER NOT NULL DEFAULT 0,
    entry_value_cents INTEGER NOT NULL DEFAULT 0,
    exit_qty          INTEGER NOT NULL DEFAULT 0,
    exit_value_cents  INTEGER NOT NULL DEFAULT 0,
    fees_cents        INTEGER NOT NULL DEFAULT 0,
    realized_cents    INTEGER NOT NULL DEFAULT 0,
    opened_at         TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    PRIMARY KEY (account_id, symbol)
);

CREATE TABLE trades (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id       TEXT NOT NULL REFERENCES accounts (id),
    symbol           TEXT NOT NULL,
    qty              INTEGER NOT NULL,
    entry_order_id   TEXT NOT NULL REFERENCES orders (id),
    exit_order_id    TEXT NOT NULL REFERENCES orders (id),
    entry_price      REAL NOT NULL,
    exit_price       REAL NOT NULL,
    gross_pnl_cents  INTEGER NOT NULL,
    fees_cents       INTEGER NOT NULL,
    net_pnl_cents    INTEGER NOT NULL,
    exit_reason      TEXT NOT NULL DEFAULT '',
    opened_at        TEXT NOT NULL,
    closed_at        TEXT NOT NULL
);
CREATE INDEX idx_trades_account_closed ON trades (account_id, closed_at);

CREATE TABLE portfolio_snapshots (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id            TEXT NOT NULL REFERENCES accounts (id),
    taken_at              TEXT NOT NULL,
    cash_cents            INTEGER NOT NULL,
    positions_value_cents INTEGER NOT NULL,
    equity_cents          INTEGER NOT NULL,
    realized_pnl_cents    INTEGER NOT NULL,
    unrealized_pnl_cents  INTEGER NOT NULL,
    open_positions        INTEGER NOT NULL
);
CREATE INDEX idx_snapshots_account_time ON portfolio_snapshots (account_id, taken_at);

-- One row per account per exchange date: start-of-day equity (for the
-- daily loss limit) and the halt flag.
CREATE TABLE daily_risk_state (
    account_id         TEXT NOT NULL REFERENCES accounts (id),
    date               TEXT NOT NULL, -- exchange date YYYY-MM-DD
    start_equity_cents INTEGER NOT NULL,
    halted             INTEGER NOT NULL DEFAULT 0 CHECK (halted IN (0, 1)),
    halt_reason        TEXT NOT NULL DEFAULT '',
    halted_at          TEXT NOT NULL DEFAULT '',
    created_at         TEXT NOT NULL,
    PRIMARY KEY (account_id, date)
);

CREATE TABLE risk_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id  TEXT NOT NULL DEFAULT '',
    session_id  TEXT NOT NULL DEFAULT '',
    occurred_at TEXT NOT NULL,
    kind        TEXT NOT NULL,              -- entry_rejected, daily_loss_halt, emergency_stop, reconcile_mismatch, ...
    symbol      TEXT NOT NULL DEFAULT '',
    signal_uid  TEXT NOT NULL DEFAULT '',
    blocking    INTEGER NOT NULL DEFAULT 1 CHECK (blocking IN (0, 1)),
    message     TEXT NOT NULL DEFAULT '',
    details     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(details))
);
CREATE INDEX idx_risk_events_time ON risk_events (occurred_at);
