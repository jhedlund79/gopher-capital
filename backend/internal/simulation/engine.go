// Package simulation runs the forward simulation: it owns the session
// lifecycle, turns strategy signals into risk-checked simulated orders,
// manages open positions (stops, targets, end of day, daily loss), takes
// portfolio snapshots and recovers safely after a restart.
package simulation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Config configures the engine.
type Config struct {
	Limits          risk.Limits
	Timeframe       market.Timeframe
	StartingCapital money.Cents
	DurationDays    int
	// EODExitMinutes closes every position this many minutes before the
	// close (default 10). Positions are never held overnight.
	EODExitMinutes int
	// EntryOrderTTL cancels entry orders still working after this long
	// (default 2m).
	EntryOrderTTL time.Duration
	// SnapshotEvery is the minimum gap between portfolio snapshots (default 5m).
	SnapshotEvery time.Duration
	// Execution is the simulator's execution model (AccountID, Now, IsOpen
	// are filled in by the engine).
	Execution         sim.Config
	FallbackSpreadBps float64
	Logger            *slog.Logger
	// EntryFilter, if set, adds market-context gates (market regime,
	// earnings/news) to every entry's risk check. It can block or shrink an
	// entry, never enlarge it, and is never consulted for exits.
	EntryFilter EntryFilter
	// Guard, if set, runs the final pre-trade safeguards (kill switch,
	// broker reconciliation, buying power and settlement, price collar,
	// stale quote, max notional) on every entry the risk engine allowed.
	// A failed blocking check refuses the entry. Never consulted for exits.
	Guard EntryGuard
	// NewBroker builds the execution broker for a session's account
	// (nil = the local simulator). The Alpaca paper broker plugs in here.
	NewBroker BrokerFactory
	// ManualOrders lets the owner buy by hand (ManualBuy). Only the live
	// broker sets it, so nothing by hand mixes into a paper run.
	ManualOrders bool
	// RealMoney is set only for the live broker. It refuses every entry of a
	// retired strategy (D-079); exits and purchases by hand go on.
	RealMoney bool
	// WholeSharesOnly, if set, names stocks the broker refuses in fractions;
	// their entries are sized in whole shares.
	WholeSharesOnly func(symbol string) bool
}

// ExecBroker is what the engine needs from an execution broker: the
// broker.Broker contract plus order processing and the execution model
// used for sizing estimates.
type ExecBroker interface {
	broker.Broker
	// Process works open orders (fills, status updates). Called every tick
	// while the market is open.
	Process(ctx context.Context) error
	// EstimateBuy is the price a market buy would execute at now.
	EstimateBuy(p sim.Price) money.Cents
	// Config is the execution model in use.
	Config() sim.Config
}

// BrokerFactory builds the execution broker for one account. c has
// AccountID, Now and IsOpen filled in.
type BrokerFactory func(store sim.Store, prices sim.PriceSource, c sim.Config) (ExecBroker, error)

// GuardRequest is a sized entry order about to be submitted.
type GuardRequest struct {
	AccountID string
	Symbol    string
	Qty       money.Shares
	EstPrice  money.Cents
	EstCost   money.Cents
	Manual    bool // bought by hand
	Quote     sim.Price
	QuoteOK   bool
	Now       time.Time
	// OpenBuys are the buys already working, whose money is spoken for.
	OpenBuys []OpenBuy
}

// OpenBuy is the unfilled part of a working buy order.
type OpenBuy struct {
	Symbol      string
	Cost        money.Cents // 0 when it cannot be priced
	SubmittedAt time.Time
}

// EntryGuard returns pre-trade safeguard checks for a sized entry. It runs
// with the engine locked and must not call back into the engine.
type EntryGuard func(ctx context.Context, r GuardRequest) []risk.Check

// EntryFilter returns market-context gates for a proposed entry. It runs
// with the engine locked and must not call back into the engine.
type EntryFilter func(ctx context.Context, symbol string, now time.Time) []risk.Gate

// Engine is the autonomous simulation loop. All public methods are safe
// for concurrent use; they are serialized internally.
type Engine struct {
	store  Store
	m      Market
	cfg    Config
	pricer *Pricer
	log    *slog.Logger

	mu           sync.Mutex
	session      *Session
	acct         string
	b            ExecBroker
	lastSnapshot time.Time
	// raises remembers each position's stop raises, by entry order.
	raises map[string][]stopRaise
	// risingSince is when the rising stop was last switched on or changed
	// while running: prices from before it do not move a stop.
	risingSince time.Time
	// manual remembers which entry orders were made by hand.
	manual    map[string]bool
	manualErr string // the last one that could not be read
}

// ErrNoSession means there is no active session.
var ErrNoSession = errors.New("no active simulation session")

