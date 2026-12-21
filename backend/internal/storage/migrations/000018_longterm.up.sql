-- Long-term picks (D-058): saved config and the latest ranking/backtest as
-- JSON, keyed by name. Research only; nothing here touches the book.
CREATE TABLE longterm_state (
    key        TEXT PRIMARY KEY CHECK (key IN ('config', 'ranking', 'backtest')),
    body       TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
