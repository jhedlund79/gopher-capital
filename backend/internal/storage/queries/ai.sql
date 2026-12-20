-- name: UpsertModelConfig :one
INSERT INTO model_configurations (provider, model, base_url, options, digest)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (provider, model, base_url, options) DO UPDATE SET
    digest = CASE WHEN excluded.digest != '' THEN excluded.digest ELSE model_configurations.digest END,
    last_used = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
RETURNING id;

-- name: ListModelConfigs :many
SELECT * FROM model_configurations ORDER BY last_used DESC;

-- name: InsertAnalysis :one
INSERT INTO ai_analyses (signal_uid, symbol, model_config_id, provider, model, prompt_version, system_prompt, prompt,
                         response_raw, valid, error, action, confidence, reasoning, risk_flags, holding_period,
                         latency_ms, prompt_tokens, completion_tokens, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: ListAnalyses :many
SELECT * FROM ai_analyses
WHERE (CAST(sqlc.arg(symbol) AS TEXT) = '' OR symbol = CAST(sqlc.arg(symbol) AS TEXT))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(max_rows);

-- name: LatestAnalysisForSignal :one
SELECT * FROM ai_analyses WHERE signal_uid = ? ORDER BY id DESC LIMIT 1;

-- name: ModelStats :many
SELECT model, prompt_version,
       COUNT(*) AS analyses,
       CAST(SUM(valid) AS INTEGER) AS valid_count,
       CAST(COALESCE(AVG(latency_ms), 0) AS REAL) AS avg_latency_ms,
       CAST(COALESCE(AVG(CASE WHEN valid = 1 THEN confidence END), 0) AS REAL) AS avg_confidence,
       CAST(SUM(CASE WHEN action = 'BUY' THEN 1 ELSE 0 END) AS INTEGER) AS buys,
       CAST(SUM(CASE WHEN action = 'SELL' THEN 1 ELSE 0 END) AS INTEGER) AS sells,
       CAST(SUM(CASE WHEN action = 'HOLD' THEN 1 ELSE 0 END) AS INTEGER) AS holds,
       CAST(SUM(CASE WHEN action = 'NO_ACTION' THEN 1 ELSE 0 END) AS INTEGER) AS no_actions
FROM ai_analyses
GROUP BY model, prompt_version
ORDER BY analyses DESC;

-- name: AnalysesSince :many
SELECT * FROM ai_analyses
WHERE created_at >= CAST(sqlc.arg(since) AS TEXT)
ORDER BY created_at, id
LIMIT sqlc.arg(max_rows);
