package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage/sqlcdb"
)

// Fixed-width UTC timestamp formats so TEXT columns sort chronologically.
const (
	tsSeconds = "2006-01-02T15:04:05Z"
	tsNanos   = "2006-01-02T15:04:05.000000000Z"
)

func fmtSec(t time.Time) string   { return t.UTC().Format(tsSeconds) }
func fmtNanos(t time.Time) string { return t.UTC().Format(tsNanos) }

func parseTS(s string) (time.Time, error) { return time.Parse(time.RFC3339Nano, s) }

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// MarketStore implements market.Store on SQLite.
type MarketStore struct {
	db *DB
	q  *sqlcdb.Queries
}

var _ market.Store = (*MarketStore)(nil)

// Market returns the market-data store.
func (db *DB) Market() *MarketStore { return &MarketStore{db: db, q: sqlcdb.New(db.DB)} }

func (m *MarketStore) inTx(ctx context.Context, fn func(q *sqlcdb.Queries) error) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(m.q.WithTx(tx)); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (m *MarketStore) UpsertAsset(ctx context.Context, a market.Asset) error {
	return m.q.UpsertSymbol(ctx, sqlcdb.UpsertSymbolParams{
		Symbol: a.Symbol, Name: a.Name, Exchange: a.Exchange, AssetClass: a.Class,
		Status: a.Status, Tradable: b2i(a.Tradable), ProviderID: a.ProviderID,
	})
}

func (m *MarketStore) EnsureSymbol(ctx context.Context, symbol string) error {
	return m.q.EnsureSymbol(ctx, symbol)
}

func (m *MarketStore) SaveBars(ctx context.Context, bars []market.Bar, fetchedAt time.Time) error {
	if len(bars) == 0 {
		return nil
	}
	return m.inTx(ctx, func(q *sqlcdb.Queries) error {
		for _, b := range bars {
			if err := q.UpsertBar(ctx, sqlcdb.UpsertBarParams{
				Symbol: b.Symbol, Timeframe: string(b.Timeframe), BarStart: fmtSec(b.Start),
				Open: b.Open, High: b.High, Low: b.Low, Close: b.Close,
				Volume: b.Volume, TradeCount: b.TradeCount, Vwap: b.VWAP,
				Feed: string(b.Feed), Source: "alpaca", FetchedAt: fmtNanos(fetchedAt),
			}); err != nil {
				return fmt.Errorf("save bar %s %s: %w", b.Symbol, b.Start, err)
			}
		}
		return nil
	})
}

