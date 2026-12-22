// Package settings holds the configuration that can be changed from the
// dashboard while the app runs: the symbol universe, risk limits, the local
// AI configuration and alerts. Values start from .env and may be
// overridden; overrides are stored in application_settings and survive
// restarts. Live trading is NOT a setting and can never be enabled here.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
	"github.com/jhedlund79/microtrader-ai/backend/internal/screener"
)

// Risk is the editable subset of risk.Limits (integer cents).
type Risk struct {
	MaxOpenPositions      int         `json:"max_open_positions"`
	MaxExposureCents      money.Cents `json:"max_exposure_cents"`
	MaxPositionValueCents money.Cents `json:"max_position_value_cents"`
	RiskPerTradeMinCents  money.Cents `json:"risk_per_trade_min_cents"`
	RiskPerTradeMaxCents  money.Cents `json:"risk_per_trade_max_cents"`
	DailyLossLimitCents   money.Cents `json:"daily_loss_limit_cents"`
	MaxTradesPerDay       int         `json:"max_trades_per_day"`
}

// RiskFrom extracts the editable part of limits.
func RiskFrom(l risk.Limits) Risk {
	return Risk{MaxOpenPositions: l.MaxOpenPositions, MaxExposureCents: l.MaxExposure, MaxPositionValueCents: l.MaxPositionValue,
		RiskPerTradeMinCents: l.RiskPerTradeMin, RiskPerTradeMaxCents: l.RiskPerTradeMax, DailyLossLimitCents: l.DailyLossLimit,
		MaxTradesPerDay: l.MaxTradesPerDay}
}

// Apply overlays r on base (keeping fields that are not editable).
func (r Risk) Apply(base risk.Limits) risk.Limits {
	base.MaxOpenPositions, base.MaxExposure, base.MaxPositionValue = r.MaxOpenPositions, r.MaxExposureCents, r.MaxPositionValueCents
	base.RiskPerTradeMin, base.RiskPerTradeMax, base.DailyLossLimit = r.RiskPerTradeMinCents, r.RiskPerTradeMaxCents, r.DailyLossLimitCents
	base.MaxTradesPerDay = r.MaxTradesPerDay
	return base
}

// Protection is the optional trade protection (off by default).
type Protection struct {
	RisingStop          bool    `json:"rising_stop"`
	RisingStopStartR    float64 `json:"rising_stop_start_r"`
	RisingStopDistanceR float64 `json:"rising_stop_distance_r"`
	LimitSimilar        bool    `json:"limit_similar"`
	MaxCorrelation      float64 `json:"max_correlation"`
}

// ProtectionFrom extracts the protection part of limits.
func ProtectionFrom(l risk.Limits) Protection {
	return Protection{RisingStop: l.RisingStop, RisingStopStartR: l.RisingStopStartR, RisingStopDistanceR: l.RisingStopDistanceR,
		LimitSimilar: l.LimitSimilar, MaxCorrelation: l.MaxCorrelation}
}

// Apply overlays p on base.
func (p Protection) Apply(base risk.Limits) risk.Limits {
	base.RisingStop, base.RisingStopStartR, base.RisingStopDistanceR = p.RisingStop, p.RisingStopStartR, p.RisingStopDistanceR
	base.LimitSimilar, base.MaxCorrelation = p.LimitSimilar, p.MaxCorrelation
	return base
}

// orDefault fills in a section sent or saved without its numbers: both rules
// off, with the default numbers for switching them on later.
func (p Protection) orDefault() Protection {
	if p == (Protection{}) {
		return ProtectionFrom(risk.DefaultLimits())
	}
	return p
}

// validate checks every number, also those of a rule that is off, so
// switching it on later cannot fail.
func (p Protection) validate() error {
	if p == (Protection{}) {
		return nil // not configured: both rules off
	}
	p.RisingStop, p.LimitSimilar = true, true
	return p.Apply(risk.DefaultLimits()).Validate()
}

// Alerts configures notifications (see internal/alerts).
type Alerts struct {
	// Desktop shows macOS notifications on the computer running the server.
	Desktop bool `json:"desktop"`
	// NtfyTopic, when set, also sends a push to ntfy (https://ntfy.sh or a
	// self-hosted server) so alerts reach a phone. Off by default: it sends
	// alert text (never credentials) to that server.
	NtfyServer string `json:"ntfy_server"`
	NtfyTopic  string `json:"ntfy_topic"`
	// Events selects which kinds are sent (empty = all).
	Events []string `json:"events"`
}

