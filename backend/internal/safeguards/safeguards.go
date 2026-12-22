// Package safeguards holds the live-readiness protections that sit in front
// of whichever broker is active (simulator or Alpaca paper), without any
// live order path (feature #21):
//
//   - a global kill switch, persisted in SQLite, that blocks every new
//     entry and can flatten through the active broker;
//   - a reconciliation job that compares the local book with the broker's
//     and halts new entries (and alerts) on a mismatch;
//   - pre-trade checks on every entry: buying power and settled funds read
//     from the broker account (no free-riding in a cash account), day-trade
//     limits only as the broker reports them, a maximum order notional, a
//     price collar around the last quote and a stale-quote guard;
//   - a live-readiness checklist that reports, for information only, what
//     would be required before live trading could ever be authorized. Live
//     trading stays locked: nothing here can enable it.
package safeguards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

// Settings keys (application_settings).
const (
	KeyConfig      = "safeguards.config"
	KeyKillSwitch  = "safeguards.kill_switch"
	KeyReconcile   = "safeguards.reconcile"
	KeyKillTested  = "safeguards.kill_switch_tested_at"
	mismatchStreak = 2 // consecutive mismatching checks before halting
)

// Config is the editable safeguard configuration.
type Config struct {
	// MaxOrderNotionalCents is the largest entry order allowed.
	MaxOrderNotionalCents money.Cents `json:"max_order_notional_cents"`
	// PriceCollarBps rejects an entry whose expected price is further than
	// this from the last quote's midpoint.
	PriceCollarBps float64 `json:"price_collar_bps"`
	// MaxQuoteAgeSeconds rejects entries on an older quote.
	MaxQuoteAgeSeconds int `json:"max_quote_age_seconds"`
	// EnforceSettlement treats the account as a cash account: today's sale
	// proceeds (T+1) cannot pay for new buys (no free-riding).
	EnforceSettlement bool `json:"enforce_settlement"`
	// FlattenOnKill closes every position when the kill switch is engaged
	// from the dashboard without an explicit choice.
	FlattenOnKill bool `json:"flatten_on_kill"`
	// Account-level limits (limits.go). A loss breach engages the kill
	// switch and flattens; releasing it re-arms from the current equity.
	MaxWeeklyLossPct float64 `json:"max_weekly_loss_pct"`
	MaxDrawdownPct   float64 `json:"max_drawdown_pct"`
	// MaxEntriesPerMinute blocks entries above this rate.
	MaxEntriesPerMinute int `json:"max_entries_per_minute"`
	// MaxOrdersPerDay engages the kill switch (no flatten) above this
	// many orders in one exchange day: a runaway-loop breaker.
	MaxOrdersPerDay int `json:"max_orders_per_day"`
}

// DefaultConfig is conservative for the $1,000 account.
func DefaultConfig() Config {
	return Config{MaxOrderNotionalCents: 50000, PriceCollarBps: 100, MaxQuoteAgeSeconds: 90, EnforceSettlement: true, FlattenOnKill: true,
		MaxWeeklyLossPct: DefaultWeeklyLossPct, MaxDrawdownPct: DefaultDrawdownPct, MaxEntriesPerMinute: DefaultOrdersPerMinute, MaxOrdersPerDay: DefaultOrdersPerDay}
}

// Validate checks the configuration.
func (c Config) Validate() error {
	switch {
	case c.MaxOrderNotionalCents < 100 || c.MaxOrderNotionalCents > 100_000_000:
		return errors.New("max order notional must be between $1 and $1,000,000")
	case !(c.PriceCollarBps >= 5 && c.PriceCollarBps <= 2000):
		return errors.New("price collar must be between 5 and 2000 bps")
	case c.MaxQuoteAgeSeconds < 5 || c.MaxQuoteAgeSeconds > 600:
		return errors.New("max quote age must be between 5 and 600 seconds")
	}
	return c.validateLimits()
}

// KillSwitch is the persisted kill switch state.
type KillSwitch struct {
	Engaged   bool       `json:"engaged"`
	Reason    string     `json:"reason,omitempty"`
	Source    string     `json:"source,omitempty"` // dashboard | cli | api
	Flattened bool       `json:"flattened"`
	At        *time.Time `json:"at,omitempty"`
}

// ReconcileState is the persisted reconciliation result.
type ReconcileState struct {
	Halted         bool       `json:"halted"`
	Problems       []string   `json:"problems"`
	Broker         string     `json:"broker"`
	CheckedAt      *time.Time `json:"checked_at,omitempty"`
	HaltedAt       *time.Time `json:"halted_at,omitempty"`
	LastMismatchAt *time.Time `json:"last_mismatch_at,omitempty"`
	CleanSince     *time.Time `json:"clean_since,omitempty"`
	Streak         int        `json:"mismatch_streak"`
	// CashDriftCents is how much more the broker's cash moved than the
	// local ledger's since the cash baseline (paper broker only).
	CashDriftCents *money.Cents `json:"cash_drift_cents,omitempty"`
}