// NewEngine builds the engine. Call Load to resume an active session.
func NewEngine(store Store, m Market, cfg Config) (*Engine, error) {
	if err := cfg.Limits.Validate(); err != nil {
		return nil, fmt.Errorf("risk limits: %w", err)
	}
	if cfg.StartingCapital <= 0 || cfg.DurationDays <= 0 {
		return nil, errors.New("starting capital and duration must be positive")
	}
	if cfg.Execution.NoCosts != costFree(m) || (cfg.Execution.NoCosts && (cfg.NewBroker != nil || cfg.ManualOrders)) {
		return nil, errors.New("trading without costs is only for a backtest on replayed prices")
	}
	if cfg.EODExitMinutes == 0 {
		cfg.EODExitMinutes = 10
	}
	if cfg.EntryOrderTTL == 0 {
		cfg.EntryOrderTTL = 2 * time.Minute
	}
	if cfg.SnapshotEvery == 0 {
		cfg.SnapshotEvery = 5 * time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Engine{store: store, m: m, cfg: cfg, log: cfg.Logger,
		pricer: &Pricer{M: m, Timeframe: cfg.Timeframe, FallbackSpreadBps: cfg.FallbackSpreadBps}}, nil
}

// RealMoney reports whether orders go to the live broker, which refuses
// retired strategies.
func (e *Engine) RealMoney() bool { return e.cfg.RealMoney }

// Limits returns the configured risk limits.
func (e *Engine) Limits() risk.Limits {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg.Limits
}

// SetLimits replaces the risk limits for future decisions (dashboard
// Settings). Open positions keep their stops and targets, except that a
// rising stop follows prices from now on.
func (e *Engine) SetLimits(l risk.Limits) error {
	if err := l.Validate(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	old := e.cfg.Limits
	if l.RisingStop && (!old.RisingStop || l.RisingStopStartR != old.RisingStopStartR || l.RisingStopDistanceR != old.RisingStopDistanceR) {
		e.risingSince = e.m.Now()
	}
	e.cfg.Limits = l
	return nil
}

// RestoreLimits applies saved limits at startup. since is what RisingSince
// returned when they were saved: a restart is not a change of the rule, so
// the rising stop still counts the prices from before it.
func (e *Engine) RestoreLimits(l risk.Limits, since time.Time) error {
	if err := l.Validate(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Limits, e.risingSince = l, since
	return nil
}

// RisingSince is when the rising stop was last switched on or changed (zero
// if never).
func (e *Engine) RisingSince() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.risingSince
}

// SetGuard replaces the pre-trade safeguard guard (nil = none).
func (e *Engine) SetGuard(g EntryGuard) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.Guard = g
}

// BrokerName names the execution broker ("simulator" when no session).
func (e *Engine) BrokerName() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.b != nil {
		return e.b.Name()
	}
	return "simulator"
}

// Book returns the active account's positions and open orders (nil, nil
// without an active session).
func (e *Engine) Book(ctx context.Context) ([]broker.Position, []broker.Order, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.b == nil {
		return nil, nil, nil
	}
	ps, err := e.b.Positions(ctx)
	if err != nil {
		return nil, nil, err
	}
	os, err := e.b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	return ps, os, err
}

// Reconcile replays the fill history against the stored cash and
// positions of the active session. It returns the mismatches (none when
// there is no active session).
func (e *Engine) Reconcile(ctx context.Context) ([]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.b == nil {
		return nil, nil
	}
	return e.reconcile(ctx)
}

// SetEntryFilter replaces the market-context entry filter (nil = none).
func (e *Engine) SetEntryFilter(f EntryFilter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.EntryFilter = f
}

