-- Product features: generated reports (daily summaries and the final
-- session report) are stored so they stay auditable after the fact.
CREATE TABLE reports (
    id          TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL REFERENCES simulation_sessions (id),
    kind        TEXT NOT NULL CHECK (kind IN ('daily', 'final')),
    period      TEXT NOT NULL DEFAULT '',   -- exchange date for daily, '' for final
    created_at  TEXT NOT NULL,
    body        TEXT NOT NULL CHECK (json_valid(body)),
    UNIQUE (session_id, kind, period)
);
CREATE INDEX idx_reports_session ON reports (session_id, created_at);

-- Indexes the activity timeline and the trade journal read by.
CREATE INDEX IF NOT EXISTS idx_orders_signal ON orders (signal_uid);
CREATE INDEX IF NOT EXISTS idx_risk_events_signal ON risk_events (signal_uid);
