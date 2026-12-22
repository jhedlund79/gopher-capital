CREATE TABLE longterm_state_new (
    key        TEXT PRIMARY KEY CHECK (key IN ('config', 'ranking', 'backtest', 'portfolio')),
    body       TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
INSERT INTO longterm_state_new (key, body, updated_at) SELECT key, body, updated_at FROM longterm_state WHERE key <> 'calls';
DROP TABLE longterm_state;
ALTER TABLE longterm_state_new RENAME TO longterm_state;
