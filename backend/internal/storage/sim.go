package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage/sqlcdb"
)

// SimStore implements simulation.Store (and sim.Store).
type SimStore struct {
	db *DB
	q  *sqlcdb.Queries
}

var (
	_ simulation.Store = (*SimStore)(nil)
	_ sim.Tx           = simTx{}
)

// Simulation returns the simulation store.
func (db *DB) Simulation() *SimStore { return &SimStore{db: db, q: sqlcdb.New(db.DB)} }

// InTx implements sim.Store.
func (s *SimStore) InTx(ctx context.Context, fn func(sim.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(simTx{s.q.WithTx(tx)}); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func ts(t time.Time) string { return fmtNanos(t) }

func mustTS(s string) time.Time { t, _ := parseTS(s); return t }

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return broker.ErrNotFound
	}
	return err
}

// --- transactional book (sim.Tx) ---

type simTx struct{ q *sqlcdb.Queries }

func accountFromRow(r sqlcdb.Account) broker.Account {
	return broker.Account{ID: r.ID, SessionID: r.SessionID, StartingCash: money.Cents(r.StartingCashCents),
		Cash: money.Cents(r.CashCents), Realized: money.Cents(r.RealizedPnlCents), Fees: money.Cents(r.FeesCents),
		CreatedAt: mustTS(r.CreatedAt), UpdatedAt: mustTS(r.UpdatedAt)}
}

func orderFromRow(r sqlcdb.Order) broker.Order {
	return broker.Order{
		ID: r.ID, ClientOrderID: r.ClientOrderID, AccountID: r.AccountID, Symbol: r.Symbol, Side: broker.Side(r.Side),
		Type: broker.OrderType(r.Type), Qty: money.Shares(r.Qty), FilledQty: money.Shares(r.FilledQty), LimitPrice: money.Cents(r.LimitPriceCents),
		AvgFillPrice: money.Cents(r.AvgFillPriceCents), FilledValue: money.Cents(r.FilledValueCents),
		Fees: money.Cents(r.FeesCents), Status: broker.OrderStatus(r.Status), RejectReason: r.RejectReason,
		Intent: broker.Intent(r.Intent), Reason: r.Reason, SignalUID: r.SignalUid, Stop: money.Cents(r.StopCents),
		Target: money.Cents(r.TargetCents), WorstPrice: money.Cents(r.WorstPriceCents),
		CreatedAt: mustTS(r.CreatedAt), UpdatedAt: mustTS(r.UpdatedAt),
	}
}

func positionFromRow(r sqlcdb.Position) broker.Position {
	return broker.Position{
		AccountID: r.AccountID, Symbol: r.Symbol, Qty: money.Shares(r.Qty), CostBasis: money.Cents(r.CostBasisCents),
		Stop: money.Cents(r.StopCents), Target: money.Cents(r.TargetCents), EntryOrderID: r.EntryOrderID,
		OpenedAt: mustTS(r.OpenedAt), UpdatedAt: mustTS(r.UpdatedAt), EntryQty: money.Shares(r.EntryQty),
		EntryValue: money.Cents(r.EntryValueCents), ExitQty: money.Shares(r.ExitQty), ExitValue: money.Cents(r.ExitValueCents),
		Fees: money.Cents(r.FeesCents), Realized: money.Cents(r.RealizedCents),
	}
}

func (t simTx) Account(ctx context.Context, id string) (broker.Account, error) {
	r, err := t.q.GetAccount(ctx, id)
	if err != nil {
		return broker.Account{}, notFound(err)
	}
	return accountFromRow(r), nil
}

func (t simTx) UpdateAccount(ctx context.Context, a broker.Account) error {
	return t.q.UpdateAccount(ctx, sqlcdb.UpdateAccountParams{CashCents: int64(a.Cash), RealizedPnlCents: int64(a.Realized),
		FeesCents: int64(a.Fees), UpdatedAt: ts(a.UpdatedAt), ID: a.ID})
}

func (t simTx) Order(ctx context.Context, id string) (broker.Order, error) {
	r, err := t.q.GetOrder(ctx, id)
	if err != nil {
		return broker.Order{}, notFound(err)
	}
	return orderFromRow(r), nil
}