func (m *MarketStore) Bars(ctx context.Context, symbol string, tf market.Timeframe, feed market.Feed, from, to time.Time) ([]market.Bar, error) {
	rows, err := m.q.ListBars(ctx, sqlcdb.ListBarsParams{
		Symbol: symbol, Timeframe: string(tf), Feed: string(feed), FromStart: fmtSec(from), ToStart: fmtSec(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]market.Bar, 0, len(rows))
	for _, r := range rows {
		start, err := parseTS(r.BarStart)
		if err != nil {
			return nil, err
		}
		out = append(out, market.Bar{
			Symbol: r.Symbol, Timeframe: market.Timeframe(r.Timeframe), Start: start,
			Open: r.Open, High: r.High, Low: r.Low, Close: r.Close,
			Volume: r.Volume, TradeCount: r.TradeCount, VWAP: r.Vwap, Feed: market.Feed(r.Feed),
		})
	}
	return out, nil
}

func (m *MarketStore) LatestBarStart(ctx context.Context, symbol string, tf market.Timeframe, feed market.Feed) (time.Time, bool, error) {
	s, err := m.q.LatestBarStart(ctx, sqlcdb.LatestBarStartParams{Symbol: symbol, Timeframe: string(tf), Feed: string(feed)})
	if err != nil || s == "" {
		return time.Time{}, false, err
	}
	t, err := parseTS(s)
	return t, err == nil, err
}

func (m *MarketStore) SaveQuote(ctx context.Context, q market.Quote, fetchedAt time.Time) error {
	conds := q.Conditions
	if conds == nil {
		conds = []string{}
	}
	cj, _ := json.Marshal(conds)
	return m.q.InsertQuote(ctx, sqlcdb.InsertQuoteParams{
		Symbol: q.Symbol, QuotedAt: fmtNanos(q.Time),
		BidPrice: q.BidPrice, BidSize: q.BidSize, BidExchange: q.BidExchange,
		AskPrice: q.AskPrice, AskSize: q.AskSize, AskExchange: q.AskExchange,
		Conditions: string(cj), Tape: q.Tape, Feed: string(q.Feed), Source: "alpaca", FetchedAt: fmtNanos(fetchedAt),
	})
}

func (m *MarketStore) LatestQuote(ctx context.Context, symbol string, feed market.Feed) (market.Quote, bool, error) {
	r, err := m.q.LatestQuote(ctx, sqlcdb.LatestQuoteParams{Symbol: symbol, Feed: string(feed)})
	if errors.Is(err, sql.ErrNoRows) {
		return market.Quote{}, false, nil
	}
	if err != nil {
		return market.Quote{}, false, err
	}
	t, err := parseTS(r.QuotedAt)
	if err != nil {
		return market.Quote{}, false, err
	}
	var conds []string
	_ = json.Unmarshal([]byte(r.Conditions), &conds)
	return market.Quote{
		Symbol: r.Symbol, Time: t, BidPrice: r.BidPrice, BidSize: r.BidSize, BidExchange: r.BidExchange,
		AskPrice: r.AskPrice, AskSize: r.AskSize, AskExchange: r.AskExchange,
		Conditions: conds, Tape: r.Tape, Feed: market.Feed(r.Feed),
	}, true, nil
}

const calendarMarket = "XNYS"

// ReplaceSessions atomically replaces sessions in [fromDate, toDate] and
// records that range as fetched.
func (m *MarketStore) ReplaceSessions(ctx context.Context, fromDate, toDate string, sessions []market.Session, fetchedAt time.Time) error {
	return m.inTx(ctx, func(q *sqlcdb.Queries) error {
		if err := q.DeleteSessionsBetween(ctx, sqlcdb.DeleteSessionsBetweenParams{FromDate: fromDate, ToDate: toDate}); err != nil {
			return err
		}
		for _, s := range sessions {
			if err := q.UpsertSession(ctx, sqlcdb.UpsertSessionParams{
				SessionDate: s.Date, Market: calendarMarket, OpenAt: fmtSec(s.Open), CloseAt: fmtSec(s.Close),
				EarlyClose: b2i(s.EarlyClose), Source: "alpaca", FetchedAt: fmtNanos(fetchedAt),
			}); err != nil {
				return err
			}
		}
		return q.InsertCalendarCoverage(ctx, sqlcdb.InsertCalendarCoverageParams{
			Market: calendarMarket, StartDate: fromDate, EndDate: toDate, FetchedAt: fmtNanos(fetchedAt),
		})
	})
}

// LoadCalendar returns stored sessions in [fromDate, toDate]. Its covered
// range is the contiguous fetched range that contains fromDate (clipped to
// the request), or the one containing toDate's predecessor dates if fromDate
// itself was never fetched.
func (m *MarketStore) LoadCalendar(ctx context.Context, fromDate, toDate string) (*market.Calendar, error) {
	rows, err := m.q.ListSessions(ctx, sqlcdb.ListSessionsParams{FromDate: fromDate, ToDate: toDate})
	if err != nil {
		return nil, err
	}
	sessions := make([]market.Session, 0, len(rows))
	for _, r := range rows {
		open, err1 := parseTS(r.OpenAt)
		cl, err2 := parseTS(r.CloseAt)
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		sessions = append(sessions, market.Session{Date: r.SessionDate, Open: open, Close: cl, EarlyClose: r.EarlyClose == 1})
	}
	cov, err := m.q.ListCalendarCoverage(ctx, calendarMarket)
	if err != nil {
		return nil, err
	}
	ranges := make([][2]string, 0, len(cov))
	for _, c := range cov {
		ranges = append(ranges, [2]string{c.StartDate, c.EndDate})
	}
	cf, ct := coveredSpan(mergeDateRanges(ranges), fromDate, toDate)
	return market.NewCalendar(sessions, cf, ct), nil
}

func nextDate(d string) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return d
	}
	return t.AddDate(0, 0, 1).Format(time.DateOnly)
}

// mergeDateRanges merges overlapping or adjacent [start, end] date ranges.
// Input must be sorted by start.
func mergeDateRanges(in [][2]string) [][2]string {
	var out [][2]string
	for _, r := range in {
		if n := len(out); n > 0 && r[0] <= nextDate(out[n-1][1]) {
			if r[1] > out[n-1][1] {
				out[n-1][1] = r[1]
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// coveredSpan returns the largest merged range overlapping [from, to],
// clipped to it. Empty strings mean nothing is covered.
func coveredSpan(merged [][2]string, from, to string) (string, string) {
	best := [2]string{}
	bestLen := -1
	for _, r := range merged {
		lo, hi := max(r[0], from), min(r[1], to)
		if lo > hi {
			continue
		}
		if l := daysBetween(lo, hi); l > bestLen {
			best, bestLen = [2]string{lo, hi}, l
		}
	}
	return best[0], best[1]
}

func daysBetween(a, b string) int {
	ta, _ := time.Parse(time.DateOnly, a)
	tb, _ := time.Parse(time.DateOnly, b)
	return int(tb.Sub(ta).Hours() / 24)
}