// AlertEvents are the alert kinds the app can raise.
var AlertEvents = []string{"trade", "risk_halt", "emergency", "data_stale", "ai_down", "session", "daily_summary", "health", "autopilot", "monthly_report"}

// Values is the full editable configuration.
type Values struct {
	Symbols []string   `json:"symbols"`
	Risk    Risk       `json:"risk"`
	AI      ai.Runtime `json:"ai"`
	Alerts  Alerts     `json:"alerts"`
	// Screener configures the daily screener that adds extra symbols.
	Screener screener.Config `json:"screener"`
	// Protection holds the optional trade-protection rules.
	Protection Protection `json:"protection"`
}

// Sections names the independently overridable sections.
var Sections = []string{"symbols", "risk", "ai", "alerts", "screener", "protection"}

// Store persists overrides.
type Store interface {
	Settings(ctx context.Context) (map[string]string, error)
	PutSettings(ctx context.Context, kv map[string]string, now time.Time) error
	DeleteSettings(ctx context.Context, keys []string) error
}

// Bounds are hard limits the dashboard may not exceed.
type Bounds struct {
	// MaxExposure is the most that may ever be invested at once: the
	// starting capital (no leverage).
	MaxExposure money.Cents
	MaxSymbols  int
	// MaxUniverse caps watchlist + screener picks (data rate limits).
	MaxUniverse int
}

const keyPrefix = "settings."

var symbolRE = regexp.MustCompile(`^[A-Z][A-Z.]{0,9}$`)

// Validate checks all sections.
func (v Values) Validate(b Bounds) error {
	var errs []error
	if len(v.Symbols) == 0 {
		errs = append(errs, errors.New("symbols: at least one symbol is required"))
	}
	if b.MaxSymbols > 0 && len(v.Symbols) > b.MaxSymbols {
		errs = append(errs, fmt.Errorf("symbols: at most %d symbols", b.MaxSymbols))
	}
	seen := map[string]bool{}
	for _, s := range v.Symbols {
		if !symbolRE.MatchString(s) {
			errs = append(errs, fmt.Errorf("symbols: %q is not a valid ticker", s))
		}
		if seen[s] {
			errs = append(errs, fmt.Errorf("symbols: %s is listed twice", s))
		}
		seen[s] = true
	}
	if err := v.Risk.Apply(risk.DefaultLimits()).Validate(); err != nil {
		errs = append(errs, fmt.Errorf("risk: %w", err))
	}
	if err := v.Protection.validate(); err != nil {
		errs = append(errs, fmt.Errorf("protection: %w", err))
	}
	if b.MaxExposure > 0 && v.Risk.MaxExposureCents > b.MaxExposure {
		errs = append(errs, fmt.Errorf("risk: max exposure cannot exceed the starting capital %s (no leverage)", b.MaxExposure))
	}
	if v.Risk.DailyLossLimitCents > v.Risk.MaxExposureCents {
		errs = append(errs, errors.New("risk: daily loss limit cannot exceed max exposure"))
	}
	if v.Risk.MaxTradesPerDay > 50 || v.Risk.MaxOpenPositions > 20 {
		errs = append(errs, errors.New("risk: at most 50 trades per day and 20 open positions"))
	}
	if err := v.AI.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("ai: %w", err))
	}
	if t := v.Alerts.NtfyTopic; t != "" && !regexp.MustCompile(`^[A-Za-z0-9_-]{6,64}$`).MatchString(t) {
		errs = append(errs, errors.New("alerts: ntfy topic must be 6-64 letters, digits, - or _"))
	}
	if srv := v.Alerts.NtfyServer; srv != "" && !strings.HasPrefix(srv, "https://") && !strings.HasPrefix(srv, "http://127.0.0.1") && !strings.HasPrefix(srv, "http://localhost") {
		errs = append(errs, errors.New("alerts: ntfy server must use https (or be local)"))
	}
	for _, e := range v.Alerts.Events {
		if !slices.Contains(AlertEvents, e) {
			errs = append(errs, fmt.Errorf("alerts: unknown event %q", e))
		}
	}
	if err := v.Screener.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("screener: %w", err))
	}
	if b.MaxUniverse > 0 && v.Screener.Enabled && len(v.Symbols)+v.Screener.MaxPicks > b.MaxUniverse {
		errs = append(errs, fmt.Errorf("screener: watchlist plus screener picks cannot exceed %d symbols", b.MaxUniverse))
	}
	return errors.Join(errs...)
}

