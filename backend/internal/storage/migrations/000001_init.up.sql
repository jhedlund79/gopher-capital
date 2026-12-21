-- Phase 1 foundation tables. Later phases add their own migrations.
-- Timestamps are UTC RFC 3339 text.

CREATE TABLE application_settings (
    key         TEXT PRIMARY KEY,
    value       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE TABLE audit_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    occurred_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    category    TEXT NOT NULL,              -- e.g. system, security, simulation, order, risk, ai
    action      TEXT NOT NULL,              -- e.g. startup, auth_failed
    actor       TEXT NOT NULL DEFAULT 'system',
    subject     TEXT NOT NULL DEFAULT '',   -- id of the thing acted on, if any
    details     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(details))
);
CREATE INDEX idx_audit_events_occurred_at ON audit_events (occurred_at);
CREATE INDEX idx_audit_events_category_action ON audit_events (category, action);

CREATE TABLE simulation_sessions (
    id                     TEXT PRIMARY KEY,   -- UUID
    name                   TEXT NOT NULL DEFAULT '',
    status                 TEXT NOT NULL DEFAULT 'pending'
                           CHECK (status IN ('pending', 'running', 'paused', 'completed', 'aborted')),
    starting_capital_cents INTEGER NOT NULL CHECK (starting_capital_cents > 0),
    duration_days          INTEGER NOT NULL CHECK (duration_days > 0),
    market_data_feed       TEXT NOT NULL DEFAULT 'iex',
    started_at             TEXT,
    ends_at                TEXT,
    ended_at               TEXT,
    notes                  TEXT NOT NULL DEFAULT '',
    created_at             TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    updated_at             TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);
CREATE INDEX idx_simulation_sessions_status ON simulation_sessions (status);
-- At most one session may be running at a time.
CREATE UNIQUE INDEX uq_simulation_sessions_one_running
    ON simulation_sessions (status) WHERE status = 'running';