// ExecutionConfig returns the execution model settings (for display).
func (e *Engine) ExecutionConfig() sim.Config {
	if e.b != nil {
		return e.b.Config()
	}
	return e.cfg.Execution
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func (e *Engine) isOpen(ctx context.Context) (bool, error) {
	cal, err := e.m.CachedCalendar(ctx)
	if err != nil {
		return false, err
	}
	return cal.IsOpen(e.m.Now()), nil
}

func (e *Engine) attach(s Session, accountID string) error {
	c := e.cfg.Execution
	c.AccountID, c.Now, c.IsOpen = accountID, e.m.Now, e.isOpen
	var b ExecBroker
	var err error
	if e.cfg.NewBroker != nil {
		b, err = e.cfg.NewBroker(e.store, e.pricer, c)
	} else {
		b, err = sim.New(e.store, e.pricer, c)
	}
	if err != nil {
		return err
	}
	e.session, e.acct, e.b = &s, accountID, b
	return nil
}

// Load resumes the active session after a restart and reconciles the book.
func (e *Engine) Load(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok, err := e.store.ActiveSession(ctx)
	if err != nil || !ok {
		return err
	}
	acct, err := e.store.AccountForSession(ctx, s.ID)
	if err != nil {
		return fmt.Errorf("load account for session %s: %w", s.ID, err)
	}
	if err := e.attach(s, acct.ID); err != nil {
		return err
	}
	e.log.Info("simulation session resumed", "session", s.ID, "status", s.Status, "cash", acct.Cash.String())
	return e.recover(ctx)
}

// recover cancels entry orders left working by a crash and checks that
// cash and positions match the fill history.
func (e *Engine) recover(ctx context.Context) error {
	now := e.m.Now()
	open, err := e.b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if err != nil {
		return err
	}
	for _, o := range open {
		if o.Intent == broker.IntentEntry && now.Sub(o.CreatedAt) > e.cfg.EntryOrderTTL {
			if _, err := e.b.CancelOrder(ctx, o.ID, "restart_recovery: stale entry order"); err != nil && !errors.Is(err, broker.ErrFinal) {
				return err
			}
			e.event(ctx, "restart_recovery", o.Symbol, o.SignalUID, false, "canceled stale entry order after restart", map[string]any{"order_id": o.ID})
		}
	}
	if problems, err := e.reconcile(ctx); err != nil {
		return err
	} else if len(problems) > 0 {
		e.event(ctx, "reconcile_mismatch", "", "", true, "book does not match fill history; session paused", map[string]any{"problems": problems})
		e.log.Error("reconciliation failed: pausing simulation", "problems", problems)
		return e.setStatus(ctx, StatusPaused, "reconciliation mismatch at startup")
	}
	return nil
}

// reconcile replays every fill and compares with stored cash and positions.
func (e *Engine) reconcile(ctx context.Context) ([]string, error) {
	acct, err := e.b.Account(ctx)
	if err != nil {
		return nil, err
	}
	fills, err := e.store.AllFills(ctx, e.acct)
	if err != nil {
		return nil, err
	}
	cash := acct.StartingCash
	qty := map[string]money.Shares{}
	for _, f := range fills {
		// Same rounding as the broker: buyers pay up, sellers receive down.
		if f.Side == broker.Buy {
			cash -= money.ValueUp(f.Price, f.Qty) + f.Fee
			qty[f.Symbol] += f.Qty
		} else {
			cash += money.ValueDown(f.Price, f.Qty) - f.Fee
			qty[f.Symbol] -= f.Qty
		}
	}
	var problems []string
	if cash != acct.Cash {
		problems = append(problems, fmt.Sprintf("cash %s but fills imply %s", acct.Cash, cash))
	}
	ps, err := e.b.Positions(ctx)
	if err != nil {
		return nil, err
	}
	held := map[string]money.Shares{}
	for _, p := range ps {
		held[p.Symbol] = p.Qty
	}
	for sym, q := range qty {
		if held[sym] != q {
			problems = append(problems, fmt.Sprintf("%s position %s but fills imply %s", sym, held[sym], q))
		}
		delete(held, sym)
	}
	for sym, q := range held {
		problems = append(problems, fmt.Sprintf("%s position %s has no fills", sym, q))
	}
	return problems, nil
}

// Start creates and starts a new session with a fresh virtual account,
// running for the configured number of days.
func (e *Engine) Start(ctx context.Context, name string) (Session, error) {
	return e.start(ctx, name, e.cfg.DurationDays)
}

// StartContinuous starts a session with no planned end: it runs day after
// day (daily loss state, reports and account limits roll over per
// exchange date) until it is stopped (D-046).
func (e *Engine) StartContinuous(ctx context.Context, name string) (Session, error) {
	return e.start(ctx, name, ContinuousDays)
}

func (e *Engine) start(ctx context.Context, name string, days int) (Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session != nil {
		return Session{}, errors.New("a simulation session is already active")
	}
	now := e.m.Now().UTC()
	s := Session{ID: newID("sim_"), Name: name, Status: StatusRunning, StartingCapital: e.cfg.StartingCapital,
		DurationDays: days, Feed: string(e.m.Feed()), StartedAt: now,
		EndsAt: now.AddDate(0, 0, days), CreatedAt: now, Continuous: IsContinuous(days)}
	acct := broker.Account{ID: newID("acct_"), SessionID: s.ID, StartingCash: e.cfg.StartingCapital, Cash: e.cfg.StartingCapital}
	if err := e.store.CreateSession(ctx, s, acct); err != nil {
		return Session{}, err
	}
	if err := e.attach(s, acct.ID); err != nil {
		return Session{}, err
	}
	e.event(ctx, "session_started", "", "", false, "simulation started", map[string]any{
		"starting_capital_cents": s.StartingCapital, "ends_at": s.EndsAt, "limits": e.cfg.Limits})
	e.log.Info("simulation started", "session", s.ID, "ends_at", s.EndsAt)
	return s, nil
}

func (e *Engine) setStatus(ctx context.Context, st SessionStatus, note string) error {
	now := e.m.Now().UTC()
	var ended time.Time
	if st == StatusCompleted || st == StatusAborted {
		ended = now
	}
	if err := e.store.SetSessionStatus(ctx, e.session.ID, st, ended, note, now); err != nil {
		return err
	}
	e.session.Status, e.session.Notes = st, note
	if !ended.IsZero() {
		e.session.EndedAt = &ended
		e.session, e.b, e.acct = nil, nil, ""
	}
	return nil
}

// Pause stops new entries. Open positions are still managed (stops,
// targets, end-of-day exits).
func (e *Engine) Pause(ctx context.Context, reason string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return ErrNoSession
	}
	e.event(ctx, "session_paused", "", "", true, reason, nil)
	return e.setStatus(ctx, StatusPaused, reason)
}

// Resume re-enables entries.
func (e *Engine) Resume(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return ErrNoSession
	}
	if problems, err := e.reconcile(ctx); err != nil {
		return err
	} else if len(problems) > 0 {
		return fmt.Errorf("cannot resume: book does not reconcile: %v", problems)
	}
	e.event(ctx, "session_resumed", "", "", false, "entries re-enabled", nil)
	return e.setStatus(ctx, StatusRunning, "")
}

// EmergencyStop pauses the session, cancels every working order and
// closes every position at market (if the market is open; otherwise at
// the next open, by the overnight rule).
func (e *Engine) EmergencyStop(ctx context.Context, reason string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return ErrNoSession
	}
	e.event(ctx, "emergency_stop", "", "", true, reason, nil)
	if err := e.setStatus(ctx, StatusPaused, emergencyNote+reason); err != nil {
		return err
	}
	e.cancelOpen(ctx, "emergency stop", func(broker.Order) bool { return true })
	return e.flatten(ctx, "emergency", true)
}

// StopStrategy is an emergency stop for the strategy alone: stocks bought by
// hand stay (a weekly or drop-from-peak loss limit was reached, D-072).
func (e *Engine) StopStrategy(ctx context.Context, reason string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return ErrNoSession
	}
	e.event(ctx, "emergency_stop", "", "", true, reason, nil)
	if !e.emergency() { // one already pressed still has to sell everything
		if err := e.setStatus(ctx, StatusPaused, "strategy stopped: "+reason); err != nil {
			return err
		}
	}
	e.cancelOpen(ctx, "strategy stopped", func(o broker.Order) bool { return !manualOrder(o) })
	return e.flatten(ctx, "emergency", false)
}

