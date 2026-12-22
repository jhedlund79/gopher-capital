// Package live is the lock on real-money trading (DECISIONS.md D-057).
//
// The live Alpaca client (alpacapaper.NewLiveClient) can only reach
// api.alpaca.markets. This package decides whether an order may actually
// go there:
//
//   - The app wires the live broker only with TRADING_MODE=live and
//     LIVE_TRADING_ENABLED=true (config validates them together).
//   - LIVE_DRY_RUN=true (the default) sends nothing: every order is logged,
//     audited and recorded as rejected "dry run: not sent".
//   - With dry run off, entries need Jason to arm live trading with a typed
//     phrase that states the money limits, while every readiness item is met
//     and no tripwire (kill switch, reconciliation halt, loss limit) is set.
//   - The kill switch, a loss limit, a reconciliation halt, or raising
//     a limit disarms. Exits (sells) and cancels
//     are never blocked: disarming must not trap a position.
//   - Money at risk (cost basis of live positions plus open buys plus the
//     new order) may never exceed its limit. The strategy and the stocks the
//     owner buys by hand (D-072) each have their own, set on the Real money page.
//     Raising one disarms.
//
// Nothing in the app arms itself: no setting, autopilot change, AI output
// or restart. Only the bearer-token API call with the exact phrase does.
package live

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
)

// KeyState is the settings key holding the arming state, KeyLimits the one
// holding the money limits.
const (
	KeyState  = "live.state"
	KeyLimits = "live.limits"
)

// Limits are the most real money that may be at risk: by the strategy, and in
// stocks the owner buys by hand. Neither uses up the other.
type Limits struct {
	Strategy money.Cents `json:"strategy_cents"`
	Manual   money.Cents `json:"manual_cents"`
}

// DefaultLimits are Jason's (2026-12-22).
var DefaultLimits = Limits{Strategy: 100_000, Manual: 100_000}

const maxLimit money.Cents = 10_000_000 // $100,000

// Validate checks the limits. Manual 0 means no purchases by hand.
func (l Limits) Validate() error {
	if l.Strategy < 100 || l.Strategy > maxLimit {
		return fmt.Errorf("the strategy's limit must be between $1 and %s", maxLimit)
	}
	if l.Manual < 0 || l.Manual > maxLimit {
		return fmt.Errorf("the limit for your own purchases must be between $0 and %s", maxLimit)
	}
	return nil
}

func (l Limits) of(manual bool) money.Cents {
	if manual {
		return l.Manual
	}
	return l.Strategy
}

// Errors.
var (
	ErrNotActive   = errors.New("live trading is not configured: set TRADING_MODE=live and LIVE_TRADING_ENABLED=true in .env and restart")
	ErrDryRun      = errors.New("LIVE_DRY_RUN=true: nothing can be sent, so there is nothing to arm; set LIVE_DRY_RUN=false in .env and restart first")
	ErrWrongPhrase = errors.New("the confirmation phrase does not match")
)

// Store persists state (the settings key/value table).
type Store interface {
	Settings(ctx context.Context) (map[string]string, error)
	PutSettings(ctx context.Context, kv map[string]string, now time.Time) error
}

// Remote is the live Alpaca account, read for the money limits.
type Remote interface {
	Positions(ctx context.Context) ([]alpacapaper.Position, error)
	OpenOrders(ctx context.Context) ([]alpacapaper.Order, error)
}

// Config is fixed at startup.
type Config struct {
	// Active: the live broker is wired in (TRADING_MODE=live and
	// LIVE_TRADING_ENABLED=true).
	Active bool
	// DryRun: log orders, send none (LIVE_DRY_RUN).
	DryRun bool
	// Limits apply until others are saved on the Real money page.
	Limits Limits
}