// Store persists state (the settings key/value table).
type Store interface {
	Settings(ctx context.Context) (map[string]string, error)
	PutSettings(ctx context.Context, kv map[string]string, now time.Time) error
}

// Engine is what the safeguards need from the simulation engine.
type Engine interface {
	Book(ctx context.Context) ([]broker.Position, []broker.Order, error)
	Reconcile(ctx context.Context) ([]string, error)
	EmergencyStop(ctx context.Context, reason string) error
	// StopStrategy sells only the strategy's positions.
	StopStrategy(ctx context.Context, reason string) error
	AccountID(ctx context.Context) string
}

// Remote is the Alpaca paper or live account (nil with the simulator).
type Remote interface {
	Account(ctx context.Context) (alpacapaper.Account, error)
	Positions(ctx context.Context) ([]alpacapaper.Position, error)
	OpenOrders(ctx context.Context) ([]alpacapaper.Order, error)
}

// Static are facts fixed at startup, for the readiness checklist.
type Static struct {
	TradingMode        string // effective: simulation | paper | live
	PaperBrokerActive  bool
	LiveTradingEnabled bool
	// LiveBrokerActive: orders go to the live account through the locked
	// gate (internal/live, D-057).
	LiveBrokerActive bool
	APITokenSet      bool
	Loopback         bool
	BackupsEnabled   bool
	// AccountType is the account type the app plans to trade in
	// (ACCOUNT_TYPE: cash | margin, D-049).
	AccountType string
	// DataFeed is the live market-data feed (ALPACA_DATA_FEED: iex | sip).
	DataFeed string
}

// Deps wires the manager.
type Deps struct {
	Store  Store
	Engine Engine
	Remote Remote // nil unless the paper or live broker is active
	// LocalAccount reads the local ledger account (cash) by id. It must not
	// lock the engine (the guard runs under the engine lock).
	LocalAccount func(ctx context.Context, accountID string) (broker.Account, error)
	// LocalOrders lists the account's orders created since t (fill
	// reconciliation with the broker). Optional.
	LocalOrders func(ctx context.Context, accountID string, since time.Time) ([]broker.Order, error)
	// EndedOrders lists the orders of ended sessions created since t. The
	// broker account outlives a session, so its history still shows them.
	// Optional.
	EndedOrders func(ctx context.Context, since time.Time) ([]broker.Order, error)
	// Fills lists the account's fills (for unsettled sale proceeds).
	Fills func(ctx context.Context, accountID string) ([]broker.Fill, error)
	// Alert sends a notification (kind as in internal/alerts).
	Alert func(ctx context.Context, kind, title, body string)
	// AlertsToPhone reports whether phone (ntfy) alerts are configured.
	AlertsToPhone func() bool
	// CompletedSessionDays is the longest completed session in days (0 = none).
	CompletedSessionDays func(ctx context.Context) int
	// ProfitCheck reports whether the latest long run made money after
	// all costs and beat holding SPY (D-061). nil or an error = not met.
	ProfitCheck func(ctx context.Context) (bool, string, error)
	Static      Static
	Now         func() time.Time
	// Loss feeds the account-level loss and order-rate limits (limits.go).
	Loss LossDeps
	// OnTrip is called at once when the kill switch is engaged or
	// reconciliation halts (the live lock disarms on it, D-057). Optional.
	OnTrip func(ctx context.Context, reason string)
}

// Manager runs the safeguards.
type Manager struct {
	d Deps

	mu        sync.Mutex
	cfg       Config
	acct      *AccountSnapshot // cached remote account
	acctErr   string
	acctAt    time.Time
	reconBusy sync.Mutex
	lossMu    sync.Mutex
	cashDrift *money.Cents // last cash reconciliation drift (paper broker)
}

