package storage

import (
	"context"
	"fmt"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// attachStrategies fills Trade.Strategy from each trade's entry order
// signal UID (strategy ID is the UID's first field). Trades without a
// signal keep an empty strategy.
func (s *SimStore) attachStrategies(ctx context.Context, accountID string, trades []broker.Trade) ([]broker.Trade, error) {
	if len(trades) == 0 {
		return trades, nil
	}
	rows, err := s.q.ListTradeEntrySignals(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("trade strategies: %w", err)
	}
	byID := make(map[int64]string, len(rows))
	for _, r := range rows {
		byID[r.ID] = strategy.IDFromSignalUID(r.SignalUid)
	}
	for i := range trades {
		trades[i].Strategy = byID[trades[i].ID]
	}
	return trades, nil
}