// Normalize upper-cases and trims symbols.
func (v *Values) Normalize() {
	out := make([]string, 0, len(v.Symbols))
	for _, s := range v.Symbols {
		if s = strings.ToUpper(strings.TrimSpace(s)); s != "" {
			out = append(out, s)
		}
	}
	v.Symbols = out
	var shadows []string
	for _, m := range v.AI.ShadowModels {
		if m = strings.TrimSpace(m); m != "" {
			shadows = append(shadows, m)
		}
	}
	v.AI.ShadowModels = shadows
	v.Alerts.NtfyServer = strings.TrimRight(strings.TrimSpace(v.Alerts.NtfyServer), "/")
	v.Alerts.NtfyTopic = strings.TrimSpace(v.Alerts.NtfyTopic)
	v.Screener.Normalize()
}

// Manager owns the current values.
type Manager struct {
	store    Store
	defaults Values
	bounds   Bounds
	now      func() time.Time

	mu         sync.RWMutex
	cur        Values
	overridden map[string]bool
	listeners  []func(old, cur Values)
}

// NewManager loads stored overrides on top of defaults. A stored section
// that no longer validates is ignored (the .env value is used) so a bad row
// can never stop the app from starting.
func NewManager(ctx context.Context, store Store, defaults Values, b Bounds) (*Manager, []string, error) {
	m := &Manager{store: store, defaults: defaults, bounds: b, now: time.Now, cur: defaults, overridden: map[string]bool{}}
	m.cur.Normalize()
	kv, err := store.Settings(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load settings: %w", err)
	}
	var warnings []string
	for _, sec := range Sections {
		raw, ok := kv[keyPrefix+sec]
		if !ok {
			continue
		}
		next := m.cur
		if err := decodeSection(&next, sec, raw); err != nil {
			warnings = append(warnings, fmt.Sprintf("ignored stored %s settings: %v", sec, err))
			continue
		}
		next.Normalize()
		if err := next.Validate(b); err != nil {
			warnings = append(warnings, fmt.Sprintf("ignored stored %s settings: %v", sec, err))
			continue
		}
		m.cur, m.overridden[sec] = next, true
	}
	return m, warnings, nil
}

func decodeSection(v *Values, sec, raw string) error {
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	switch sec {
	case "symbols":
		var s []string
		if err := d.Decode(&s); err != nil {
			return err
		}
		v.Symbols = s
	case "risk":
		var r Risk
		if err := d.Decode(&r); err != nil {
			return err
		}
		v.Risk = r
	case "ai":
		var r ai.Runtime
		if err := d.Decode(&r); err != nil {
			return err
		}
		v.AI = r
	case "alerts":
		var a Alerts
		if err := d.Decode(&a); err != nil {
			return err
		}
		v.Alerts = a
	case "screener":
		var c screener.Config
		if err := d.Decode(&c); err != nil {
			return err
		}
		v.Screener = c
	case "protection":
		var p Protection
		if err := d.Decode(&p); err != nil {
			return err
		}
		v.Protection = p.orDefault()
	default:
		return fmt.Errorf("unknown section %q", sec)
	}
	return nil
}

// OnChange registers a listener called (synchronously) after every change.
func (m *Manager) OnChange(fn func(old, cur Values)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listeners = append(m.listeners, fn)
}

// Get returns the current values.
func (m *Manager) Get() Values {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v := m.cur
	v.Symbols = slices.Clone(v.Symbols)
	v.Alerts.Events = slices.Clone(v.Alerts.Events)
	v.Screener.Sources = slices.Clone(v.Screener.Sources)
	v.Screener.Exclude = slices.Clone(v.Screener.Exclude)
	v.AI.ShadowModels = slices.Clone(v.AI.ShadowModels)
	return v
}