func (t simTx) OrderByClientID(ctx context.Context, accountID, clientID string) (broker.Order, bool, error) {
	r, err := t.q.OrderByClientID(ctx, sqlcdb.OrderByClientIDParams{AccountID: accountID, ClientOrderID: clientID})
	if errors.Is(err, sql.ErrNoRows) {
		return broker.Order{}, false, nil
	}
	if err != nil {
		return broker.Order{}, false, err
	}
	return orderFromRow(r), true, nil
}

func (t simTx) InsertOrder(ctx context.Context, o broker.Order) error {
	return t.q.InsertOrder(ctx, sqlcdb.InsertOrderParams{
		ID: o.ID, ClientOrderID: o.ClientOrderID, AccountID: o.AccountID, Symbol: o.Symbol, Side: string(o.Side),
		Type: string(o.Type), Qty: int64(o.Qty), FilledQty: int64(o.FilledQty), LimitPriceCents: int64(o.LimitPrice),
		AvgFillPriceCents: int64(o.AvgFillPrice), FilledValueCents: int64(o.FilledValue), FeesCents: int64(o.Fees),
		Status: string(o.Status), RejectReason: o.RejectReason, Intent: string(o.Intent), Reason: o.Reason,
		SignalUid: o.SignalUID, StopCents: int64(o.Stop), TargetCents: int64(o.Target),
		WorstPriceCents: int64(o.WorstPrice), CreatedAt: ts(o.CreatedAt), UpdatedAt: ts(o.UpdatedAt),
	})
}

func (t simTx) UpdateOrder(ctx context.Context, o broker.Order) error {
	return t.q.UpdateOrder(ctx, sqlcdb.UpdateOrderParams{
		FilledQty: int64(o.FilledQty), AvgFillPriceCents: int64(o.AvgFillPrice), FilledValueCents: int64(o.FilledValue),
		FeesCents: int64(o.Fees), Status: string(o.Status), RejectReason: o.RejectReason, UpdatedAt: ts(o.UpdatedAt),
		ID: o.ID,
	})
}

func (t simTx) Orders(ctx context.Context, accountID string, f broker.OrderFilter) ([]broker.Order, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 1000
	}
	open := int64(0)
	if f.OpenOnly {
		open = 1
	}
	rows, err := t.q.ListOrders(ctx, sqlcdb.ListOrdersParams{AccountID: accountID, Symbol: f.Symbol, OpenOnly: open,
		Since: sinceTS(f.Since), MaxRows: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]broker.Order, 0, len(rows))
	for _, r := range rows {
		out = append(out, orderFromRow(r))
	}
	return out, nil
}

