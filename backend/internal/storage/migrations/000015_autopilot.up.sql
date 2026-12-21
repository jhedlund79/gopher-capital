-- Autopilot: automatic strategy-parameter promotion with guardrails and
-- rollback. Every decision (promotion, rollback, manual revert, rejection)
-- is one row; promotions are updated as monitoring confirms or rolls them
-- back. Risk limits are never stored or changed here.
CREATE TABLE autopilot_changes (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    action            TEXT NOT NULL CHECK (action IN ('promote', 'rollback', 'revert', 'reject')),
    status            TEXT NOT NULL,              -- monitoring | confirmed | rolled_back | reverted | superseded | rejected | done
    run_id            TEXT NOT NULL DEFAULT '',
    related_id        INTEGER,                    -- rollback/revert → the promotion it undid
    source            TEXT NOT NULL DEFAULT '',   -- tuner:search, tuner:ai, lab:ai, autopilot, user
    kind              TEXT NOT NULL DEFAULT 'params',
    strategy_id       TEXT NOT NULL DEFAULT '',
    candidate         TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(candidate)),
    before_state      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(before_state)),
    after_state       TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(after_state)),
    evidence          TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(evidence)),
    reasons           TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(reasons)),
    explanation       TEXT NOT NULL DEFAULT '',
    explanation_model TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_autopilot_changes_status ON autopilot_changes (status);
CREATE INDEX idx_autopilot_changes_created ON autopilot_changes (created_at);

CREATE TABLE autopilot_runs (
    id          TEXT PRIMARY KEY,
    started_at  TEXT NOT NULL,
    trigger     TEXT NOT NULL,                    -- nightly | weekly | manual
    status      TEXT NOT NULL,                    -- running | done | failed | skipped | cancelled
    body        TEXT NOT NULL CHECK (json_valid(body))
);
CREATE INDEX idx_autopilot_runs_started ON autopilot_runs (started_at);

-- Settings and scheduler bookkeeping (key → JSON).
CREATE TABLE autopilot_state (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
