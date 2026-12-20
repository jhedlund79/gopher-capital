-- Completed backtest runs. The full result (metrics, trades, equity curve,
-- assumptions) is stored as JSON; summary columns support listing.
CREATE TABLE backtest_runs (
    id             TEXT PRIMARY KEY,
    name           TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL,
    from_date      TEXT NOT NULL,
    to_date        TEXT NOT NULL,
    symbols        TEXT NOT NULL,          -- JSON array
    strategy_id    TEXT NOT NULL,
    params_hash    TEXT NOT NULL,
    fingerprint    TEXT NOT NULL,
    net_pnl_cents  INTEGER NOT NULL,
    trades         INTEGER NOT NULL,
    summary        TEXT NOT NULL,          -- JSON (backtest.Summary)
    result         TEXT NOT NULL           -- JSON (backtest.Result)
);
CREATE INDEX backtest_runs_created ON backtest_runs (created_at DESC);