func sinceTS(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

func (t simTx) Position(ctx context.Context, accountID, symbol string) (broker.Position, bool, error) {
	r, err := t.q.GetPosition(ctx, sqlcdb.GetPositionParams{AccountID: accountID, Symbol: symbol})
	if errors.Is(err, sql.ErrNoRows) {
		return broker.Position{}, false, nil
	}
	if err != nil {
		return broker.Position{}, false, err
	}
	return positionFromRow(r), true, nil
}

func (t simTx) Positions(ctx context.Context, accountID string) ([]broker.Position, error) {
	rows, err := t.q.ListPositions(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := make([]broker.Position, 0, len(rows))
	for _, r := range rows {
		out = append(out, positionFromRow(r))
	}
	return out, nil
}

func (t simTx) SavePosition(ctx context.Context, p broker.Position) error {
	return t.q.UpsertPosition(ctx, sqlcdb.UpsertPositionParams{
		AccountID: p.AccountID, Symbol: p.Symbol, Qty: int64(p.Qty), CostBasisCents: int64(p.CostBasis),
		StopCents: int64(p.Stop), TargetCents: int64(p.Target), EntryOrderID: p.EntryOrderID, EntryQty: int64(p.EntryQty),
		EntryValueCents: int64(p.EntryValue), ExitQty: int64(p.ExitQty), ExitValueCents: int64(p.ExitValue),
		FeesCents: int64(p.Fees), RealizedCents: int64(p.Realized), OpenedAt: ts(p.OpenedAt), UpdatedAt: ts(p.UpdatedAt),
	})
}

func (t simTx) DeletePosition(ctx context.Context, accountID, symbol string) error {
	return t.q.DeletePosition(ctx, sqlcdb.DeletePositionParams{AccountID: accountID, Symbol: symbol})
}

func (t simTx) InsertFill(ctx context.Context, f broker.Fill) (int64, error) {
	return t.q.InsertFill(ctx, sqlcdb.InsertFillParams{
		OrderID: f.OrderID, AccountID: f.AccountID, Symbol: f.Symbol, Side: string(f.Side), Qty: int64(f.Qty),
		PriceCents: int64(f.Price), FeeCents: int64(f.Fee), SlippageCents: int64(f.Slippage), Bid: f.Bid, Ask: f.Ask,
		PriceSource: f.PriceSource, FilledAt: ts(f.FilledAt),
	})
}

func (t simTx) InsertTrade(ctx context.Context, tr broker.Trade) (int64, error) {
	return t.q.InsertTrade(ctx, sqlcdb.InsertTradeParams{
		AccountID: tr.AccountID, Symbol: tr.Symbol, Qty: int64(tr.Qty), EntryOrderID: tr.EntryOrderID,
		ExitOrderID: tr.ExitOrderID, EntryPrice: tr.EntryPrice, ExitPrice: tr.ExitPrice,
		GrossPnlCents: int64(tr.GrossPnL), FeesCents: int64(tr.Fees), NetPnlCents: int64(tr.NetPnL),
		ExitReason: tr.ExitReason, OpenedAt: ts(tr.OpenedAt), ClosedAt: ts(tr.ClosedAt),
	})
}

// --- sessions, risk state, reporting ---

func sessionFromRow(r sqlcdb.SimulationSession) simulation.Session {
	s := simulation.Session{ID: r.ID, Name: r.Name, Status: simulation.SessionStatus(r.Status),
		StartingCapital: money.Cents(r.StartingCapitalCents), DurationDays: int(r.DurationDays), Feed: r.MarketDataFeed,
		StartedAt: mustTS(r.StartedAt.String), EndsAt: mustTS(r.EndsAt.String), Notes: r.Notes, CreatedAt: mustTS(r.CreatedAt),
		Continuous: simulation.IsContinuous(int(r.DurationDays))}
	if r.EndedAt.Valid && r.EndedAt.String != "" {
		t := mustTS(r.EndedAt.String)
		s.EndedAt = &t
	}
	return s
}

// CreateSession inserts a session and its account atomically.
func (s *SimStore) CreateSession(ctx context.Context, ss simulation.Session, a broker.Account) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	q := s.q.WithTx(tx)
	if _, err := q.ActiveSimSession(ctx); err == nil {
		return errors.New("a simulation session is already active")
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	now := ts(ss.CreatedAt)
	if err := q.InsertSimSession(ctx, sqlcdb.InsertSimSessionParams{
		ID: ss.ID, Name: ss.Name, Status: string(ss.Status), StartingCapitalCents: int64(ss.StartingCapital),
		DurationDays: int64(ss.DurationDays), MarketDataFeed: ss.Feed, StartedAt: nullS(ts(ss.StartedAt)),
		EndsAt: nullS(ts(ss.EndsAt)), Notes: ss.Notes, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		return err
	}
	if err := q.InsertAccount(ctx, sqlcdb.InsertAccountParams{ID: a.ID, SessionID: ss.ID, Broker: "simulator",
		StartingCashCents: int64(a.StartingCash), CashCents: int64(a.Cash), CreatedAt: now, UpdatedAt: now}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SimStore) oneSession(r sqlcdb.SimulationSession, err error) (simulation.Session, bool, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return simulation.Session{}, false, nil
	}
	if err != nil {
		return simulation.Session{}, false, err
	}
	return sessionFromRow(r), true, nil
}

// ActiveSession returns the running or paused session.
func (s *SimStore) ActiveSession(ctx context.Context) (simulation.Session, bool, error) {
	return s.oneSession(s.q.ActiveSimSession(ctx))
}

// LatestSession returns the newest session of any status.
func (s *SimStore) LatestSession(ctx context.Context) (simulation.Session, bool, error) {
	return s.oneSession(s.q.LatestSimSession(ctx))
}

// SetSessionStatus updates a session's status.
func (s *SimStore) SetSessionStatus(ctx context.Context, id string, st simulation.SessionStatus, endedAt time.Time, notes string, now time.Time) error {
	ended := ""
	if !endedAt.IsZero() {
		ended = ts(endedAt)
	}
	return s.q.UpdateSimSessionStatus(ctx, sqlcdb.UpdateSimSessionStatusParams{Status: string(st), EndedAt: ended,
		Notes: notes, UpdatedAt: ts(now), ID: id})
}

// AccountForSession returns the session's account.
func (s *SimStore) AccountForSession(ctx context.Context, sessionID string) (broker.Account, error) {
	r, err := s.q.AccountForSession(ctx, sessionID)
	if err != nil {
		return broker.Account{}, notFound(err)
	}
	return accountFromRow(r), nil
}

// CountEntriesSince counts the strategy's entry orders that are working or
// have filled. Purchases by hand (simulation.ManualPrefix) do not count.
func (s *SimStore) CountEntriesSince(ctx context.Context, accountID string, since time.Time) (int, error) {
	n, err := s.q.CountEntriesSince(ctx, sqlcdb.CountEntriesSinceParams{AccountID: accountID, Since: ts(since)})
	return int(n), err
}

func dailyFromRow(r sqlcdb.DailyRiskState) simulation.DailyState {
	d := simulation.DailyState{AccountID: r.AccountID, Date: r.Date, StartEquity: money.Cents(r.StartEquityCents),
		Halted: r.Halted == 1, HaltReason: r.HaltReason}
	if r.HaltedAt != "" {
		t := mustTS(r.HaltedAt)
		d.HaltedAt = &t
	}
	return d
}

// EnsureDailyState creates the day's row (first call wins) and returns it.
func (s *SimStore) EnsureDailyState(ctx context.Context, accountID, date string, startEquity money.Cents, now time.Time) (simulation.DailyState, error) {
	if err := s.q.InsertDailyState(ctx, sqlcdb.InsertDailyStateParams{AccountID: accountID, Date: date,
		StartEquityCents: int64(startEquity), CreatedAt: ts(now)}); err != nil {
		return simulation.DailyState{}, err
	}
	r, err := s.q.GetDailyState(ctx, sqlcdb.GetDailyStateParams{AccountID: accountID, Date: date})
	if err != nil {
		return simulation.DailyState{}, err
	}
	return dailyFromRow(r), nil
}

// HaltDay marks the day halted (idempotent).
func (s *SimStore) HaltDay(ctx context.Context, accountID, date, reason string, now time.Time) error {
	return s.q.HaltDay(ctx, sqlcdb.HaltDayParams{HaltReason: reason, HaltedAt: ts(now), AccountID: accountID, Date: date})
}

func snapshotFromRow(r sqlcdb.PortfolioSnapshot) simulation.Snapshot {
	return simulation.Snapshot{AccountID: r.AccountID, TakenAt: mustTS(r.TakenAt), Cash: money.Cents(r.CashCents),
		PositionsValue: money.Cents(r.PositionsValueCents), Equity: money.Cents(r.EquityCents),
		Realized: money.Cents(r.RealizedPnlCents), Unrealized: money.Cents(r.UnrealizedPnlCents),
		OpenPositions: int(r.OpenPositions)}
}

// SaveSnapshot stores a portfolio snapshot.
func (s *SimStore) SaveSnapshot(ctx context.Context, sn simulation.Snapshot) error {
	return s.q.InsertSnapshot(ctx, sqlcdb.InsertSnapshotParams{AccountID: sn.AccountID, TakenAt: ts(sn.TakenAt),
		CashCents: int64(sn.Cash), PositionsValueCents: int64(sn.PositionsValue), EquityCents: int64(sn.Equity),
		RealizedPnlCents: int64(sn.Realized), UnrealizedPnlCents: int64(sn.Unrealized), OpenPositions: int64(sn.OpenPositions)})
}

// LatestSnapshot returns the newest snapshot.
func (s *SimStore) LatestSnapshot(ctx context.Context, accountID string) (simulation.Snapshot, bool, error) {
	r, err := s.q.LatestSnapshot(ctx, accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return simulation.Snapshot{}, false, nil
	}
	if err != nil {
		return simulation.Snapshot{}, false, err
	}
	return snapshotFromRow(r), true, nil
}

// Snapshots lists snapshots oldest first.
func (s *SimStore) Snapshots(ctx context.Context, accountID string, since time.Time, limit int) ([]simulation.Snapshot, error) {
	rows, err := s.q.ListSnapshots(ctx, sqlcdb.ListSnapshotsParams{AccountID: accountID, Since: sinceTS(since), MaxRows: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]simulation.Snapshot, 0, len(rows))
	for _, r := range rows {
		out = append(out, snapshotFromRow(r))
	}
	return out, nil
}

// RecordRiskEvent stores a risk event.
func (s *SimStore) RecordRiskEvent(ctx context.Context, e simulation.RiskEvent) error {
	details := string(e.Details)
	if details == "" {
		details = "{}"
	}
	if !json.Valid([]byte(details)) {
		return fmt.Errorf("risk event details are not valid JSON")
	}
	return s.q.InsertRiskEvent(ctx, sqlcdb.InsertRiskEventParams{AccountID: e.AccountID, SessionID: e.SessionID,
		OccurredAt: ts(e.OccurredAt), Kind: e.Kind, Symbol: e.Symbol, SignalUid: e.SignalUID, Blocking: b2i(e.Blocking),
		Message: e.Message, Details: details})
}

// RiskEvents lists risk events newest first.
func (s *SimStore) RiskEvents(ctx context.Context, sessionID string, limit int) ([]simulation.RiskEvent, error) {
	rows, err := s.q.ListRiskEvents(ctx, sqlcdb.ListRiskEventsParams{SessionID: sessionID, MaxRows: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]simulation.RiskEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, simulation.RiskEvent{ID: r.ID, AccountID: r.AccountID, SessionID: r.SessionID,
			OccurredAt: mustTS(r.OccurredAt), Kind: r.Kind, Symbol: r.Symbol, SignalUID: r.SignalUid,
			Blocking: r.Blocking == 1, Message: r.Message, Details: json.RawMessage(r.Details)})
	}
	return out, nil
}

// Trades lists closed trades newest first.
func (s *SimStore) Trades(ctx context.Context, accountID string, limit int) ([]broker.Trade, error) {
	rows, err := s.q.ListTrades(ctx, sqlcdb.ListTradesParams{AccountID: accountID, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]broker.Trade, 0, len(rows))
	for _, r := range rows {
		out = append(out, broker.Trade{ID: r.ID, AccountID: r.AccountID, Symbol: r.Symbol, Qty: money.Shares(r.Qty),
			EntryOrderID: r.EntryOrderID, ExitOrderID: r.ExitOrderID, EntryPrice: r.EntryPrice, ExitPrice: r.ExitPrice,
			GrossPnL: money.Cents(r.GrossPnlCents), Fees: money.Cents(r.FeesCents), NetPnL: money.Cents(r.NetPnlCents),
			ExitReason: r.ExitReason, OpenedAt: mustTS(r.OpenedAt), ClosedAt: mustTS(r.ClosedAt)})
	}
	return s.attachStrategies(ctx, accountID, out)
}

func fillFromRow(r sqlcdb.Fill) broker.Fill {
	return broker.Fill{ID: r.ID, OrderID: r.OrderID, AccountID: r.AccountID, Symbol: r.Symbol, Side: broker.Side(r.Side),
		Qty: money.Shares(r.Qty), Price: money.Cents(r.PriceCents), Fee: money.Cents(r.FeeCents), Slippage: money.Cents(r.SlippageCents),
		Bid: r.Bid, Ask: r.Ask, PriceSource: r.PriceSource, FilledAt: mustTS(r.FilledAt)}
}

// Fills lists fills newest first.
func (s *SimStore) Fills(ctx context.Context, accountID string, limit int) ([]broker.Fill, error) {
	rows, err := s.q.ListFills(ctx, sqlcdb.ListFillsParams{AccountID: accountID, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]broker.Fill, 0, len(rows))
	for _, r := range rows {
		out = append(out, fillFromRow(r))
	}
	return out, nil
}

// AllFills lists every fill oldest first (for reconciliation).
func (s *SimStore) AllFills(ctx context.Context, accountID string) ([]broker.Fill, error) {
	rows, err := s.q.AllFills(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := make([]broker.Fill, 0, len(rows))
	for _, r := range rows {
		out = append(out, fillFromRow(r))
	}
	return out, nil
}

// EndedOrders lists the orders created since t by sessions that have ended.
func (s *SimStore) EndedOrders(ctx context.Context, since time.Time) ([]broker.Order, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id FROM accounts a JOIN simulation_sessions s ON s.id = a.session_id
		WHERE s.status IN ('completed', 'aborted') AND s.ended_at >= ?`, sinceTS(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []broker.Order
	for _, id := range ids {
		os, err := s.q.ListOrders(ctx, sqlcdb.ListOrdersParams{AccountID: id, Since: sinceTS(since), MaxRows: 5000})
		if err != nil {
			return nil, err
		}
		for _, o := range os {
			out = append(out, orderFromRow(o))
		}
	}
	return out, nil
}

// CountOrdersSince counts the account's orders created since t (entries
// only when entriesOnly), whatever their status: the order-rate breaker
// counts attempts, not fills.
func (s *SimStore) CountOrdersSince(ctx context.Context, accountID string, since time.Time, entriesOnly bool) (int, error) {
	q := `SELECT COUNT(*) FROM orders WHERE account_id = ? AND created_at >= ?`
	if entriesOnly {
		q += ` AND intent = 'entry'`
	}
	var n int
	err := s.db.QueryRowContext(ctx, q, accountID, sinceTS(since)).Scan(&n)
	return n, err
}

// ManualRealized is the net result of the account's closed trades that were
// bought by hand (simulation.ManualPrefix).
func (s *SimStore) ManualRealized(ctx context.Context, accountID string) (money.Cents, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(t.net_pnl_cents), 0) FROM trades t JOIN orders o ON o.id = t.entry_order_id
		WHERE t.account_id = ? AND o.signal_uid LIKE 'manual|%'`, accountID).Scan(&n)
	return money.Cents(n), err
}

// ManualSymbols are the stocks held or being bought by hand.
func (s *SimStore) ManualSymbols(ctx context.Context) (map[string]bool, error) {
	return s.set(ctx, `SELECT p.symbol FROM positions p JOIN orders o ON o.id = p.entry_order_id WHERE o.signal_uid LIKE 'manual|%'
		UNION SELECT symbol FROM orders WHERE signal_uid LIKE 'manual|%' AND status IN ('accepted', 'partially_filled')`)
}

// ManualOrders are the ids of the orders that opened or closed a stock bought
// by hand.
func (s *SimStore) ManualOrders(ctx context.Context, accountID string) (map[string]bool, error) {
	return s.set(ctx, `SELECT id FROM orders WHERE account_id = ?1 AND signal_uid LIKE 'manual|%'
		UNION SELECT t.exit_order_id FROM trades t JOIN orders o ON o.id = t.entry_order_id WHERE t.account_id = ?1 AND o.signal_uid LIKE 'manual|%'`, accountID)
}

func (s *SimStore) set(ctx context.Context, q string, args ...any) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out[v] = true
	}
	return out, rows.Err()
}