// State is the persisted arming state.
type State struct {
	Armed   bool       `json:"armed"`
	ArmedAt *time.Time `json:"armed_at,omitempty"`
	ArmedBy string     `json:"armed_by,omitempty"` // api | cli
	// CapCents and ManualCapCents are the limits the typed phrase named.
	CapCents       money.Cents `json:"cap_cents"`
	ManualCapCents money.Cents `json:"manual_cap_cents"`
	DisarmedAt     *time.Time  `json:"disarmed_at,omitempty"`
	// DisarmReason says why the last disarm happened.
	DisarmReason string `json:"disarm_reason,omitempty"`
	DisarmSource string `json:"disarm_source,omitempty"` // api | cli | auto | startup
	// Nonce matches the arming marker file written when Jason armed. A
	// restored or copied database carries an armed state without the
	// matching marker, so it disarms at startup.
	Nonce string `json:"nonce,omitempty"`
}

// DryRunOrder is an order dry-run mode logged instead of sending.
type DryRunOrder struct {
	At            time.Time `json:"at"`
	Symbol        string    `json:"symbol"`
	Side          string    `json:"side"`
	Type          string    `json:"type"`
	Qty           string    `json:"qty"`
	LimitPrice    string    `json:"limit_price,omitempty"`
	StopPrice     string    `json:"stop_price,omitempty"`
	ClientOrderID string    `json:"client_order_id"`
}

// Deps wires the manager.
type Deps struct {
	Store  Store
	Config Config
	// Remote reads the live account for the money limits (nil: cap checks
	// fail closed).
	Remote Remote
	// ManualSymbols are the stocks held or being bought by hand (nil: none).
	// It must not lock the engine.
	ManualSymbols func(ctx context.Context) (map[string]bool, error)
	// Blockers lists every unmet readiness requirement; arming needs none.
	Blockers func(ctx context.Context) ([]string, error)
	// Tripwires lists active stop conditions (kill switch engaged,
	// reconciliation halted, loss limit hit). Any of them disarms.
	Tripwires func(ctx context.Context) []string
	// Price is the ask, rounded up, used to value open market buys and
	// new orders for the money limits. Nil or an error fails closed.
	Price func(ctx context.Context, symbol string) (money.Cents, error)
	// MarkerPath is the arming marker file (outside the database, never
	// backed up). Arming writes a random nonce to it and to the state;
	// startup disarms unless both match. Required to arm.
	MarkerPath string
	Alert      func(ctx context.Context, kind, title, body string)
	Audit      func(ctx context.Context, action string, details map[string]any)
	Now        func() time.Time
}

// Manager holds the arming state.
type Manager struct {
	d      Deps
	lock   sync.Mutex // serializes changes to the arming state and the limits
	mu     sync.Mutex
	dryRun []DryRunOrder // newest last, at most maxDryRun
}

const maxDryRun = 100

// New loads the state. An armed state whose phrase named other limits than
// the current ones, or a live broker that is no longer configured, disarms.
func New(ctx context.Context, d Deps) (*Manager, error) {
	if d.Store == nil {
		return nil, errors.New("live: store required")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Alert == nil {
		d.Alert = func(context.Context, string, string, string) {}
	}
	if d.Audit == nil {
		d.Audit = func(context.Context, string, map[string]any) {}
	}
	if d.Tripwires == nil {
		d.Tripwires = func(context.Context) []string { return nil }
	}
	m := &Manager{d: d}
	st, err := m.State(ctx)
	if err != nil {
		return nil, err
	}
	if st.Armed {
		l, err := m.Limits(ctx)
		if err != nil {
			return nil, err
		}
		reason := ""
		switch {
		case !d.Config.Active:
			reason = "live trading is no longer configured"
		case st.limits() != l:
			reason = "the real-money limits changed; arm again with the new amounts"
		case !m.markerMatches(st):
			reason = "the arming record does not match this installation (database restored or copied?); arm again"
		}
		if reason != "" {
			if _, err := m.disarm(ctx, st, reason, "startup"); err != nil {
				return nil, err
			}
		}
	}
	return m, nil
}

func (m *Manager) markerMatches(st State) bool {
	if m.d.MarkerPath == "" || st.Nonce == "" {
		return false
	}
	b, err := os.ReadFile(m.d.MarkerPath)
	return err == nil && strings.TrimSpace(string(b)) == st.Nonce
}

// Config returns the startup configuration.
func (m *Manager) Config() Config { return m.d.Config }

// Phrase is what Jason must type to arm. It names both limits.
func Phrase(l Limits) string {
	return fmt.Sprintf("ARM LIVE TRADING WITH %s AND %s FOR MY OWN BUYS", l.Strategy, l.Manual)
}

func (st State) limits() Limits { return Limits{Strategy: st.CapCents, Manual: st.ManualCapCents} }

// Limits reads the money limits in force. Ones that cannot be read are an
// error: entries fail closed.
func (m *Manager) Limits(ctx context.Context) (Limits, error) {
	kv, err := m.d.Store.Settings(ctx)
	if err != nil {
		return Limits{}, err
	}
	l := m.d.Config.Limits
	if raw := kv[KeyLimits]; raw != "" {
		l = Limits{}
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			return Limits{}, fmt.Errorf("live: limits unreadable: %w", err)
		}
	}
	if err := l.Validate(); err != nil {
		return Limits{}, fmt.Errorf("live: limits: %w", err)
	}
	return l, nil
}