// New builds the manager and loads the stored configuration.
func New(ctx context.Context, d Deps) (*Manager, error) {
	if d.Store == nil || d.Engine == nil {
		return nil, errors.New("safeguards: store and engine required")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Alert == nil {
		d.Alert = func(context.Context, string, string, string) {}
	}
	m := &Manager{d: d, cfg: DefaultConfig()}
	kv, err := d.Store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if raw, ok := kv[KeyConfig]; ok {
		c := DefaultConfig()
		if json.Unmarshal([]byte(raw), &c) == nil {
			normalizeLimits(&c) // configs saved before the account limits existed
		}
		if c.Validate() == nil {
			m.cfg = c
		}
	}
	return m, nil
}

// Config returns the configuration.
func (m *Manager) Config() Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SetConfig validates, stores and applies a configuration.
func (m *Manager) SetConfig(ctx context.Context, c Config) error {
	normalizeLimits(&c)
	if err := c.Validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(c)
	if err := m.d.Store.PutSettings(ctx, map[string]string{KeyConfig: string(b)}, m.d.Now().UTC()); err != nil {
		return err
	}
	m.mu.Lock()
	m.cfg = c
	m.mu.Unlock()
	return nil
}

func (m *Manager) load(ctx context.Context, key string, v any) (bool, error) {
	kv, err := m.d.Store.Settings(ctx)
	if err != nil {
		return false, err
	}
	raw, ok := kv[key]
	if !ok || raw == "" {
		return false, nil
	}
	return true, json.Unmarshal([]byte(raw), v)
}

func (m *Manager) save(ctx context.Context, key string, v any) error {
	b, _ := json.Marshal(v)
	return m.d.Store.PutSettings(ctx, map[string]string{key: string(b)}, m.d.Now().UTC())
}

// KillSwitchState reads the kill switch from the database (so a change
// made by the CLI while the server runs is seen at once).
func (m *Manager) KillSwitchState(ctx context.Context) (KillSwitch, error) {
	var k KillSwitch
	_, err := m.load(ctx, KeyKillSwitch, &k)
	return k, err
}

// ErrNoSession mirrors simulation.ErrNoSession for callers.
var ErrNoSession = simulation.ErrNoSession

// Engage turns the kill switch on: every new entry is blocked until it is
// released. With flatten, open orders are canceled and every position is
// closed through the active broker (the session is paused).
func (m *Manager) Engage(ctx context.Context, reason, source string, flatten bool) (KillSwitch, error) {
	if reason == "" {
		reason = "kill switch engaged"
	}
	now := m.d.Now().UTC()
	k := KillSwitch{Engaged: true, Reason: reason, Source: source, At: &now}
	if err := m.save(ctx, KeyKillSwitch, k); err != nil {
		return k, err
	}
	m.trip(ctx, "kill switch engaged: "+reason)
	m.d.Alert(ctx, "emergency", "Kill switch engaged", reason+". New entries are blocked.")
	if flatten {
		stop := m.d.Engine.EmergencyStop
		if source == sourceLossLimit { // it judges the strategy, not stocks bought by hand (D-072)
			stop = m.d.Engine.StopStrategy
		}
		err := stop(ctx, "kill switch: "+reason)
		switch {
		case err == nil:
			k.Flattened = true
		case errors.Is(err, simulation.ErrNoSession):
		default:
			_ = m.save(ctx, KeyKillSwitch, k)
			return k, fmt.Errorf("kill switch engaged, but flattening failed: %w", err)
		}
		if err := m.save(ctx, KeyKillSwitch, k); err != nil {
			return k, err
		}
	}
	return k, nil
}

// Release turns the kill switch off. A paused session stays paused until
// it is resumed.
func (m *Manager) Release(ctx context.Context, source string) (KillSwitch, error) {
	prev, err := m.KillSwitchState(ctx)
	if err != nil {
		return prev, err
	}
	ls, err := m.LossStatus(ctx)
	if err != nil {
		return prev, err
	}
	if !prev.Engaged && !ls.Halted {
		// Releasing a switch that is already off changes nothing; in
		// particular it must not reset the loss limits' peak equity and
		// weekly start.
		return prev, nil
	}
	now := m.d.Now().UTC()
	k := KillSwitch{Engaged: false, Source: source, At: &now}
	if err := m.save(ctx, KeyKillSwitch, k); err != nil {
		return k, err
	}
	if err := m.rearm(ctx); err != nil {
		return k, fmt.Errorf("kill switch released, but re-arming the loss limits failed: %w", err)
	}
	if prev.Engaged {
		_ = m.d.Store.PutSettings(ctx, map[string]string{KeyKillTested: now.Format(time.RFC3339)}, now)
		m.d.Alert(ctx, "session", "Kill switch released", "New entries are allowed again once the session is running.")
	}
	return k, nil
}

// ReconcileStatus reads the stored reconciliation result.
func (m *Manager) ReconcileStatus(ctx context.Context) (ReconcileState, error) {
	var s ReconcileState
	_, err := m.load(ctx, KeyReconcile, &s)
	if s.Problems == nil {
		s.Problems = []string{}
	}
	return s, err
}

// compare returns the mismatches between the local book and the broker.
func (m *Manager) compare(ctx context.Context) ([]string, error) {
	problems, err := m.d.Engine.Reconcile(ctx)
	if err != nil {
		return nil, fmt.Errorf("local reconcile: %w", err)
	}
	if m.d.Remote == nil {
		return problems, nil
	}
	ps, os, err := m.d.Engine.Book(ctx)
	if err != nil {
		return nil, err
	}
	rps, err := m.d.Remote.Positions(ctx)
	if err != nil {
		return nil, fmt.Errorf("broker positions: %w", err)
	}
	ros, err := m.d.Remote.OpenOrders(ctx)
	if err != nil {
		return nil, fmt.Errorf("broker orders: %w", err)
	}
	local := map[string]money.Shares{}
	for _, p := range ps {
		local[p.Symbol] = p.Qty
	}
	for _, rp := range rps {
		q, err := parseQty(rp.Qty)
		if err != nil {
			return nil, err
		}
		if rp.Side == "short" || q < 0 {
			problems = append(problems, fmt.Sprintf("broker holds a short position in %s", rp.Symbol))
		} else if local[rp.Symbol] != q {
			problems = append(problems, fmt.Sprintf("%s: broker %s shares, local book %s", rp.Symbol, q, local[rp.Symbol]))
		}
		delete(local, rp.Symbol)
	}
	for sym, q := range local {
		problems = append(problems, fmt.Sprintf("%s: local book %s shares, broker none", sym, q))
	}
	acct := m.d.Engine.AccountID(ctx)
	known := map[string]broker.Order{}
	for _, o := range os {
		known[alpacapaper.ClientOrderID(acct, o.ClientOrderID)] = o
	}
	held := map[string]bool{}
	for _, p := range ps {
		held[p.Symbol] = true
	}
	remoteOpen := map[string]bool{}
	for _, ro := range ros {
		remoteOpen[ro.ClientOrderID] = true
		if strings.HasPrefix(ro.ClientOrderID, alpacapaper.StopClientPrefix) && ro.Side == "sell" {
			// A broker-held protective stop: expected while the position is
			// open; the broker cancels it when the position closes.
			if !held[ro.Symbol] {
				problems = append(problems, fmt.Sprintf("broker has a protective stop for %s but the local book holds none", ro.Symbol))
			}
			continue
		}
		if _, ok := known[ro.ClientOrderID]; !ok {
			problems = append(problems, fmt.Sprintf("broker has an open %s order for %s that this app did not place", ro.Side, ro.Symbol))
		}
	}
	now := m.d.Now()
	for cid, o := range known {
		if !remoteOpen[cid] && now.Sub(o.CreatedAt) > 5*time.Minute {
			problems = append(problems, fmt.Sprintf("local open %s order %s for %s is not open at the broker", o.Side, o.ID, o.Symbol))
		}
	}
	fp, err := m.compareFills(ctx, acct, now)
	if err != nil {
		return nil, err
	}
	problems = append(problems, fp...)
	cp, drift, err := m.compareCash(ctx, acct, now, len(os) > 0 || len(ros) > 0)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.cashDrift = drift
	m.mu.Unlock()
	if cp != "" {
		problems = append(problems, cp)
	}
	return problems, nil
}

func parseQty(s string) (money.Shares, error) {
	var f money.Shares
	err := json.Unmarshal([]byte(`"`+s+`"`), &f)
	return f, err
}

// Reconcile runs one reconciliation. A mismatch seen on two consecutive
// checks (fills can race a single check) halts new entries and alerts. A
// halt stays until ClearHalt confirms the book matches again.
func (m *Manager) Reconcile(ctx context.Context) (ReconcileState, error) {
	m.reconBusy.Lock()
	defer m.reconBusy.Unlock()
	s, err := m.ReconcileStatus(ctx)
	if err != nil {
		return s, err
	}
	problems, err := m.compare(ctx)
	if err != nil {
		return s, err
	}
	now := m.d.Now().UTC()
	s.CheckedAt, s.Broker = &now, m.brokerName()
	m.mu.Lock()
	s.CashDriftCents = m.cashDrift
	m.mu.Unlock()
	if len(problems) == 0 {
		s.Streak = 0
		if !s.Halted {
			s.Problems = []string{}
			if s.CleanSince == nil {
				s.CleanSince = &now
			}
		}
	} else {
		s.Streak++
		s.Problems, s.LastMismatchAt, s.CleanSince = problems, &now, nil
		if s.Streak >= mismatchStreak && !s.Halted {
			s.Halted, s.HaltedAt = true, &now
			m.trip(ctx, "reconciliation halted on a mismatch")
			m.d.Alert(ctx, "risk_halt", "Reconciliation mismatch: entries halted",
				fmt.Sprintf("%d problem(s), e.g. %s. Check the broker account, then clear the halt in Risk & controls → Safeguards.", len(problems), problems[0]))
		}
	}
	return s, m.save(ctx, KeyReconcile, s)
}

// ClearHalt re-checks and clears a reconciliation halt if the book matches.
func (m *Manager) ClearHalt(ctx context.Context) (ReconcileState, error) {
	// The person checked the broker account: cash reconciliation restarts
	// from the balances as they are now (deposits, resets, real fees).
	if err := m.rebaseCash(ctx); err != nil {
		return ReconcileState{}, fmt.Errorf("re-baseline cash: %w", err)
	}
	problems, err := m.compare(ctx)
	if err != nil {
		return ReconcileState{}, err
	}
	m.reconBusy.Lock()
	defer m.reconBusy.Unlock()
	s, err := m.ReconcileStatus(ctx)
	if err != nil {
		return s, err
	}
	if len(problems) > 0 {
		return s, fmt.Errorf("cannot clear: %d mismatch(es) remain, e.g. %s", len(problems), problems[0])
	}
	now := m.d.Now().UTC()
	s.Halted, s.HaltedAt, s.Problems, s.Streak, s.CheckedAt, s.CleanSince = false, nil, []string{}, 0, &now, &now
	return s, m.save(ctx, KeyReconcile, s)
}

func (m *Manager) brokerName() string {
	if m.d.Remote != nil {
		if m.d.Static.LiveBrokerActive {
			return "alpaca_live"
		}
		return "alpaca_paper"
	}
	return "simulator"
}

// Run reconciles every interval and refreshes the broker account until ctx
// ends.
func (m *Manager) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, _ = m.Reconcile(ctx)
			_, _ = m.CheckLossLimits(ctx)
			if m.d.Remote != nil {
				m.refreshAccount(ctx)
			}
		}
	}
}