// Stop ends the session early. It requires a flat book.
func (e *Engine) Stop(ctx context.Context, reason string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return ErrNoSession
	}
	ps, err := e.b.Positions(ctx)
	if err != nil {
		return err
	}
	if len(ps) > 0 {
		return errors.New("positions are still open: use emergency stop first")
	}
	e.cancelOpen(ctx, "session stopped", func(broker.Order) bool { return true })
	// Reports read the result from the last snapshot.
	if err := e.snapshot(ctx, e.m.Now(), true); err != nil {
		return err
	}
	e.event(ctx, "session_aborted", "", "", false, reason, nil)
	return e.setStatus(ctx, StatusAborted, reason)
}

// SignalOutcome reports what the engine did with a signal.
type SignalOutcome struct {
	Status   string         `json:"status"` // order_submitted, rejected_risk, order_rejected, ignored
	Reason   string         `json:"reason"`
	Order    *broker.Order  `json:"order,omitempty"`
	Decision *risk.Decision `json:"decision,omitempty"`
}

// HandleSignal acts on a new strategy signal. aiAllowed/aiReason is the
// AI gate verdict (always allowed when AI is off or advisory).
func (e *Engine) HandleSignal(ctx context.Context, sig strategy.Signal, aiAllowed bool, aiReason string) SignalOutcome {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return SignalOutcome{Status: "ignored", Reason: "no active simulation session"}
	}
	switch sig.Action {
	case strategy.ActionEnterLong:
		return e.enter(ctx, sig, aiAllowed, aiReason)
	case strategy.ActionExitLong:
		ps, err := e.b.Positions(ctx)
		if err != nil {
			return SignalOutcome{Status: "error", Reason: err.Error()}
		}
		for _, p := range ps {
			if p.Symbol == sig.Symbol {
				if e.isManual(ctx, p) {
					return SignalOutcome{Status: "ignored", Reason: sig.Symbol + " was bought by hand"}
				}
				// A strategy only exits positions it opened: with several
				// strategies enabled, one's exit rule must not close another's
				// trade (stops, targets and end-of-day still apply to all).
				if owner := e.positionStrategy(ctx, p); owner != "" && sig.StrategyID != "" && owner != sig.StrategyID {
					return SignalOutcome{Status: "ignored", Reason: "position in " + sig.Symbol + " was opened by strategy " + owner}
				}
				o, err := e.exit(ctx, p, "strategy_exit", 0)
				if err != nil {
					return SignalOutcome{Status: "error", Reason: err.Error()}
				}
				if o == nil {
					return SignalOutcome{Status: "ignored", Reason: "exit already working"}
				}
				return SignalOutcome{Status: "order_submitted", Reason: "strategy exit", Order: o}
			}
		}
		return SignalOutcome{Status: "ignored", Reason: "no position in " + sig.Symbol}
	}
	return SignalOutcome{Status: "ignored", Reason: "not a trade signal"}
}

// positionStrategy returns the ID of the strategy whose signal opened p
// ("" if unknown).
func (e *Engine) positionStrategy(ctx context.Context, p broker.Position) string {
	orders, err := e.b.Orders(ctx, broker.OrderFilter{Symbol: p.Symbol})
	if err != nil {
		return ""
	}
	for _, o := range orders {
		if o.ID == p.EntryOrderID {
			return strategy.IDFromSignalUID(o.SignalUID)
		}
	}
	return ""
}

// limitsFor is the risk limits for an entry in symbol.
func (e *Engine) limitsFor(symbol string) risk.Limits {
	l := e.cfg.Limits
	if e.cfg.WholeSharesOnly != nil && e.cfg.WholeSharesOnly(symbol) {
		l.FractionalShares = false
	}
	return l
}

func (e *Engine) enter(ctx context.Context, sig strategy.Signal, aiAllowed bool, aiReason string) SignalOutcome {
	if e.cfg.RealMoney {
		for _, id := range []string{sig.StrategyID, strategy.IDFromSignalUID(sig.UID)} {
			if _, ok := strategy.Retired(id); ok {
				reason := "retired_strategy: " + id + " is retired and never trades real money"
				e.event(ctx, "entry_rejected", sig.Symbol, sig.UID, true, reason, nil)
				return SignalOutcome{Status: "rejected_risk", Reason: reason}
			}
		}
	}
	st, openBuys, err := e.entryState(ctx, sig.Symbol)
	if err != nil {
		return SignalOutcome{Status: "error", Reason: err.Error()}
	}
	q, usable, issue := e.pricer.Quote(ctx, sig.Symbol)
	req := risk.EntryRequest{Symbol: sig.Symbol, SignalTime: sig.GeneratedAt, Stop: sig.Stop, Ask: q.Ask,
		QuoteUsable: usable, QuoteIssue: issue, AIAllowed: aiAllowed, AIReason: aiReason}
	if usable {
		req.EstPrice = e.b.EstimateBuy(q)
	}
	if e.cfg.EntryFilter != nil {
		req.Gates = e.cfg.EntryFilter(ctx, sig.Symbol, st.Now)
	}
	req.Gates = append(req.Gates, e.protectionGates(ctx, sig.Symbol, st.Now)...)
	d := e.limitsFor(sig.Symbol).CheckEntry(st, req)
	if !d.Allowed {
		e.event(ctx, "entry_rejected", sig.Symbol, sig.UID, true, d.Reason, map[string]any{"checks": d.Checks})
		return SignalOutcome{Status: "rejected_risk", Reason: d.Reason, Decision: &d}
	}
	e.guard(ctx, &d, GuardRequest{AccountID: e.acct, Symbol: sig.Symbol, Qty: d.Qty, EstPrice: d.EstPrice,
		EstCost: d.EstCost, Quote: q, QuoteOK: usable, Now: st.Now, OpenBuys: openBuys})
	if !d.Allowed {
		e.event(ctx, "entry_rejected", sig.Symbol, sig.UID, true, d.Reason, map[string]any{"checks": d.Checks})
		return SignalOutcome{Status: "rejected_risk", Reason: d.Reason, Decision: &d}
	}
	o, err := e.b.SubmitOrder(ctx, broker.OrderRequest{
		ClientOrderID: "entry|" + sig.UID, Symbol: sig.Symbol, Side: broker.Buy, Type: broker.Market, Qty: d.Qty,
		Intent: broker.IntentEntry, Reason: "signal", SignalUID: sig.UID,
		Stop: money.Down(sig.Stop), Target: money.Up(sig.Target),
	})
	if err != nil {
		return SignalOutcome{Status: "error", Reason: err.Error(), Decision: &d}
	}
	if o.Status == broker.StatusRejected {
		e.event(ctx, "order_rejected", sig.Symbol, sig.UID, true, o.RejectReason, map[string]any{"order_id": o.ID})
		return SignalOutcome{Status: "order_rejected", Reason: o.RejectReason, Order: &o, Decision: &d}
	}
	e.log.Info("entry", "symbol", o.Symbol, "qty", o.Qty, "filled", o.FilledQty, "price", o.AvgFillPrice.String())
	// Keep the passed checks too, so every trade's journal can show why the
	// risk engine allowed it (non-blocking, informational).
	e.event(ctx, "entry_accepted", sig.Symbol, sig.UID, false, d.Reason, map[string]any{"checks": d.Checks, "order_id": o.ID,
		"planned_risk_cents": d.PlannedRisk, "est_cost_cents": d.EstCost, "size_scale": d.SizeScale})
	e.lastSnapshot = time.Time{} // snapshot after a fill
	return SignalOutcome{Status: "order_submitted", Reason: d.Reason, Order: &o, Decision: &d}
}

