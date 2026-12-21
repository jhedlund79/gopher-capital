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
//     phrase that states the capital cap, while every readiness item is met
//     and no tripwire (kill switch, reconciliation halt, loss limit) is set.
//   - The kill switch, a loss limit, a reconciliation halt, or a restart
//     with a different LIVE_MAX_CAPITAL disarms. Exits (sells) and cancels
//     are never blocked: disarming must not trap a position.
//   - Money at risk (cost basis of live positions plus open buys plus the
//     new order) may never exceed LIVE_MAX_CAPITAL.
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

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
)

// KeyState is the settings key holding the arming state.
const KeyState = "live.state"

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

// Remote is the live Alpaca account, read for the capital cap.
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
	// MaxCapital is LIVE_MAX_CAPITAL in cents.
	MaxCapital money.Cents
}

// State is the persisted arming state.
type State struct {
	Armed      bool        `json:"armed"`
	ArmedAt    *time.Time  `json:"armed_at,omitempty"`
	ArmedBy    string      `json:"armed_by,omitempty"` // api | cli
	CapCents   money.Cents `json:"cap_cents"`
	DisarmedAt *time.Time  `json:"disarmed_at,omitempty"`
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
	// Remote reads the live account for the capital cap (nil: cap checks
	// fail closed).
	Remote Remote
	// Blockers lists every unmet readiness requirement; arming needs none.
	Blockers func(ctx context.Context) ([]string, error)
	// Tripwires lists active stop conditions (kill switch engaged,
	// reconciliation halted, loss limit hit). Any of them disarms.
	Tripwires func(ctx context.Context) []string
	// Price is the ask, rounded up, used to value open market buys and
	// new orders for the capital cap. Nil or an error fails closed.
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
	mu     sync.Mutex
	dryRun []DryRunOrder // newest last, at most maxDryRun
}

const maxDryRun = 100

// New loads the state. An armed state whose cap differs from the current
// LIVE_MAX_CAPITAL, or a live broker that is no longer configured,
// disarms: the phrase Jason typed named a specific amount.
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
		reason := ""
		switch {
		case !d.Config.Active:
			reason = "live trading is no longer configured"
		case st.CapCents != d.Config.MaxCapital:
			reason = fmt.Sprintf("LIVE_MAX_CAPITAL changed from %s to %s; arm again with the new amount", st.CapCents, d.Config.MaxCapital)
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

// Phrase is what Jason must type to arm. It names the cap.
func (m *Manager) Phrase() string { return Phrase(m.d.Config.MaxCapital) }

// Phrase is the arming phrase for a cap.
func Phrase(c money.Cents) string { return "ARM LIVE TRADING WITH " + c.String() }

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
	if strings.Join(strings.Fields(phrase), " ") != m.Phrase() {
		return State{}, fmt.Errorf("%w: type exactly %q", ErrWrongPhrase, m.Phrase())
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
	st.Armed, st.ArmedAt, st.ArmedBy, st.CapCents, st.Nonce = true, &now, source, m.d.Config.MaxCapital, nonce
	if err := m.save(ctx, st); err != nil {
		_ = os.Remove(m.d.MarkerPath)
		return State{}, err
	}
	m.d.Audit(ctx, "live_armed", map[string]any{"source": source, "cap_cents": int64(st.CapCents)})
	m.d.Alert(ctx, "live", "Live trading ARMED", fmt.Sprintf("Real-money entries are allowed, up to %s at risk. Disarm with `make disarm-live` or the kill switch.", st.CapCents))
	return st, nil
}

// Disarm stops new real-money entries. Exits keep working.
func (m *Manager) Disarm(ctx context.Context, reason, source string) (State, error) {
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
		return m.disarm(ctx, st, strings.Join(t, "; "), "auto")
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
	return true, fmt.Sprintf("armed since %s, cap %s", st.ArmedAt.Format(time.RFC3339), st.CapCents)
}

// Exposure is the money at risk in the live account: the cost basis of
// every position plus the unfilled part of open buy orders, valued at
// their limit price or, for a market order, at that symbol's current ask.
// A price that cannot be read is an error (fail closed).
func (m *Manager) Exposure(ctx context.Context) (money.Cents, error) {
	if m.d.Remote == nil {
		return 0, errors.New("live account not connected")
	}
	ps, err := m.d.Remote.Positions(ctx)
	if err != nil {
		return 0, err
	}
	var total money.Cents
	for _, p := range ps {
		cb := p.CostBasis.Cents()
		if cb < 0 {
			cb = -cb
		}
		total += cb
	}
	os, err := m.d.Remote.OpenOrders(ctx)
	if err != nil {
		return 0, err
	}
	for _, o := range os {
		if o.Side != "buy" {
			continue
		}
		qty, err := alpacapaper.ParseShares(o.Qty)
		if err != nil {
			return 0, fmt.Errorf("open order %s: %w", o.ID, err)
		}
		filled, _ := alpacapaper.ParseShares(o.FilledQty)
		qty -= filled // the filled part is already in the positions
		if qty <= 0 {
			continue
		}
		px, err := m.orderPrice(ctx, o.Symbol, o.LimitPrice)
		if err != nil {
			return 0, fmt.Errorf("open buy %s %s: %w", o.Symbol, o.ID, err)
		}
		total += money.ValueUp(px, qty)
	}
	return total, nil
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

// capCheck reports whether adding cost keeps money at risk within the cap.
func (m *Manager) capCheck(ctx context.Context, cost money.Cents) (bool, string) {
	exp, err := m.Exposure(ctx)
	if err != nil {
		return false, fmt.Sprintf("live exposure unreadable (fail closed): %v", err)
	}
	c := m.d.Config.MaxCapital
	return exp+cost <= c, fmt.Sprintf("at risk %s + this order %s, cap %s (LIVE_MAX_CAPITAL)", exp, cost, c)
}

// GuardChecks are the live pre-trade checks for a sized entry (added to
// the safeguards' Guard). They are blocking; errors fail closed.
func (m *Manager) GuardChecks(ctx context.Context, estCost money.Cents) []risk.Check {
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
	ok, why := m.capCheck(ctx, estCost)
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
	Active          bool          `json:"active"`
	DryRun          bool          `json:"dry_run"`
	Host            string        `json:"host"`
	State           State         `json:"state"`
	MaxCapitalCents money.Cents   `json:"max_capital_cents"`
	ExposureCents   *money.Cents  `json:"exposure_cents,omitempty"`
	ExposureError   string        `json:"exposure_error,omitempty"`
	Phrase          string        `json:"phrase"`
	CanArm          bool          `json:"can_arm"`
	Blockers        []string      `json:"blockers"`
	Tripwires       []string      `json:"tripwires"`
	DryRunOrders    []DryRunOrder `json:"dry_run_orders"`
}

// Status builds the dashboard view. It changes nothing.
func (m *Manager) Status(ctx context.Context) (View, error) {
	st, err := m.State(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Active: m.d.Config.Active, DryRun: m.d.Config.DryRun, Host: alpacapaper.LiveHost, State: st,
		MaxCapitalCents: m.d.Config.MaxCapital, Phrase: m.Phrase(), Blockers: []string{}, Tripwires: []string{}, DryRunOrders: m.DryRunOrders()}
	if !v.Active {
		v.Blockers = append(v.Blockers, "TRADING_MODE=live and LIVE_TRADING_ENABLED=true are not both set")
		return v, nil
	}
	if e, err := m.Exposure(ctx); err != nil {
		v.ExposureError = err.Error()
	} else {
		v.ExposureCents = &e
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