// AccountSnapshot is the broker account as the safeguards see it.
type AccountSnapshot struct {
	Source string `json:"source"` // simulator | alpaca_paper | alpaca_live
	// Type is cash (no margin: multiplier 1) or margin.
	Type       string  `json:"type"`
	Multiplier float64 `json:"multiplier"`
	// BrokerType is the broker account's own type when ACCOUNT_TYPE=cash
	// makes the checks treat a margin account as cash (D-049).
	BrokerType               string      `json:"broker_type,omitempty"`
	Status                   string      `json:"status,omitempty"`
	Cash                     money.Cents `json:"cash_cents"`
	BuyingPower              money.Cents `json:"buying_power_cents"`
	NonMarginableBuyingPower money.Cents `json:"non_marginable_buying_power_cents"`
	Equity                   money.Cents `json:"equity_cents"`
	// UnsettledProceeds is today's sale proceeds (T+1 settlement).
	UnsettledProceeds money.Cents `json:"unsettled_proceeds_cents"`
	SettledCash       money.Cents `json:"settled_cash_cents"`
	Blocked           bool        `json:"blocked"`
	BlockedReason     string      `json:"blocked_reason,omitempty"`
	DayTrade          DayTrade    `json:"day_trade"`
	FetchedAt         time.Time   `json:"fetched_at"`
}

