-- Phase 4: local AI model configuration and every analysis it produced.

CREATE TABLE model_configurations (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    provider    TEXT NOT NULL,                       -- ollama
    model       TEXT NOT NULL,                       -- e.g. qwen3.6:27b
    base_url    TEXT NOT NULL,
    options     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(options)),
    digest      TEXT NOT NULL DEFAULT '',
    first_seen  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    last_used   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    UNIQUE (provider, model, base_url, options)
);

CREATE TABLE ai_analyses (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    signal_uid        TEXT REFERENCES signals (signal_uid),   -- NULL for ad-hoc analyses
    symbol            TEXT NOT NULL,
    model_config_id   INTEGER REFERENCES model_configurations (id),
    provider          TEXT NOT NULL,
    model             TEXT NOT NULL,
    prompt_version    TEXT NOT NULL,
    system_prompt     TEXT NOT NULL,
    prompt            TEXT NOT NULL,
    response_raw      TEXT NOT NULL DEFAULT '',
    valid             INTEGER NOT NULL CHECK (valid IN (0, 1)),
    error             TEXT NOT NULL DEFAULT '',
    action            TEXT,                                    -- BUY | SELL | HOLD | NO_ACTION when valid
    confidence        REAL,
    reasoning         TEXT,
    risk_flags        TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(risk_flags)),
    holding_period    TEXT,
    latency_ms        INTEGER NOT NULL DEFAULT 0,
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    created_at        TEXT NOT NULL
);
CREATE INDEX idx_ai_analyses_created ON ai_analyses (created_at);
CREATE INDEX idx_ai_analyses_signal ON ai_analyses (signal_uid);
CREATE INDEX idx_ai_analyses_model ON ai_analyses (model);
