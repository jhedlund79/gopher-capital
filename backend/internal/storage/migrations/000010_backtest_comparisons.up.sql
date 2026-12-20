-- Backtest comparison studies (risk profiles / parameter sets side by side,
-- walk-forward splits, AI gate vs no AI). Each replay inside a comparison is
-- also stored in backtest_runs; this table holds the comparison itself.
CREATE TABLE backtest_comparisons (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,
    from_date   TEXT NOT NULL,
    to_date     TEXT NOT NULL,
    summary     TEXT NOT NULL,          -- JSON (backtest.ComparisonSummary)
    result      TEXT NOT NULL           -- JSON (backtest.Comparison)
);
CREATE INDEX backtest_comparisons_created ON backtest_comparisons (created_at DESC);