// DayTrade is the day-trading rule as the broker reports it.
type DayTrade struct {
	// Reported is true only if the broker still returns PDT fields.
	Reported         bool  `json:"reported"`
	PatternDayTrader *bool `json:"pattern_day_trader,omitempty"`
	Count            *int  `json:"count,omitempty"`
	Blocked          bool  `json:"blocked"`
	// Note explains the rule in force.
	Note string `json:"note"`
}

const pdtNote = "FINRA Regulatory Notice 26-10 replaced the pattern-day-trader rule ($25,000 minimum, day-trade counts) with an intraday margin standard on 2026-06-04; Alpaca removed the PDT account fields on 2026-07-06. Limits come from the broker's buying power."

func snapshotFromRemote(a alpacapaper.Account, now time.Time) AccountSnapshot {
	s := AccountSnapshot{Source: "alpaca_paper", Multiplier: float64(a.Multiplier), Status: a.Status, Cash: a.Cash.Cents(),
		BuyingPower: a.BuyingPower.Cents(), NonMarginableBuyingPower: a.NonMarginableBuyingPower.Cents(), Equity: a.Equity.Cents(),
		FetchedAt: now, Type: "cash"}
	if s.Multiplier > 1 {
		s.Type = "margin"
	}
	switch {
	case a.AccountBlocked:
		s.Blocked, s.BlockedReason = true, "account blocked by the broker"
	case a.TradingBlocked:
		s.Blocked, s.BlockedReason = true, "trading blocked by the broker"
	case a.TradeSuspendedByUser:
		s.Blocked, s.BlockedReason = true, "trading suspended in the broker account settings"
	case a.Status != "" && a.Status != "ACTIVE":
		s.Blocked, s.BlockedReason = true, "account status "+a.Status
	}
	s.DayTrade = DayTrade{Note: pdtNote}
	if a.DaytradeCount != nil || a.PatternDayTrader != nil {
		s.DayTrade.Reported, s.DayTrade.Count, s.DayTrade.PatternDayTrader = true, a.DaytradeCount, a.PatternDayTrader
		pdt := a.PatternDayTrader != nil && *a.PatternDayTrader
		// Only when the broker still reports the legacy fields: a margin
		// account under $25,000 that is not flagged PDT and already has 3
		// day trades in 5 days would be flagged by a 4th.
		if !pdt && a.DaytradeCount != nil && *a.DaytradeCount >= 3 && s.Type == "margin" && s.Equity < 2_500_000 {
			s.DayTrade.Blocked = true
		}
		s.DayTrade.Note = "Broker reports legacy pattern-day-trader fields; the 3-in-5-days limit is applied as reported."
	}
	return s
}