// PaperFills lists fills booked from Alpaca paper that carry the quote
// seen at submit (bid and ask both set), newest first, for fill
// calibration. All accounts are included: calibration measures the
// market, not one session.
func (s *SimStore) PaperFills(ctx context.Context, since time.Time, limit int) ([]broker.Fill, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, order_id, account_id, symbol, side, qty, price_cents, fee_cents,
		slippage_cents, bid, ask, price_source, filled_at FROM fills
		WHERE price_source IN ('alpaca_paper', 'alpaca_live') AND bid > 0 AND ask > 0 AND filled_at >= ?
		ORDER BY filled_at DESC, id DESC LIMIT ?`, sinceTS(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []broker.Fill
	for rows.Next() {
		var f broker.Fill
		var side, at string
		var qty, px, fee, slip int64
		if err := rows.Scan(&f.ID, &f.OrderID, &f.AccountID, &f.Symbol, &side, &qty, &px, &fee, &slip,
			&f.Bid, &f.Ask, &f.PriceSource, &at); err != nil {
			return nil, err
		}
		f.Side, f.Qty, f.Price, f.Fee, f.Slippage = broker.Side(side), money.Shares(qty), money.Cents(px), money.Cents(fee), money.Cents(slip)
		f.FilledAt = mustTS(at)
		out = append(out, f)
	}
	return out, rows.Err()
}