// ExchangeDayStart is midnight New York time for now's exchange date.
func ExchangeDayStart(now time.Time) time.Time { return exchangeDayStart(now) }

// Equity is the strategy's marked equity in the active account (ok=false without an
// active session).
func (e *Engine) Equity(ctx context.Context) (accountID string, equity money.Cents, ok bool, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return "", 0, false, nil
	}
	v, err := e.value(ctx)
	if err != nil {
		return "", 0, false, err
	}
	return e.acct, v.Equity, true, nil
}

// exchangeDayStart is midnight New York time for now's exchange date.
func exchangeDayStart(now time.Time) time.Time {
	y, m, d := now.In(market.Exchange).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, market.Exchange)
}

// Valuation is the marked book. Its amounts are the strategy's alone, as if
// nothing was ever bought by hand; Positions lists those stocks too (D-072).
type Valuation struct {
	Cash           money.Cents    `json:"cash_cents"`
	PositionsValue money.Cents    `json:"positions_value_cents"`
	Equity         money.Cents    `json:"equity_cents"`
	Unrealized     money.Cents    `json:"unrealized_pnl_cents"`
	Realized       money.Cents    `json:"realized_pnl_cents"`
	Positions      []PositionView `json:"positions"`
}

// PositionView is a position marked to market (at the bid: what a sale
// would get before slippage).
type PositionView struct {
	broker.Position
	Mark        float64     `json:"mark"`
	MarkSource  string      `json:"mark_source"`
	MarketValue money.Cents `json:"market_value_cents"`
	Unrealized  money.Cents `json:"unrealized_pnl_cents"`
	Manual      bool        `json:"manual,omitempty"` // bought by hand

	bid, ask float64 // stops and targets use the bid, not Mark; ask is 0 without a real quote
}

const (
	// maxSureSpread is the widest spread, as a share of the bid, at which the
	// bid alone may trigger a stop or value a position.
	maxSureSpread = 0.005
	// maxMarkAge is the oldest bar close that may value a position instead.
	maxMarkAge = 15 * time.Minute
)

func wideQuote(bid, ask float64) bool { return bid > 0 && (ask-bid)/bid > maxSureSpread }

// realQuote reports a price quoted by an exchange. A backtest makes its quotes
// from bars and a usual spread, so a wide one there is never a far-away bid.
func (e *Engine) realQuote(px sim.Price) bool {
	_, modelled := e.m.(Spreader)
	return px.Source == "quote" && !modelled
}

// doubtfulBid reports a bid that is no proof the price fell to the stop: the
// spread is wide and the ask is still above the stop. One exchange's quote
// (IEX) often shows a far-away bid while trades go on near the ask. The lows
// of completed bars and the stop resting at the broker still guard the
// position (D-083).
func doubtfulBid(pv PositionView, stop money.Cents) bool {
	return wideQuote(pv.bid, pv.ask) && pv.ask > stop.Dollars()
}

// fairMark is what a share is worth for the valuation and the loss limits:
// the bid, or on a wide quote the last bar's close kept between bid and ask.
func (e *Engine) fairMark(ctx context.Context, symbol string, px sim.Price) (float64, string) {
	if !e.realQuote(px) || !wideQuote(px.Bid, px.Ask) {
		return px.Bid, px.Source
	}
	now := e.m.Now()
	bars, err := e.m.StoredBars(ctx, symbol, e.cfg.Timeframe, now.Add(-24*time.Hour), now)
	if err != nil {
		return px.Bid, px.Source
	}
	for i := len(bars) - 1; i >= 0; i-- {
		if b := bars[i]; market.IsComplete(b, now) && b.Close > 0 {
			if now.Sub(b.End()) > maxMarkAge {
				break
			}
			return min(max(b.Close, px.Bid), px.Ask), "bar_fallback"
		}
	}
	return px.Bid, px.Source
}

