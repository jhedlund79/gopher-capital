package storage

import (
	"context"
	"time"
)

// BarCoverage is the stored bar range of one symbol.
type BarCoverage struct {
	Symbol string
	First  time.Time
	Last   time.Time
	Bars   int
}

// BarCoverage returns, per symbol, the range of stored bars for a timeframe
// across the given feeds.
func (db *DB) BarCoverage(ctx context.Context, timeframe string, feeds []string) ([]BarCoverage, error) {
	if len(feeds) == 0 {
		return nil, nil
	}
	q := `SELECT symbol, min(bar_start), max(bar_start), count(*) FROM market_bars WHERE timeframe = ? AND feed IN (?` +
		repeatArg(len(feeds)-1) + `) GROUP BY symbol ORDER BY symbol`
	args := []any{timeframe}
	for _, f := range feeds {
		args = append(args, f)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BarCoverage
	for rows.Next() {
		var c BarCoverage
		var first, last string
		if err := rows.Scan(&c.Symbol, &first, &last, &c.Bars); err != nil {
			return nil, err
		}
		c.First, _ = parseTS(first)
		c.Last, _ = parseTS(last)
		out = append(out, c)
	}
	return out, rows.Err()
}

func repeatArg(n int) string {
	s := ""
	for range n {
		s += ",?"
	}
	return s
}

// SimulatedDates returns the exchange dates the simulation ran for an
// account (one daily risk row per session it saw), ascending.
func (db *DB) SimulatedDates(ctx context.Context, accountID string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT date FROM daily_risk_state WHERE account_id = ? ORDER BY date`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