func (m *Manager) refreshAccount(ctx context.Context) (*AccountSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	now := m.d.Now() // before the call: a buy during it may not be included
	a, err := m.d.Remote.Account(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.acctErr = err.Error()
		return nil, err
	}
	s := snapshotFromRemote(a, now.UTC())
	s.Source = m.brokerName()
	m.acct, m.acctErr, m.acctAt = &s, "", now
	return &s, nil
}

// remoteAccount returns a broker account snapshot no older than 2 minutes.
func (m *Manager) remoteAccount(ctx context.Context) (*AccountSnapshot, error) {
	m.mu.Lock()
	s, at := m.acct, m.acctAt
	m.mu.Unlock()
	if s != nil && m.d.Now().Sub(at) < 2*time.Minute {
		c := *s
		return &c, nil
	}
	return m.refreshAccount(ctx)
}

// unsettled is today's net sale proceeds (exchange date, T+1 settlement).
func (m *Manager) unsettled(ctx context.Context, accountID string, now time.Time) (money.Cents, error) {
	if m.d.Fills == nil || accountID == "" {
		return 0, nil
	}
	fills, err := m.d.Fills(ctx, accountID)
	if err != nil {
		return 0, err
	}
	today := market.ExchangeDate(now)
	var sum money.Cents
	for _, f := range fills {
		if f.Side == broker.Sell && market.ExchangeDate(f.FilledAt) == today {
			sum += money.ValueDown(f.Price, f.Qty) - f.Fee
		}
	}
	return max(sum, 0), nil
}

// Account returns the account snapshot the pre-trade checks use.
func (m *Manager) Account(ctx context.Context, accountID string) (AccountSnapshot, error) {
	now := m.d.Now()
	uns, err := m.unsettled(ctx, accountID, now)
	if err != nil {
		return AccountSnapshot{}, err
	}
	var s AccountSnapshot
	if m.d.Remote != nil {
		r, err := m.remoteAccount(ctx)
		if err != nil {
			return AccountSnapshot{}, fmt.Errorf("broker account: %w", err)
		}
		s = *r
	} else {
		s = AccountSnapshot{Source: "simulator", Type: "cash", Multiplier: 1, Status: "ACTIVE", FetchedAt: now.UTC(),
			DayTrade: DayTrade{Note: "Simulated cash account: day trades are allowed when paid with settled funds. " + pdtNote}}
		if accountID != "" && m.d.LocalAccount != nil {
			a, err := m.d.LocalAccount(ctx, accountID)
			if err != nil {
				return AccountSnapshot{}, err
			}
			s.Cash, s.BuyingPower, s.NonMarginableBuyingPower, s.Equity = a.Cash, a.Cash, a.Cash, a.Cash
		}
	}
	s.UnsettledProceeds = uns
	s.SettledCash = max(s.Cash-uns, 0)
	if m.d.Static.AccountType == "cash" && s.Type != "cash" {
		// Trade a margin account as if it were cash: buying power is
		// capped at non-marginable funds and settlement is enforced, so
		// the paper run matches the planned live cash account.
		s.BrokerType, s.Type = s.Type, "cash"
	}
	return s, nil
}