// SetLimits saves new money limits. Raising one while armed disarms first:
// the phrase Jason typed named lower amounts. Lowering applies at once and
// stays armed. What is already held is never sold.
func (m *Manager) SetLimits(ctx context.Context, l Limits, source string) error {
	if err := l.Validate(); err != nil {
		return err
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	st, err := m.State(ctx)
	if err != nil {
		return err
	}
	old, oldErr := m.Limits(ctx) // unreadable ones are replaced, disarmed
	if oldErr == nil && l == old {
		return nil
	}
	kv := map[string]string{}
	b, _ := json.Marshal(l)
	kv[KeyLimits] = string(b)
	if st.Armed {
		if oldErr != nil || l.Strategy > st.CapCents || l.Manual > st.ManualCapCents {
			if _, err := m.disarm(ctx, st, "a real-money limit was raised; arm again with the new amounts", source); err != nil {
				return err
			}
		} else {
			st.CapCents, st.ManualCapCents = l.Strategy, l.Manual
			b, _ := json.Marshal(st)
			kv[KeyState] = string(b)
		}
	}
	if err := m.d.Store.PutSettings(ctx, kv, m.d.Now().UTC()); err != nil {
		return err
	}
	m.d.Audit(ctx, "live_limits", map[string]any{"source": source, "from_strategy_cents": int64(old.Strategy), "from_manual_cents": int64(old.Manual),
		"strategy_cents": int64(l.Strategy), "manual_cents": int64(l.Manual)})
	if m.d.Config.Active {
		m.d.Alert(ctx, "live", "Real-money limits changed", fmt.Sprintf("The strategy may use up to %s and your own purchases up to %s.", l.Strategy, l.Manual))
	}
	return nil
}

// State reads the arming state from the database (so a disarm made from
// the terminal is seen at once).
func (m *Manager) State(ctx context.Context) (State, error) {
	kv, err := m.d.Store.Settings(ctx)
	if err != nil {
		return State{}, err
	}
	var st State
	if raw := kv[KeyState]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return State{}, fmt.Errorf("live: state unreadable: %w", err)
		}
	}
	return st, nil
}

func (m *Manager) save(ctx context.Context, st State) error {
	b, _ := json.Marshal(st)
	return m.d.Store.PutSettings(ctx, map[string]string{KeyState: string(b)}, m.d.Now().UTC())
}