// Symbols returns the current universe.
func (m *Manager) Symbols() []string { return m.Get().Symbols }

// Defaults returns the .env values.
func (m *Manager) Defaults() Values { return m.defaults }

// Bounds returns the hard bounds.
func (m *Manager) Bounds() Bounds { return m.bounds }

// Overridden reports which sections differ from .env.
func (m *Manager) Overridden() map[string]bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]bool{}
	for _, s := range Sections {
		out[s] = m.overridden[s]
	}
	return out
}

// Patch is a partial update: nil sections are left unchanged.
type Patch struct {
	Symbols  []string         `json:"symbols,omitempty"`
	Risk     *Risk            `json:"risk,omitempty"`
	AI       *ai.Runtime      `json:"ai,omitempty"`
	Alerts   *Alerts          `json:"alerts,omitempty"`
	Screener *screener.Config `json:"screener,omitempty"`

	Protection *Protection `json:"protection,omitempty"`
}

// Update validates, persists and applies a patch. It returns the changed
// section names.
func (m *Manager) Update(ctx context.Context, p Patch) (Values, []string, error) {
	m.mu.Lock()
	next := m.cur
	var changed []string
	if p.Symbols != nil {
		next.Symbols, changed = p.Symbols, append(changed, "symbols")
	}
	if p.Risk != nil {
		next.Risk, changed = *p.Risk, append(changed, "risk")
	}
	if p.AI != nil {
		next.AI, changed = *p.AI, append(changed, "ai")
	}
	if p.Alerts != nil {
		next.Alerts, changed = *p.Alerts, append(changed, "alerts")
	}
	if p.Screener != nil {
		next.Screener, changed = *p.Screener, append(changed, "screener")
	}
	if p.Protection != nil {
		next.Protection, changed = p.Protection.orDefault(), append(changed, "protection")
	}
	if len(changed) == 0 {
		m.mu.Unlock()
		return m.Get(), nil, errors.New("nothing to update")
	}
	next.Normalize()
	if err := next.Validate(m.bounds); err != nil {
		m.mu.Unlock()
		return m.Get(), nil, err
	}
	kv := map[string]string{}
	for _, sec := range changed {
		var val any
		switch sec {
		case "symbols":
			val = next.Symbols
		case "risk":
			val = next.Risk
		case "ai":
			val = next.AI
		case "alerts":
			val = next.Alerts
		case "screener":
			val = next.Screener
		case "protection":
			val = next.Protection
		}
		b, _ := json.Marshal(val)
		kv[keyPrefix+sec] = string(b)
	}
	if err := m.store.PutSettings(ctx, kv, m.now()); err != nil {
		m.mu.Unlock()
		return m.Get(), nil, fmt.Errorf("save settings: %w", err)
	}
	old := m.cur
	m.cur = next
	for _, sec := range changed {
		m.overridden[sec] = true
	}
	ls := slices.Clone(m.listeners)
	m.mu.Unlock()
	for _, fn := range ls {
		fn(old, next)
	}
	return m.Get(), changed, nil
}

// Reset reverts sections to their .env values.
func (m *Manager) Reset(ctx context.Context, sections []string) (Values, error) {
	m.mu.Lock()
	next := m.cur
	var keys []string
	for _, sec := range sections {
		switch sec {
		case "symbols":
			next.Symbols = slices.Clone(m.defaults.Symbols)
		case "risk":
			next.Risk = m.defaults.Risk
		case "ai":
			next.AI = m.defaults.AI
		case "alerts":
			next.Alerts = m.defaults.Alerts
		case "screener":
			next.Screener = m.defaults.Screener
		case "protection":
			next.Protection = m.defaults.Protection
		default:
			m.mu.Unlock()
			return m.Get(), fmt.Errorf("unknown section %q", sec)
		}
		keys = append(keys, keyPrefix+sec)
	}
	next.Normalize()
	if err := m.store.DeleteSettings(ctx, keys); err != nil {
		m.mu.Unlock()
		return m.Get(), err
	}
	old := m.cur
	m.cur = next
	for _, sec := range sections {
		m.overridden[sec] = false
	}
	ls := slices.Clone(m.listeners)
	m.mu.Unlock()
	for _, fn := range ls {
		fn(old, next)
	}
	return m.Get(), nil
}