// accountForEntry is Account, read again when a buy was booked since the last
// read: the broker may have filled it before that read, and then the snapshot
// shows it already and committed would count it twice.
func (m *Manager) accountForEntry(ctx context.Context, r simulation.GuardRequest) (AccountSnapshot, error) {
	acct, err := m.Account(ctx, r.AccountID)
	if err != nil || m.d.Remote == nil {
		return acct, err
	}
	filled, err := m.boughtSince(ctx, r.AccountID, acct.FetchedAt)
	if err != nil || filled == 0 {
		return acct, err
	}
	if _, err := m.refreshAccount(ctx); err != nil {
		return AccountSnapshot{}, fmt.Errorf("broker account: %w", err)
	}
	return m.Account(ctx, r.AccountID)
}

// boughtSince is the cost of the buys booked at or after since.
func (m *Manager) boughtSince(ctx context.Context, accountID string, since time.Time) (money.Cents, error) {
	if m.d.Fills == nil || accountID == "" {
		return 0, nil
	}
	fills, err := m.d.Fills(ctx, accountID)
	if err != nil {
		return 0, err
	}
	var sum money.Cents
	for _, f := range fills {
		if f.Side == broker.Buy && !f.FilledAt.Before(since) {
			sum += money.ValueUp(f.Price, f.Qty) + f.Fee
		}
	}
	return sum, nil
}

// committed is money other buys take that the account snapshot does not show.
// Cash falls only when a buy fills, so forCash is every working buy plus the
// buys filled since the snapshot. The broker takes working buys out of buying
// power itself, so forPower leaves out the ones placed before the snapshot.
func (m *Manager) committed(ctx context.Context, r simulation.GuardRequest, acct AccountSnapshot) (forCash, forPower money.Cents, err error) {
	remote := m.d.Remote != nil
	for _, o := range r.OpenBuys {
		if o.Cost <= 0 {
			return 0, 0, fmt.Errorf("no price for the pending %s buy", o.Symbol)
		}
		forCash += o.Cost
		if !remote || !o.SubmittedAt.Before(acct.FetchedAt) {
			forPower += o.Cost
		}
	}
	if !remote {
		return forCash, forPower, nil // the simulator's cash is always current
	}
	filled, err := m.boughtSince(ctx, r.AccountID, acct.FetchedAt)
	return forCash + filled, forPower + filled, err
}

// Guard is the engine's pre-trade safeguard hook (simulation.EntryGuard).
// Every failure is blocking; an error reading state fails closed.
func (m *Manager) Guard(ctx context.Context, r simulation.GuardRequest) []risk.Check {
	cfg := m.Config()
	var out []risk.Check
	add := func(name string, ok bool, format string, a ...any) {
		out = append(out, risk.Check{Name: name, Passed: ok, Blocking: true, Detail: fmt.Sprintf(format, a...)})
	}
	if k, err := m.KillSwitchState(ctx); err != nil {
		add("kill_switch", false, "kill switch state unreadable (fail closed): %v", err)
	} else {
		add("kill_switch", !k.Engaged, "kill switch %s", map[bool]string{true: "ENGAGED: " + k.Reason, false: "off"}[k.Engaged])
	}
	if s, err := m.ReconcileStatus(ctx); err != nil {
		add("reconciliation", false, "reconciliation state unreadable (fail closed): %v", err)
	} else {
		add("reconciliation", !s.Halted, "book matches broker%s", map[bool]string{true: ": HALTED on mismatch", false: ""}[s.Halted])
	}
	out = append(out, m.lossChecks(ctx, r.AccountID, r.Now)...)
	add("max_order_notional", r.EstCost <= cfg.MaxOrderNotionalCents, "order %s (max %s)", r.EstCost, cfg.MaxOrderNotionalCents)
	age := r.Now.Sub(r.Quote.Time)
	fresh := r.QuoteOK && r.Quote.Source == "quote" && !r.Quote.Time.IsZero() && age <= time.Duration(cfg.MaxQuoteAgeSeconds)*time.Second
	add("stale_quote", fresh, "quote age %s (max %ds)", age.Round(time.Second), cfg.MaxQuoteAgeSeconds)
	if mid := (r.Quote.Bid + r.Quote.Ask) / 2; r.QuoteOK && mid > 0 {
		dev := math.Abs(r.EstPrice.Dollars()-mid) / mid * 10000
		add("price_collar", dev <= cfg.PriceCollarBps, "expected price %s is %.0f bps from the quote midpoint %.2f (collar %.0f bps)", r.EstPrice, dev, mid, cfg.PriceCollarBps)
	} else {
		add("price_collar", false, "no quote midpoint to collar against")
	}
	acct, err := m.accountForEntry(ctx, r)
	if err != nil {
		add("buying_power", false, "broker account unavailable (fail closed): %v", err)
		return out
	}
	add("account_active", !acct.Blocked, "%s account %s", acct.Source, map[bool]string{true: acct.BlockedReason, false: "active"}[acct.Blocked])
	bp := acct.BuyingPower
	if acct.Type == "cash" && acct.NonMarginableBuyingPower > 0 {
		bp = money.Min(bp, acct.NonMarginableBuyingPower)
	}
	open, recent, err := m.committed(ctx, r, acct)
	if err != nil {
		add("buying_power", false, "pending buys unknown (fail closed): %v", err)
		return out
	}
	add("buying_power", r.EstCost+recent <= bp, "order %s plus %s of buys not yet in it, broker buying power %s (%s account)", r.EstCost, recent, bp, acct.Type)
	if cfg.EnforceSettlement && acct.Type == "cash" {
		add("settled_funds", r.EstCost+open <= acct.SettledCash, "order %s plus %s of other buys, settled cash %s (%s of today's sale proceeds settle T+1; no free-riding)",
			r.EstCost, open, acct.SettledCash, acct.UnsettledProceeds)
	}
	dt := "no pattern-day-trader limit reported by the broker"
	if acct.DayTrade.Reported && acct.DayTrade.Count != nil {
		dt = fmt.Sprintf("%d day trades reported by the broker", *acct.DayTrade.Count)
	}
	add("day_trade_limit", !acct.DayTrade.Blocked, "%s", dt)
	return out
}