// Arm checks every precondition and arms live trading.
func (m *Manager) Arm(ctx context.Context, phrase, source string) (State, error) {
	if !m.d.Config.Active {
		return State{}, ErrNotActive
	}
	if m.d.Config.DryRun {
		return State{}, ErrDryRun
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	l, err := m.Limits(ctx)
	if err != nil {
		return State{}, fmt.Errorf("cannot arm: %w", err)
	}
	if strings.Join(strings.Fields(phrase), " ") != Phrase(l) {
		return State{}, fmt.Errorf("%w: type exactly %q", ErrWrongPhrase, Phrase(l))
	}
	if t := m.d.Tripwires(ctx); len(t) > 0 {
		return State{}, fmt.Errorf("cannot arm: %s", strings.Join(t, "; "))
	}
	if m.d.Blockers == nil {
		return State{}, errors.New("cannot arm: readiness checklist unavailable")
	}
	b, err := m.d.Blockers(ctx)
	if err != nil {
		return State{}, fmt.Errorf("cannot arm: readiness checklist: %w", err)
	}
	if len(b) > 0 {
		return State{}, fmt.Errorf("cannot arm: %d readiness requirement(s) not met: %s", len(b), strings.Join(b, "; "))
	}
	if m.d.MarkerPath == "" {
		return State{}, errors.New("cannot arm: no arming marker path configured")
	}
	now := m.d.Now().UTC()
	st, err := m.State(ctx)
	if err != nil {
		return State{}, err
	}
	var nb [16]byte
	if _, err := rand.Read(nb[:]); err != nil {
		return State{}, err
	}
	nonce := hex.EncodeToString(nb[:])
	if err := os.WriteFile(m.d.MarkerPath, []byte(nonce+"\n"), 0o600); err != nil {
		return State{}, fmt.Errorf("cannot arm: writing the arming marker: %w", err)
	}
	st.Armed, st.ArmedAt, st.ArmedBy, st.CapCents, st.ManualCapCents, st.Nonce = true, &now, source, l.Strategy, l.Manual, nonce
	if err := m.save(ctx, st); err != nil {
		_ = os.Remove(m.d.MarkerPath)
		return State{}, err
	}
	m.d.Audit(ctx, "live_armed", map[string]any{"source": source, "cap_cents": int64(l.Strategy), "manual_cap_cents": int64(l.Manual)})
	m.d.Alert(ctx, "live", "Live trading ARMED", fmt.Sprintf("Real-money entries are allowed: up to %s by the strategy and %s in your own purchases. Disarm with `make disarm-live` or the kill switch.", l.Strategy, l.Manual))
	return st, nil
}

// Disarm stops new real-money entries. Exits keep working.
func (m *Manager) Disarm(ctx context.Context, reason, source string) (State, error) {
	m.lock.Lock()
	defer m.lock.Unlock()
	st, err := m.State(ctx)
	if err != nil {
		return State{}, err
	}
	if !st.Armed {
		return st, nil
	}
	if reason == "" {
		reason = "disarmed by Jason"
	}
	return m.disarm(ctx, st, reason, source)
}

func (m *Manager) disarm(ctx context.Context, st State, reason, source string) (State, error) {
	now := m.d.Now().UTC()
	st.Armed, st.DisarmedAt, st.DisarmReason, st.DisarmSource, st.Nonce = false, &now, reason, source, ""
	if m.d.MarkerPath != "" {
		_ = os.Remove(m.d.MarkerPath) // even if saving fails, startup will not find a match
	}
	if err := m.save(ctx, st); err != nil {
		return State{}, err
	}
	m.d.Audit(ctx, "live_disarmed", map[string]any{"source": source, "reason": reason})
	m.d.Alert(ctx, "live", "Live trading disarmed", reason+". New real-money entries are blocked; exits still work.")
	return st, nil
}

// Check disarms when a tripwire is set. The app calls it every minute; the
// gate and the guard also refuse entries at once.
func (m *Manager) Check(ctx context.Context) (State, error) {
	st, err := m.State(ctx)
	if err != nil || !st.Armed {
		return st, err
	}
	if t := m.d.Tripwires(ctx); len(t) > 0 {
		return m.Disarm(ctx, strings.Join(t, "; "), "auto")
	}
	return st, nil
}

// entryAllowed reports whether a real-money entry may be sent now, and
// disarms on a tripwire.
func (m *Manager) entryAllowed(ctx context.Context) (bool, string) {
	if !m.d.Config.Active {
		return false, "live trading is not configured"
	}
	st, err := m.Check(ctx)
	if err != nil {
		return false, fmt.Sprintf("live state unreadable (fail closed): %v", err)
	}
	if !st.Armed {
		why := "live trading is not armed"
		if st.DisarmReason != "" {
			why += " (last disarm: " + st.DisarmReason + ")"
		}
		return false, why
	}
	if l, err := m.Limits(ctx); err != nil {
		return false, fmt.Sprintf("%v (fail closed)", err)
	} else if l.Strategy > st.CapCents || l.Manual > st.ManualCapCents {
		return false, "the real-money limits are higher than the ones armed; arm again"
	}
	return true, "armed since " + st.ArmedAt.Format(time.RFC3339)
}

// Exposure is the money at risk in the live account, apart for the strategy
// and for stocks bought by hand (as Limits): the cost basis of
// every position plus the unfilled part of open buy orders, valued at
// their limit price or, for a market order, at that symbol's current ask.
// A price that cannot be read is an error (fail closed).
func (m *Manager) Exposure(ctx context.Context) (Limits, error) {
	if m.d.Remote == nil {
		return Limits{}, errors.New("live account not connected")
	}
	manual, err := m.manualSymbols(ctx)
	if err != nil {
		return Limits{}, err
	}
	var total Limits
	add := func(symbol string, c money.Cents) {
		if manual[symbol] {
			total.Manual += c
		} else {
			total.Strategy += c
		}
	}
	ps, err := m.d.Remote.Positions(ctx)
	if err != nil {
		return Limits{}, err
	}
	for _, p := range ps {
		cb := p.CostBasis.Cents()
		if cb < 0 {
			cb = -cb
		}
		add(p.Symbol, cb)
	}
	os, err := m.d.Remote.OpenOrders(ctx)
	if err != nil {
		return Limits{}, err
	}
	for _, o := range os {
		if o.Side != "buy" {
			continue
		}
		qty, err := alpacapaper.ParseShares(o.Qty)
		if err != nil {
			return Limits{}, fmt.Errorf("open order %s: %w", o.ID, err)
		}
		filled, _ := alpacapaper.ParseShares(o.FilledQty)
		qty -= filled // the filled part is already in the positions
		if qty <= 0 {
			continue
		}
		px, err := m.orderPrice(ctx, o.Symbol, o.LimitPrice)
		if err != nil {
			return Limits{}, fmt.Errorf("open buy %s %s: %w", o.Symbol, o.ID, err)
		}
		add(o.Symbol, money.ValueUp(px, qty))
	}
	return total, nil
}

func (m *Manager) manualSymbols(ctx context.Context) (map[string]bool, error) {
	if m.d.ManualSymbols == nil {
		return nil, nil
	}
	return m.d.ManualSymbols(ctx)
}

// orderPrice is a limit price when given, else the symbol's ask.
func (m *Manager) orderPrice(ctx context.Context, symbol string, limit *string) (money.Cents, error) {
	if limit != nil && *limit != "" {
		return alpacapaper.ParsePrice(*limit, true)
	}
	if m.d.Price == nil {
		return 0, errors.New("no price source for a market order")
	}
	px, err := m.d.Price(ctx, symbol)
	if err != nil {
		return 0, fmt.Errorf("no price for %s: %w", symbol, err)
	}
	if px <= 0 {
		return 0, fmt.Errorf("no price for %s", symbol)
	}
	return px, nil
}

// capCheck reports whether adding cost keeps the money at risk within the
// limit of whoever buys.
func (m *Manager) capCheck(ctx context.Context, cost money.Cents, manual bool) (bool, string) {
	l, err := m.Limits(ctx)
	if err != nil {
		return false, fmt.Sprintf("%v (fail closed)", err)
	}
	exp, err := m.Exposure(ctx)
	if err != nil {
		return false, fmt.Sprintf("live exposure unreadable (fail closed): %v", err)
	}
	who := map[bool]string{true: "your own purchases", false: "the strategy"}[manual]
	return exp.of(manual)+cost <= l.of(manual), fmt.Sprintf("%s in use + this order %s, limit %s for %s (Settings)", exp.of(manual), cost, l.of(manual), who)
}

// GuardChecks are the live pre-trade checks for a sized entry (added to
// the safeguards' Guard). They are blocking; errors fail closed.
func (m *Manager) GuardChecks(ctx context.Context, estCost money.Cents, manual bool) []risk.Check {
	if !m.d.Config.Active {
		return nil
	}
	var out []risk.Check
	add := func(name string, ok bool, format string, a ...any) {
		out = append(out, risk.Check{Name: name, Passed: ok, Blocking: true, Detail: fmt.Sprintf(format, a...)})
	}
	if m.d.Config.DryRun {
		add("live_armed", true, "dry run: the order is logged, never sent")
	} else {
		ok, why := m.entryAllowed(ctx)
		add("live_armed", ok, "%s", why)
	}
	ok, why := m.capCheck(ctx, estCost, manual)
	add("live_capital_cap", ok, "%s", why)
	return out
}

func (m *Manager) recordDryRun(ctx context.Context, r alpacapaper.OrderRequest) {
	o := DryRunOrder{At: m.d.Now().UTC(), Symbol: r.Symbol, Side: r.Side, Type: r.Type, Qty: r.Qty,
		LimitPrice: r.LimitPrice, StopPrice: r.StopPrice, ClientOrderID: r.ClientOrderID}
	m.mu.Lock()
	m.dryRun = append(m.dryRun, o)
	if len(m.dryRun) > maxDryRun {
		m.dryRun = m.dryRun[len(m.dryRun)-maxDryRun:]
	}
	m.mu.Unlock()
	m.d.Audit(ctx, "live_dry_run_order", map[string]any{"symbol": o.Symbol, "side": o.Side, "type": o.Type, "qty": o.Qty,
		"limit_price": o.LimitPrice, "stop_price": o.StopPrice, "client_order_id": o.ClientOrderID})
}

// DryRunOrders returns the logged dry-run orders, newest first (since the
// last restart; the audit log keeps them all).
func (m *Manager) DryRunOrders() []DryRunOrder {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]DryRunOrder, len(m.dryRun))
	for i, o := range m.dryRun {
		out[len(m.dryRun)-1-i] = o
	}
	return out
}

