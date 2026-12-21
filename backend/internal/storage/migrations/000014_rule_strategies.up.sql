-- AI strategy lab: declarative rule strategies (internal/rules) proposed by
-- the local model or the built-in seeds, their walk-forward evaluation, and
-- the lab runs that produced them. A spec is data validated by the rules
-- compiler; nothing stored here is ever executed as code.
CREATE TABLE rule_strategies (
    id            TEXT PRIMARY KEY,                -- rules-<slug>-<hash6>
    spec_hash     TEXT NOT NULL UNIQUE,            -- hash of the trading logic
    name          TEXT NOT NULL,
    spec          TEXT NOT NULL CHECK (json_valid(spec)),
    status        TEXT NOT NULL DEFAULT 'candidate'
                  CHECK (status IN ('candidate', 'active', 'retired', 'rejected')),
    status_reason TEXT NOT NULL DEFAULT '',
    source        TEXT NOT NULL,                   -- lab:ai | lab:seed | ...
    model         TEXT NOT NULL DEFAULT '',
    rationale     TEXT NOT NULL DEFAULT '',        -- proposer's explanation (untrusted text)
    lab_run_id    TEXT NOT NULL DEFAULT '',
    score         REAL,
    evaluation    TEXT CHECK (evaluation IS NULL OR json_valid(evaluation)),
    evaluated_at  TEXT,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);
CREATE INDEX idx_rule_strategies_status ON rule_strategies (status);

CREATE TABLE lab_runs (
    id          TEXT PRIMARY KEY,
    trigger     TEXT NOT NULL,                     -- manual | autopilot | ...
    status      TEXT NOT NULL CHECK (status IN ('running', 'done', 'failed', 'cancelled')),
    started_at  TEXT NOT NULL,
    finished_at TEXT,
    summary     TEXT NOT NULL CHECK (json_valid(summary)),   -- lab.RunSummary
    detail      TEXT NOT NULL CHECK (json_valid(detail))     -- lab.Run (prompts, model output, errors)
);
CREATE INDEX idx_lab_runs_started ON lab_runs (started_at DESC);
