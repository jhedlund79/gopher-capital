-- AI model leaderboard: verdicts from optional shadow models. A shadow
-- model reviews the same entry signals as the configured model, but its
-- verdict is only recorded and scored, never used for a decision. Kept
-- apart from ai_analyses so nothing that reads the decision path (journal,
-- reports, gate) can ever pick up a shadow verdict.
CREATE TABLE ai_shadow_verdicts (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    signal_uid        TEXT NOT NULL REFERENCES signals (signal_uid),
    symbol            TEXT NOT NULL,
    provider          TEXT NOT NULL,
    model             TEXT NOT NULL,
    prompt_version    TEXT NOT NULL,
    response_raw      TEXT NOT NULL DEFAULT '',
    valid             INTEGER NOT NULL CHECK (valid IN (0, 1)),
    error             TEXT NOT NULL DEFAULT '',
    action            TEXT,                        -- BUY | SELL | HOLD | NO_ACTION when valid
    confidence        REAL,
    reasoning         TEXT,
    risk_flags        TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(risk_flags)),
    holding_period    TEXT,
    latency_ms        INTEGER NOT NULL DEFAULT 0,
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    created_at        TEXT NOT NULL
);
CREATE INDEX idx_ai_shadow_created ON ai_shadow_verdicts (created_at);
CREATE INDEX idx_ai_shadow_signal ON ai_shadow_verdicts (signal_uid);
CREATE INDEX idx_ai_shadow_model ON ai_shadow_verdicts (model);