// View is the dashboard view.
type View struct {
	Active        bool          `json:"active"`
	DryRun        bool          `json:"dry_run"`
	Host          string        `json:"host"`
	State         State         `json:"state"`
	Limits        Limits        `json:"limits"`
	Exposure      *Limits       `json:"exposure,omitempty"`
	ExposureError string        `json:"exposure_error,omitempty"`
	Phrase        string        `json:"phrase"`
	CanArm        bool          `json:"can_arm"`
	Blockers      []string      `json:"blockers"`
	Tripwires     []string      `json:"tripwires"`
	DryRunOrders  []DryRunOrder `json:"dry_run_orders"`
}

// Status builds the dashboard view. It changes nothing.
func (m *Manager) Status(ctx context.Context) (View, error) {
	st, err := m.State(ctx)
	if err != nil {
		return View{}, err
	}
	l, err := m.Limits(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Active: m.d.Config.Active, DryRun: m.d.Config.DryRun, Host: alpacapaper.LiveHost, State: st,
		Limits: l, Phrase: Phrase(l), Blockers: []string{}, Tripwires: []string{}, DryRunOrders: m.DryRunOrders()}
	if !v.Active {
		v.Blockers = append(v.Blockers, "TRADING_MODE=live and LIVE_TRADING_ENABLED=true are not both set")
		return v, nil
	}
	if e, err := m.Exposure(ctx); err != nil {
		v.ExposureError = err.Error()
	} else {
		v.Exposure = &e
	}
	if t := m.d.Tripwires(ctx); len(t) > 0 {
		v.Tripwires = t
	}
	if m.d.Config.DryRun {
		v.Blockers = append(v.Blockers, "LIVE_DRY_RUN=true (orders are logged, not sent)")
	}
	if m.d.Blockers != nil {
		b, err := m.d.Blockers(ctx)
		if err != nil {
			v.Blockers = append(v.Blockers, "readiness checklist: "+err.Error())
		}
		v.Blockers = append(v.Blockers, b...)
	}
	v.CanArm = !st.Armed && len(v.Blockers) == 0 && len(v.Tripwires) == 0
	return v, nil
}