func (e *Engine) value(ctx context.Context) (Valuation, error) {
	acct, err := e.b.Account(ctx)
	if err != nil {
		return Valuation{}, err
	}
	ps, err := e.b.Positions(ctx)
	if err != nil {
		return Valuation{}, err
	}
	byHand, err := e.store.ManualRealized(ctx, e.acct)
	if err != nil {
		return Valuation{}, err
	}
	v := Valuation{Cash: acct.Cash, Realized: acct.Realized, Positions: []PositionView{}}
	for _, p := range ps {
		pv := PositionView{Position: p, Manual: e.isManual(ctx, p)}
		if px, err := e.pricer.Price(ctx, p.Symbol); err == nil {
			pv.bid = px.Bid
			pv.Mark, pv.MarkSource = e.fairMark(ctx, p.Symbol, px)
			pv.MarketValue = money.ValueDown(money.Down(pv.Mark), p.Qty)
			if e.realQuote(px) {
				pv.ask = px.Ask
			}
		} else {
			pv.MarkSource, pv.MarketValue = "cost", p.CostBasis // no price: mark at cost, flagged
		}
		pv.Unrealized = pv.MarketValue - p.CostBasis
		v.Positions = append(v.Positions, pv)
		if pv.Manual {
			byHand += p.Realized
			v.Cash += p.CostBasis // the money that bought it was not the strategy's
			continue
		}
		v.PositionsValue += pv.MarketValue
		v.Unrealized += pv.Unrealized
	}
	v.Cash -= byHand
	v.Realized -= byHand
	v.Equity = v.Cash + v.PositionsValue
	return v, nil
}

func (e *Engine) riskState(ctx context.Context, symbol string) (risk.State, []OpenBuy, error) {
	now := e.m.Now()
	open, err := e.isOpen(ctx)
	if err != nil {
		open = false
	}
	v, err := e.value(ctx)
	if err != nil {
		return risk.State{}, nil, err
	}
	day, dayPnL, err := e.day(ctx, v, now)
	if err != nil {
		return risk.State{}, nil, err
	}
	trades, err := e.store.CountEntriesSince(ctx, e.acct, exchangeDayStart(now))
	if err != nil {
		return risk.State{}, nil, err
	}
	orders, err := e.b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if err != nil {
		return risk.State{}, nil, err
	}
	st := risk.State{Now: now, SessionRunning: e.session.Status == StatusRunning && now.Before(e.session.EndsAt),
		Halted: day.Halted, HaltReason: day.HaltReason, MarketOpen: open, Cash: v.Cash,
		TradesToday: trades, DayPnL: dayPnL}
	var buys []OpenBuy
	// Stocks bought by hand use none of the strategy's slots or money, but one
	// symbol is only ever held once.
	taken := map[string]bool{} // symbols held or being bought
	for _, p := range v.Positions {
		taken[p.Symbol] = true
		if p.Symbol == symbol {
			st.HasPosition = true
		}
		if !p.Manual {
			st.OpenPositions++
			st.Exposure += money.Max(p.MarketValue, p.CostBasis)
		}
	}
	for _, o := range orders {
		if o.Symbol == symbol {
			st.HasOpenOrder = true
		}
		if o.Side == broker.Buy {
			manual := manualOrder(o)
			if !manual && !taken[o.Symbol] { // a pending buy will be a position
				taken[o.Symbol] = true
				st.OpenPositions++
			}
			px := o.LimitPrice
			if px == 0 {
				if q, err := e.pricer.Price(ctx, o.Symbol); err == nil {
					px = e.b.EstimateBuy(q)
				}
			}
			cost := money.ValueUp(px, o.Remaining())
			if !manual {
				st.ReservedCash += cost
				st.Exposure += cost
			}
			buys = append(buys, OpenBuy{Symbol: o.Symbol, Cost: cost, SubmittedAt: o.CreatedAt})
		}
	}
	return st, buys, nil
}

// exit submits a market sell for the whole position unless a sell is
// already working. worst caps the execution base price (stops).
func (e *Engine) exit(ctx context.Context, p broker.Position, reason string, worst money.Cents) (*broker.Order, error) {
	open, err := e.b.Orders(ctx, broker.OrderFilter{Symbol: p.Symbol, OpenOnly: true})
	if err != nil {
		return nil, err
	}
	for _, o := range open {
		if o.Side == broker.Sell {
			return nil, nil
		}
	}
	o, err := e.b.SubmitOrder(ctx, broker.OrderRequest{
		ClientOrderID: fmt.Sprintf("exit|%s|%s|%d", p.EntryOrderID, reason, e.m.Now().UnixNano()),
		Symbol:        p.Symbol, Side: broker.Sell, Type: broker.Market, Qty: p.Qty, Intent: broker.IntentExit,
		Reason: reason, WorstPrice: worst,
	})
	if err != nil {
		return nil, err
	}
	if o.Status == broker.StatusRejected {
		e.event(ctx, "exit_rejected", p.Symbol, "", true, o.RejectReason, map[string]any{"order_id": o.ID, "reason": reason})
	} else {
		e.log.Info("exit", "symbol", p.Symbol, "reason", reason, "filled", o.FilledQty, "price", o.AvgFillPrice.String())
		e.lastSnapshot = time.Time{}
	}
	return &o, nil
}

