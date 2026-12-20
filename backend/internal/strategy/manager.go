package strategy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// ParamStore persists strategy registrations, parameters and whether each
// strategy is enabled.
type ParamStore interface {
	EnsureStrategy(ctx context.Context, st Strategy, defaults map[string]json.RawMessage) error
	Params(ctx context.Context, id string) (map[string]json.RawMessage, error)
	SetParams(ctx context.Context, id string, values map[string]json.RawMessage) error
	// Enabled returns the stored enabled flag of every registered strategy.
	Enabled(ctx context.Context) (map[string]bool, error)
	SetEnabled(ctx context.Context, id string, on bool) error
}

// ErrLastEnabled is returned when disabling would leave no strategy enabled.
var ErrLastEnabled = errors.New("at least one strategy must stay enabled")

// kind describes one built-in strategy: how to build it from stored JSON
// parameters, its defaults, and whether it is enabled on first registration.
type kind struct {
	id       string
	defaults any
	enabled  bool // default when first registered
	fromJSON func(map[string]json.RawMessage) (Strategy, error)
}

// kinds lists the built-in strategies in their fixed evaluation order.
// Momentum is the original strategy and is enabled by default; the
// opening-range breakout is available but off until enabled.
var kinds = []kind{
	{id: MomentumID, defaults: DefaultMomentumParams(), enabled: true,
		fromJSON: func(m map[string]json.RawMessage) (Strategy, error) {
			p, err := MomentumParamsFromJSON(m)
			if err != nil {
				return nil, err
			}
			return NewMomentum(p)
		}},
	{id: ORBID, defaults: DefaultORBParams(), enabled: false,
		fromJSON: func(m map[string]json.RawMessage) (Strategy, error) {
			p, err := ORBParamsFromJSON(m)
			if err != nil {
				return nil, err
			}
			return NewORB(p)
		}},
}

func kindOf(id string) (kind, bool) {
	for _, k := range kinds {
		if k.id == id {
			return k, true
		}
	}
	return kind{}, false
}

// Manager owns the built-in strategies, their stored parameters and which
// of them are enabled.
type Manager struct {
	store   ParamStore
	mu      sync.RWMutex
	all     []Strategy // in kinds order
	enabled map[string]bool
}

