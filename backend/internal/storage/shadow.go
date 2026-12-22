package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/leaderboard"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// ShadowStore keeps shadow-model verdicts (ai_shadow_verdicts) and reads
// what the AI model leaderboard scores them against. It implements
// ai.Store so a second Analyzer can record into it with AnalyzeWith; it is
// separate from AIStore so shadow verdicts never reach the decision path.
// Hand-written SQL (not sqlc) keeps it independent of generated code.
type ShadowStore struct{ db *sql.DB }

var _ ai.Store = (*ShadowStore)(nil)

// Shadow returns the shadow verdict store.
func (db *DB) Shadow() *ShadowStore { return &ShadowStore{db: db.DB} }

// SaveAnalysis implements ai.Store. Shadow verdicts always belong to a signal.
func (s *ShadowStore) SaveAnalysis(ctx context.Context, a ai.Analysis, _, _ string) (int64, error) {
	if a.SignalUID == "" {
		return 0, errors.New("shadow verdict needs a signal")
	}
	var action, reasoning, holding sql.NullString
	var conf sql.NullFloat64
	flags := "[]"
	if r := a.Recommendation; r != nil {
		action, reasoning, holding = nullS(r.Action), nullS(r.Reasoning), nullS(r.SuggestedHoldingPeriod)
		conf = sql.NullFloat64{Float64: r.Confidence, Valid: true}
		if b, err := json.Marshal(r.RiskFlags); err == nil && r.RiskFlags != nil {
			flags = string(b)
		}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO ai_shadow_verdicts (signal_uid, symbol, provider, model, prompt_version,
		response_raw, valid, error, action, confidence, reasoning, risk_flags, holding_period, latency_ms, prompt_tokens,
		completion_tokens, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.SignalUID, a.Symbol, a.Provider, a.Model, a.PromptVersion, a.ResponseRaw, b2i(a.Valid), a.Error, action, conf,
		reasoning, flags, holding, a.LatencyMs, a.PromptTokens, a.CompletionTokens, fmtNanos(a.CreatedAt))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

const shadowCols = `id, signal_uid, symbol, provider, model, prompt_version, response_raw, valid, error, action, confidence,
	reasoning, risk_flags, holding_period, latency_ms, prompt_tokens, completion_tokens, created_at`

func scanShadow(rows *sql.Rows) ([]ai.Analysis, error) {
	defer rows.Close()
	out := []ai.Analysis{}
	for rows.Next() {
		var a ai.Analysis
		var valid int64
		var action, reasoning, holding sql.NullString
		var conf sql.NullFloat64
		var flags, created string
		if err := rows.Scan(&a.ID, &a.SignalUID, &a.Symbol, &a.Provider, &a.Model, &a.PromptVersion, &a.ResponseRaw, &valid,
			&a.Error, &action, &conf, &reasoning, &flags, &holding, &a.LatencyMs, &a.PromptTokens, &a.CompletionTokens, &created); err != nil {
			return nil, err
		}
		a.Valid, a.CreatedAt = valid == 1, mustTS(created)
		if a.Valid {
			rec := ai.Recommendation{Symbol: a.Symbol, Action: action.String, Confidence: conf.Float64, Reasoning: reasoning.String,
				SuggestedHoldingPeriod: holding.String}
			_ = json.Unmarshal([]byte(flags), &rec.RiskFlags)
			a.Recommendation = &rec
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAnalyses implements ai.Store: newest shadow verdicts first.
func (s *ShadowStore) ListAnalyses(ctx context.Context, symbol string, limit int) ([]ai.Analysis, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+shadowCols+` FROM ai_shadow_verdicts
		WHERE (? = '' OR symbol = ?) ORDER BY created_at DESC, id DESC LIMIT ?`, symbol, symbol, limit)
	if err != nil {
		return nil, err
	}
	return scanShadow(rows)
}

// AnalysisForSignal implements ai.Store (latest shadow verdict of any model).
func (s *ShadowStore) AnalysisForSignal(ctx context.Context, uid string) (ai.Analysis, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+shadowCols+` FROM ai_shadow_verdicts WHERE signal_uid = ?
		ORDER BY created_at DESC, id DESC LIMIT 1`, uid)
	if err != nil {
		return ai.Analysis{}, false, err
	}
	list, err := scanShadow(rows)
	if err != nil || len(list) == 0 {
		return ai.Analysis{}, false, err
	}
	return list[0], true, nil
}

// ModelStats implements ai.Store for shadow verdicts.
func (s *ShadowStore) ModelStats(ctx context.Context) ([]ai.ModelStats, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT model, prompt_version, count(*), sum(valid), coalesce(avg(latency_ms), 0),
		coalesce(avg(confidence), 0), sum(action = 'BUY'), sum(action = 'SELL'), sum(action = 'HOLD'), sum(action = 'NO_ACTION')
		FROM ai_shadow_verdicts GROUP BY model, prompt_version ORDER BY model, prompt_version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ai.ModelStats{}
	for rows.Next() {
		var m ai.ModelStats
		var valid int64
		var b, se, h, n sql.NullInt64
		if err := rows.Scan(&m.Model, &m.PromptVersion, &m.Analyses, &valid, &m.AvgLatencyMs, &m.AvgConfidence, &b, &se, &h, &n); err != nil {
			return nil, err
		}
		m.Buys, m.Sells, m.Holds, m.NoActions = b.Int64, se.Int64, h.Int64, n.Int64
		if m.Analyses > 0 {
			m.ValidRate = float64(valid) / float64(m.Analyses)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// LeaderboardVerdicts returns primary (ai_analyses linked to a signal) and
// shadow verdicts created at or after since, oldest first.
func (s *ShadowStore) LeaderboardVerdicts(ctx context.Context, since time.Time, limit int) ([]leaderboard.Verdict, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (
		SELECT 0 AS shadow, signal_uid, symbol, model, valid, error, coalesce(action, ''), coalesce(confidence, 0), latency_ms, created_at
		  FROM ai_analyses WHERE signal_uid IS NOT NULL AND signal_uid != '' AND created_at >= ?1
		UNION ALL
		SELECT 1, signal_uid, symbol, model, valid, error, coalesce(action, ''), coalesce(confidence, 0), latency_ms, created_at
		  FROM ai_shadow_verdicts WHERE created_at >= ?1
		) ORDER BY created_at LIMIT ?2`, fmtNanos(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []leaderboard.Verdict{}
	for rows.Next() {
		var v leaderboard.Verdict
		var shadow, valid int64
		var created string
		if err := rows.Scan(&shadow, &v.SignalUID, &v.Symbol, &v.Model, &valid, &v.Error, &v.Action, &v.Confidence, &v.LatencyMs, &created); err != nil {
			return nil, err
		}
		v.Shadow, v.Valid, v.CreatedAt = shadow == 1, valid == 1, mustTS(created)
		out = append(out, v)
	}
	return out, rows.Err()
}

// LeaderboardSignals returns the stop/target data of the given signals.
func (s *ShadowStore) LeaderboardSignals(ctx context.Context, uids []string) (map[string]leaderboard.SignalInfo, error) {
	out := map[string]leaderboard.SignalInfo{}
	for _, uid := range uids {
		var si leaderboard.SignalInfo
		var tf, start string
		var stop, target sql.NullFloat64
		var taken int64
		err := s.db.QueryRowContext(ctx, `SELECT signal_uid, symbol, timeframe, bar_start, price, stop_price, target_price,
			EXISTS (SELECT 1 FROM orders o WHERE o.signal_uid = signals.signal_uid AND o.intent = 'entry' AND o.filled_qty > 0)
			FROM signals WHERE signal_uid = ?`, uid).Scan(&si.UID, &si.Symbol, &tf, &start, &si.Price, &stop, &target, &taken)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		si.Timeframe, si.BarStart, si.Stop, si.Target = market.Timeframe(tf), mustTS(start), stop.Float64, target.Float64
		si.Taken = taken == 1
		out[uid] = si
	}
	return out, nil
}

// LeaderboardTrades returns the realized outcome per signal of the trades
// closed since then whose entry order came from a signal (partial exits of
// one entry are summed).
func (s *ShadowStore) LeaderboardTrades(ctx context.Context, since time.Time) (map[string]leaderboard.Outcome, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT o.signal_uid, t.net_pnl_cents, t.entry_price, t.qty
		FROM trades t JOIN orders o ON o.id = t.entry_order_id
		WHERE o.signal_uid != '' AND t.closed_at >= ? ORDER BY t.closed_at`, fmtNanos(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type sum struct{ net, cost int64 }
	sums := map[string]sum{}
	for rows.Next() {
		var uid string
		var net, qty int64
		var entry float64
		if err := rows.Scan(&uid, &net, &entry, &qty); err != nil {
			return nil, err
		}
		cur := sums[uid]
		cur.net += net
		cur.cost += int64(math.Round(entry * float64(qty) / float64(money.ShareUnit) * 100))
		sums[uid] = cur
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]leaderboard.Outcome, len(sums))
	for uid, v := range sums {
		out[uid] = leaderboard.TradeOutcome(v.net, v.cost)
	}
	return out, nil
}