// flatten sells every position, or only the strategy's.
func (e *Engine) flatten(ctx context.Context, reason string, manual bool) error {
	ps, err := e.b.Positions(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range ps {
		if !manual && e.isManual(ctx, p) {
			continue
		}
		if _, err := e.exit(ctx, p, reason, 0); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) cancelOpen(ctx context.Context, reason string, match func(broker.Order) bool) {
	open, err := e.b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if err != nil {
		e.log.Error("list open orders", "err", err)
		return
	}
	for _, o := range open {
		if match(o) {
			if _, err := e.b.CancelOrder(ctx, o.ID, reason); err != nil && !errors.Is(err, broker.ErrFinal) {
				e.log.Error("cancel order", "order", o.ID, "err", err)
			}
		}
	}
}

// Tick runs one management cycle. Call it after every market data sync.
// ProcessOrders books order progress from the broker now (called when
// the broker's stream reports an update). It does nothing outside market
// hours or without a session; Tick does the rest of the work.
func (e *Engine) ProcessOrders(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return nil
	}
	cal, err := e.m.CachedCalendar(ctx)
	if err != nil {
		return err
	}
	if !cal.IsOpen(e.m.Now()) {
		return nil
	}
	return e.b.Process(ctx)
}

func (e *Engine) Tick(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return nil
	}
	now := e.m.Now()
	cal, err := e.m.CachedCalendar(ctx)
	if err != nil {
		return err
	}
	sess, open := cal.SessionAt(now)
	ending := !now.Before(e.session.EndsAt)

	if open {
		if err := e.b.Process(ctx); err != nil {
			e.log.Error("process orders", "err", err)
		}
		e.cancelOpen(ctx, "entry order expired", func(o broker.Order) bool {
			return o.Intent == broker.IntentEntry && now.Sub(o.CreatedAt) > e.cfg.EntryOrderTTL
		})
		if ending {
			e.cancelOpen(ctx, "session ended", func(o broker.Order) bool { return o.Intent == broker.IntentEntry })
		}
		if err := e.manage(ctx, sess, now, ending); err != nil {
			e.log.Error("manage positions", "err", err)
		}
	}
	if ending {
		ps, err := e.b.Positions(ctx)
		if err != nil {
			return err
		}
		os, err := e.b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
		if err != nil {
			return err
		}
		if len(ps) == 0 && len(os) == 0 {
			if err := e.snapshot(ctx, now, true); err != nil {
				return err
			}
			e.event(ctx, "session_completed", "", "", false, "simulation period ended", nil)
			e.log.Info("simulation completed", "session", e.session.ID)
			return e.setStatus(ctx, StatusCompleted, "simulation period ended")
		}
	}
	return e.snapshot(ctx, now, false)
}