// View is the dashboard view of the safeguards.
type View struct {
	KillSwitch   KillSwitch       `json:"kill_switch"`
	Reconcile    ReconcileState   `json:"reconciliation"`
	LossLimits   LossState        `json:"loss_limits"`
	Config       Config           `json:"config"`
	Account      *AccountSnapshot `json:"account,omitempty"`
	AccountError string           `json:"account_error,omitempty"`
	Broker       string           `json:"broker"`
	TradingMode  string           `json:"trading_mode"`
	// LiveTradingEnabled mirrors the configuration; nothing here can turn
	// it on. Real orders also need arming (internal/live).
	LiveTradingEnabled bool `json:"live_trading_enabled"`
}

// Status builds the dashboard view.
func (m *Manager) Status(ctx context.Context) (View, error) {
	k, err := m.KillSwitchState(ctx)
	if err != nil {
		return View{}, err
	}
	rs, err := m.ReconcileStatus(ctx)
	if err != nil {
		return View{}, err
	}
	ls, err := m.LossStatus(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{KillSwitch: k, Reconcile: rs, LossLimits: ls, Config: m.Config(), Broker: m.brokerName(), TradingMode: m.d.Static.TradingMode,
		LiveTradingEnabled: m.d.Static.LiveTradingEnabled}
	if a, err := m.Account(ctx, m.d.Engine.AccountID(ctx)); err != nil {
		v.AccountError = err.Error()
	} else {
		v.Account = &a
	}
	return v, nil
}

// Tripwires lists the stop conditions that disarm live trading: kill
// switch engaged, reconciliation halted, loss limit hit. A state that
// cannot be read counts as a tripwire (fail closed).
func (m *Manager) Tripwires(ctx context.Context) []string {
	var out []string
	if k, err := m.KillSwitchState(ctx); err != nil {
		out = append(out, "kill switch state unreadable: "+err.Error())
	} else if k.Engaged {
		out = append(out, "kill switch engaged: "+k.Reason)
	}
	if r, err := m.ReconcileStatus(ctx); err != nil {
		out = append(out, "reconciliation state unreadable: "+err.Error())
	} else if r.Halted {
		out = append(out, "reconciliation halted on a mismatch")
	}
	if l, err := m.LossStatus(ctx); err != nil {
		out = append(out, "loss limit state unreadable: "+err.Error())
	} else if l.Halted {
		out = append(out, "loss limit hit: "+l.Reason)
	}
	return out
}

// informational are readiness items that are notes by design, never
// requirements.
var informational = map[string]bool{"live_locked": true, "day_trading": true}

// Blockers lists the readiness requirements that are not met (arming
// needs none).
func (m *Manager) Blockers(ctx context.Context) ([]string, error) {
	r, err := m.Readiness(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, it := range r.Items {
		switch {
		case it.Status == "met":
		case it.Status == "info" && informational[it.ID]:
		case it.Status == "info" && !m.d.Static.LiveBrokerActive:
		default:
			// not_met, or an info item standing in for a check that
			// must pass before real money (e.g. broker_account read
			// from the simulator): fail closed.
			out = append(out, it.Title+": "+it.Detail)
		}
	}
	return out, nil
}

func (m *Manager) trip(ctx context.Context, reason string) {
	if m.d.OnTrip != nil {
		m.d.OnTrip(ctx, reason)
	}
}
