package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage/sqlcdb"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// StrategyStore persists strategies, parameters and signals.
type StrategyStore struct {
	db *DB
	q  *sqlcdb.Queries
}

// Strategies returns the strategy store.
func (db *DB) Strategies() *StrategyStore { return &StrategyStore{db: db, q: sqlcdb.New(db.DB)} }

// StrategyInfo is a stored strategy definition.
type StrategyInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     int    `json:"version"`
	Enabled     bool   `json:"enabled"`
}

// EnsureStrategy registers a strategy and inserts default parameters that are
// not stored yet (existing values are kept).
func (s *StrategyStore) EnsureStrategy(ctx context.Context, st strategy.Strategy, defaults map[string]json.RawMessage) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	if err := q.UpsertStrategy(ctx, sqlcdb.UpsertStrategyParams{
		ID: st.ID(), Name: st.Name(), Description: st.Description(), Version: int64(st.Version()), Enabled: 1,
	}); err != nil {
		return err
	}
	for k, v := range defaults {
		if err := q.InsertStrategyParameterIfMissing(ctx, sqlcdb.InsertStrategyParameterIfMissingParams{StrategyID: st.ID(), Key: k, Value: string(v)}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// List returns all strategies.
func (s *StrategyStore) List(ctx context.Context) ([]StrategyInfo, error) {
	rows, err := s.q.ListStrategies(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]StrategyInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, StrategyInfo{ID: r.ID, Name: r.Name, Description: r.Description, Version: int(r.Version), Enabled: r.Enabled == 1})
	}
	return out, nil
}

// Params returns stored parameters for a strategy.
func (s *StrategyStore) Params(ctx context.Context, id string) (map[string]json.RawMessage, error) {
	rows, err := s.q.ListStrategyParameters(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(rows))
	for _, r := range rows {
		out[r.Key] = json.RawMessage(r.Value)
	}
	return out, nil
}

// SetParams stores parameter values atomically.
func (s *StrategyStore) SetParams(ctx context.Context, id string, values map[string]json.RawMessage) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.q.WithTx(tx)
	for k, v := range values {
		if err := q.SetStrategyParameter(ctx, sqlcdb.SetStrategyParameterParams{StrategyID: id, Key: k, Value: string(v)}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nullF(v float64) sql.NullFloat64 { return sql.NullFloat64{Float64: v, Valid: v != 0} }

// SaveSignal inserts a signal; it returns false if the same UID already exists.
func (s *StrategyStore) SaveSignal(ctx context.Context, sig strategy.Signal) (bool, error) {
	n, err := s.q.InsertSignal(ctx, sqlcdb.InsertSignalParams{
		SignalUid: sig.UID, StrategyID: sig.StrategyID, StrategyVersion: int64(sig.StrategyVersion), ParamsHash: sig.ParamsHash,
		Symbol: sig.Symbol, Timeframe: string(sig.Timeframe), BarStart: fmtSec(sig.BarStart), GeneratedAt: fmtNanos(sig.GeneratedAt),
		Action: string(sig.Action), Score: sig.Score, Price: sig.Price, StopPrice: nullF(sig.Stop), TargetPrice: nullF(sig.Target),
		Indicators: sig.MarshalIndicators(), Reasons: sig.MarshalReasons(), Feed: string(sig.Feed),
	})
	if err != nil {
		return false, fmt.Errorf("save signal: %w", err)
	}
	return n == 1, nil
}

// ListSignals returns newest signals first. Empty symbol means all; zero
// since means no lower bound.
func (s *StrategyStore) ListSignals(ctx context.Context, symbol string, since time.Time, limit int) ([]strategy.Signal, error) {
	sinceS := ""
	if !since.IsZero() {
		sinceS = fmtNanos(since)
	}
	rows, err := s.q.ListSignals(ctx, sqlcdb.ListSignalsParams{Symbol: symbol, Since: sinceS, MaxRows: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]strategy.Signal, 0, len(rows))
	for _, r := range rows {
		sig, err := signalFromRow(r)
		if err != nil {
			return nil, err
		}
		out = append(out, sig)
	}
	return out, nil
}

// SignalByUID loads one signal.
func (s *StrategyStore) SignalByUID(ctx context.Context, uid string) (strategy.Signal, error) {
	r, err := s.q.GetSignalByUID(ctx, uid)
	if err != nil {
		return strategy.Signal{}, err
	}
	return signalFromRow(r)
}

// UpdateSignalStatus changes a signal's lifecycle status.
func (s *StrategyStore) UpdateSignalStatus(ctx context.Context, id int64, status, reason string) error {
	return s.q.UpdateSignalStatus(ctx, sqlcdb.UpdateSignalStatusParams{Status: status, StatusReason: reason, ID: id})
}

func signalFromRow(r sqlcdb.Signal) (strategy.Signal, error) {
	bar, err1 := parseTS(r.BarStart)
	gen, err2 := parseTS(r.GeneratedAt)
	if err1 != nil || err2 != nil {
		return strategy.Signal{}, fmt.Errorf("bad signal timestamps: %v %v", err1, err2)
	}
	sig := strategy.Signal{
		ID: r.ID, UID: r.SignalUid, StrategyID: r.StrategyID, StrategyVersion: int(r.StrategyVersion), ParamsHash: r.ParamsHash,
		Symbol: r.Symbol, Timeframe: market.Timeframe(r.Timeframe), BarStart: bar, GeneratedAt: gen,
		Action: strategy.Action(r.Action), Score: r.Score, Price: r.Price, Stop: r.StopPrice.Float64, Target: r.TargetPrice.Float64,
		Feed: market.Feed(r.Feed), Status: r.Status, StatusReason: r.StatusReason,
	}
	_ = json.Unmarshal([]byte(r.Indicators), &sig.Indicators)
	_ = json.Unmarshal([]byte(r.Reasons), &sig.Reasons)
	return sig, nil
}

// UpdateSignalStatusByUID changes a signal's lifecycle status by UID.
func (s *StrategyStore) UpdateSignalStatusByUID(ctx context.Context, uid, status, reason string) error {
	return s.q.UpdateSignalStatusByUID(ctx, sqlcdb.UpdateSignalStatusByUIDParams{Status: status, StatusReason: reason, SignalUid: uid})
}

// Enabled returns the stored enabled flag of every registered strategy.
func (s *StrategyStore) Enabled(ctx context.Context) (map[string]bool, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list))
	for _, st := range list {
		out[st.ID] = st.Enabled
	}
	return out, nil
}

// SetEnabled turns a registered strategy on or off.
func (s *StrategyStore) SetEnabled(ctx context.Context, id string, on bool) error {
	var v int64
	if on {
		v = 1
	}
	return s.q.SetStrategyEnabled(ctx, sqlcdb.SetStrategyEnabledParams{Enabled: v, ID: id})
}