// manage applies the daily loss rule and exits for every position.
func (e *Engine) manage(ctx context.Context, sess market.Session, now time.Time, ending bool) error {
	v, err := e.value(ctx)
	if err != nil {
		return err
	}
	date := market.ExchangeDate(now)
	day, dayPnL, err := e.day(ctx, v, now)
	if err != nil {
		return err
	}
	if !day.Halted && e.cfg.Limits.DailyLossBreached(dayPnL) {
		reason := fmt.Sprintf("daily loss %s reached the %s limit", dayPnL, e.cfg.Limits.DailyLossLimit)
		if err := e.store.HaltDay(ctx, e.acct, date, reason, now); err != nil {
			return err
		}
		day.Halted = true
		e.event(ctx, "daily_loss_halt", "", "", true, reason+": no new entries today, closing all positions",
			map[string]any{"start_equity_cents": day.StartEquity, "equity_cents": day.StartEquity + dayPnL})
		e.log.Warn("daily loss limit reached: halting and flattening", "day_pnl", dayPnL.String())
		e.cancelOpen(ctx, "daily loss halt", func(o broker.Order) bool { return o.Intent == broker.IntentEntry && !manualOrder(o) })
	}
	toClose := now.Add(time.Duration(e.cfg.EODExitMinutes) * time.Minute)
	var errs []error
	for _, pv := range v.Positions {
		p := pv.Position
		reason, worst := "", money.Cents(0)
		switch {
		case pv.Manual:
			if e.emergency() { // it was pressed while the market was closed
				reason = "emergency"
			}
		case day.Halted:
			reason = "daily_loss"
		case ending:
			reason = "session_end"
		case market.ExchangeDate(p.OpenedAt) != date:
			reason = "overnight_carry"
		case !toClose.Before(sess.Close):
			reason = "end_of_day"
		default:
			if reason, worst = e.stopOrTarget(ctx, p, pv, now); reason == "" {
				var err error
				if reason, err = e.raiseStop(ctx, p, pv, now); err != nil {
					errs = append(errs, err)
				}
			}
		}
		if reason == "" {
			continue
		}
		if _, err := e.exit(ctx, p, reason, worst); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// stopOrTarget checks the stop against the bid and against the low of any
// complete bar that started after entry (a stop touched between polls),
// and the target against the bid. A doubtful bid does not count for the stop.
func (e *Engine) stopOrTarget(ctx context.Context, p broker.Position, pv PositionView, now time.Time) (string, money.Cents) {
	bid := money.Down(pv.bid) // 0 without a price
	if p.Stop > 0 {
		if bid > 0 && bid <= p.Stop && !doubtfulBid(pv, p.Stop) {
			return e.stopReason(ctx, p), p.Stop
		}
		bars, err := e.m.StoredBars(ctx, p.Symbol, e.cfg.Timeframe, p.OpenedAt, now)
		if err == nil {
			for _, b := range bars {
				if b.Start.Before(p.OpenedAt) || !market.IsComplete(b, now) {
					continue
				}
				if low := money.Down(b.Low); low <= p.Stop {
					if stop, reason := e.stopDuring(ctx, p, b); low <= stop {
						return reason, stop
					}
				}
			}
		}
	}
	if p.Target > 0 && bid > 0 && bid >= p.Target {
		return "target", 0
	}
	return "", 0
}

func (e *Engine) snapshot(ctx context.Context, now time.Time, force bool) error {
	if !force && !e.lastSnapshot.IsZero() && now.Sub(e.lastSnapshot) < e.cfg.SnapshotEvery {
		return nil
	}
	v, err := e.value(ctx)
	if err != nil {
		return err
	}
	if err := e.store.SaveSnapshot(ctx, Snapshot{AccountID: e.acct, TakenAt: now.UTC(), Cash: v.Cash,
		PositionsValue: v.PositionsValue, Equity: v.Equity, Realized: v.Realized, Unrealized: v.Unrealized,
		OpenPositions: own(v.Positions)}); err != nil {
		return err
	}
	e.lastSnapshot = now
	return nil
}

func (e *Engine) event(ctx context.Context, kind, symbol, signalUID string, blocking bool, msg string, details map[string]any) {
	ev := RiskEvent{AccountID: e.acct, OccurredAt: e.m.Now().UTC(), Kind: kind, Symbol: symbol, SignalUID: signalUID,
		Blocking: blocking, Message: msg}
	if e.session != nil {
		ev.SessionID = e.session.ID
	}
	if details != nil {
		b, _ := json.Marshal(details)
		ev.Details = b
	}
	if err := e.store.RecordRiskEvent(context.WithoutCancel(ctx), ev); err != nil {
		e.log.Error("record risk event", "kind", kind, "err", err)
	}
}

// View is the current simulation state for the API and dashboard.
type View struct {
	Session     *Session        `json:"session"`
	Account     *broker.Account `json:"account,omitempty"`
	Valuation   *Valuation      `json:"valuation,omitempty"`
	Day         *DailyState     `json:"day,omitempty"`
	DayPnL      money.Cents     `json:"day_pnl_cents"` // the strategy's (see Engine.day)
	TradesToday int             `json:"trades_today"`
	OpenOrders  int             `json:"open_orders"`
	MarketOpen  bool            `json:"market_open"`
	Limits      risk.Limits     `json:"limits"`
	Execution   ExecutionView   `json:"execution"`
	Feed        string          `json:"feed"`
}

// ExecutionView documents the execution assumptions in use.
type ExecutionView struct {
	SlippageBps       float64 `json:"slippage_bps"`
	MinSlippageCents  int64   `json:"min_slippage_cents"`
	CommissionCents   int64   `json:"commission_cents"`
	SellFeeBps        float64 `json:"sell_fee_bps"`
	PartialFills      bool    `json:"partial_fills"`
	FallbackSpreadBps float64 `json:"fallback_spread_bps"`
	EODExitMinutes    int     `json:"eod_exit_minutes"`
}

// Status returns the current state. With no active session it returns the
// most recent finished session, if any.
func (e *Engine) Status(ctx context.Context) (View, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.ExecutionConfig()
	fb := e.cfg.FallbackSpreadBps
	if fb == 0 {
		fb = 20
	}
	v := View{Limits: e.cfg.Limits, Feed: string(e.m.Feed()), Execution: ExecutionView{
		SlippageBps: x.SlippageBps, MinSlippageCents: int64(x.MinSlippageCents), CommissionCents: int64(x.CommissionCents),
		SellFeeBps: x.SellFeeBps, PartialFills: x.PartialFills, FallbackSpreadBps: fb, EODExitMinutes: e.cfg.EODExitMinutes}}
	v.MarketOpen, _ = e.isOpen(ctx)
	if e.session == nil {
		s, ok, err := e.store.LatestSession(ctx)
		if err != nil {
			return v, err
		}
		if ok {
			v.Session = &s
			if a, err := e.store.AccountForSession(ctx, s.ID); err == nil {
				v.Account = &a
			}
		}
		return v, nil
	}
	s := *e.session
	v.Session = &s
	acct, err := e.b.Account(ctx)
	if err != nil {
		return v, err
	}
	v.Account = &acct
	val, err := e.value(ctx)
	if err != nil {
		return v, err
	}
	v.Valuation = &val
	now := e.m.Now()
	day, dayPnL, err := e.day(ctx, val, now)
	if err != nil {
		return v, err
	}
	v.Day, v.DayPnL = &day, dayPnL
	if v.TradesToday, err = e.store.CountEntriesSince(ctx, e.acct, exchangeDayStart(now)); err != nil {
		return v, err
	}
	os, err := e.b.Orders(ctx, broker.OrderFilter{OpenOnly: true})
	if err != nil {
		return v, err
	}
	v.OpenOrders = len(os)
	return v, nil
}

// AccountID returns the active account id ("" if none). With no active
// session it falls back to the latest session's account so history stays
// viewable.
func (e *Engine) AccountID(ctx context.Context) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.acct != "" {
		return e.acct
	}
	s, ok, err := e.store.LatestSession(ctx)
	if err != nil || !ok {
		return ""
	}
	a, err := e.store.AccountForSession(ctx, s.ID)
	if err != nil {
		return ""
	}
	return a.ID
}

// SessionID returns the active (or latest) session id.
func (e *Engine) SessionID(ctx context.Context) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session != nil {
		return e.session.ID
	}
	s, ok, _ := e.store.LatestSession(ctx)
	if !ok {
		return ""
	}
	return s.ID
}

// Store exposes the store for read-only API queries.
func (e *Engine) Store() Store { return e.store }

// Orders lists the account's orders.
func (e *Engine) Orders(ctx context.Context, f broker.OrderFilter) ([]broker.Order, error) {
	acct := e.AccountID(ctx)
	if acct == "" {
		return []broker.Order{}, nil
	}
	var out []broker.Order
	err := e.store.InTx(ctx, func(tx sim.Tx) (err error) { out, err = tx.Orders(ctx, acct, f); return })
	return out, err
}

// OpenSymbols lists the symbols with open positions in the active session
// (nil when no session is running). Market data must keep flowing for them
// so stops and targets are managed even after they leave the watchlist.
func (e *Engine) OpenSymbols(ctx context.Context) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil || e.b == nil {
		return nil
	}
	ps, err := e.b.Positions(ctx)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		if p.Qty > 0 {
			out = append(out, p.Symbol)
		}
	}
	return out
}