// NewManager registers every built-in strategy (inserting default
// parameters that are missing; a newly registered strategy gets its default
// enabled flag) and loads the stored parameters.
func NewManager(ctx context.Context, store ParamStore) (*Manager, error) {
	known, err := store.Enabled(ctx)
	if err != nil {
		return nil, fmt.Errorf("load strategies: %w", err)
	}
	m := &Manager{store: store, enabled: map[string]bool{}}
	for _, k := range kinds {
		def, err := k.fromJSON(nil)
		if err != nil {
			return nil, err
		}
		if err := store.EnsureStrategy(ctx, def, ParamsToJSON(k.defaults)); err != nil {
			return nil, fmt.Errorf("register strategy %s: %w", k.id, err)
		}
		on, ok := known[k.id]
		if !ok {
			on = k.enabled
			if err := store.SetEnabled(ctx, k.id, on); err != nil {
				return nil, err
			}
		}
		stored, err := store.Params(ctx, k.id)
		if err != nil {
			return nil, err
		}
		st, err := k.fromJSON(stored)
		if err != nil {
			return nil, fmt.Errorf("stored %s parameters are invalid: %w", k.id, err)
		}
		m.all = append(m.all, st)
		m.enabled[k.id] = on
	}
	if len(m.enabledLocked()) == 0 { // never run with nothing enabled
		m.enabled[MomentumID] = true
		if err := store.SetEnabled(ctx, MomentumID, true); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// Current returns the first enabled strategy (kept for single-strategy
// callers).
func (m *Manager) Current() Strategy {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enabledLocked()[0]
}

// All returns every built-in strategy in evaluation order.
func (m *Manager) All() []Strategy {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.all)
}

// Enabled returns the enabled strategies in evaluation order (never empty).
func (m *Manager) Enabled() []Strategy {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enabledLocked()
}

func (m *Manager) enabledLocked() []Strategy {
	var out []Strategy
	for _, s := range m.all {
		if m.enabled[s.ID()] {
			out = append(out, s)
		}
	}
	return out
}

// IsEnabled reports whether a strategy is enabled.
func (m *Manager) IsEnabled(id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enabled[id]
}

// Get returns a strategy by ID.
func (m *Manager) Get(id string) (Strategy, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.all {
		if s.ID() == id {
			return s, true
		}
	}
	return nil, false
}

// Select returns the strategies with the given IDs in evaluation order.
// An empty list selects the enabled strategies.
func (m *Manager) Select(ids []string) ([]Strategy, error) {
	if len(ids) == 0 {
		return m.Enabled(), nil
	}
	for _, id := range ids {
		if _, ok := kindOf(id); !ok {
			return nil, fmt.Errorf("unknown strategy %q", id)
		}
	}
	var out []Strategy
	for _, s := range m.All() {
		if slices.Contains(ids, s.ID()) {
			out = append(out, s)
		}
	}
	return out, nil
}

// Defaults returns the default parameters of the first enabled strategy.
//
// Deprecated: use DefaultsFor.
func (m *Manager) Defaults() any { return m.DefaultsFor(m.Current().ID()) }

// DefaultsFor returns a strategy's default parameters (nil if unknown).
func (m *Manager) DefaultsFor(id string) any {
	if k, ok := kindOf(id); ok {
		return k.defaults
	}
	return nil
}

// SetEnabled turns a strategy on or off. The last enabled strategy cannot
// be turned off.
func (m *Manager) SetEnabled(ctx context.Context, id string, on bool) (Strategy, error) {
	if _, ok := kindOf(id); !ok {
		return nil, fmt.Errorf("unknown strategy %q", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !on && m.enabled[id] && len(m.enabledLocked()) == 1 {
		return nil, ErrLastEnabled
	}
	if err := m.store.SetEnabled(ctx, id, on); err != nil {
		return nil, err
	}
	m.enabled[id] = on
	for _, s := range m.all {
		if s.ID() == id {
			return s, nil
		}
	}
	return nil, fmt.Errorf("unknown strategy %q", id)
}

// UpdateParams validates a partial update, stores it and activates it.
func (m *Manager) UpdateParams(ctx context.Context, id string, changes map[string]json.RawMessage) (Strategy, error) {
	k, ok := kindOf(id)
	if !ok {
		return nil, fmt.Errorf("unknown strategy %q", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := slices.IndexFunc(m.all, func(s Strategy) bool { return s.ID() == id })
	merged := ParamsToJSON(m.all[idx].Params())
	for key, v := range changes {
		merged[key] = v
	}
	st, err := k.fromJSON(merged)
	if err != nil {
		return nil, err
	}
	if err := m.store.SetParams(ctx, id, changes); err != nil {
		return nil, err
	}
	m.all[idx] = st
	return st, nil
}

// IDFromSignalUID returns the strategy ID a signal UID was generated by
// (the UID's first field), or "" if it does not look like a signal UID.
func IDFromSignalUID(uid string) string {
	for i := 0; i < len(uid); i++ {
		if uid[i] == '|' {
			return uid[:i]
		}
	}
	return ""
}

// Build constructs a built-in strategy from a parameter set without
// touching any Manager (missing keys take the defaults). The autopilot uses
// it to replay candidate parameters; it validates exactly like UpdateParams.
func Build(id string, params map[string]json.RawMessage) (Strategy, error) {
	k, ok := kindOf(id)
	if !ok {
		return nil, fmt.Errorf("unknown strategy %q", id)
	}
	return k.fromJSON(params)
}
