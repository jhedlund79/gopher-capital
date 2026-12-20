package strategy

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

// ParamStore persists strategy registrations and parameters.
type ParamStore interface {
	EnsureStrategy(ctx context.Context, st Strategy, defaults map[string]json.RawMessage) error
	Params(ctx context.Context, id string) (map[string]json.RawMessage, error)
	SetParams(ctx context.Context, id string, values map[string]json.RawMessage) error
}

// Manager owns the active momentum strategy and its stored parameters.
type Manager struct {
	store ParamStore
	mu    sync.RWMutex
	cur   *Momentum
}

// NewManager registers the momentum strategy (inserting default parameters
// that are missing) and loads the stored parameters.
func NewManager(ctx context.Context, store ParamStore) (*Manager, error) {
	def, _ := NewMomentum(DefaultMomentumParams())
	if err := store.EnsureStrategy(ctx, def, ParamsToJSON(DefaultMomentumParams())); err != nil {
		return nil, fmt.Errorf("register strategy: %w", err)
	}
	stored, err := store.Params(ctx, MomentumID)
	if err != nil {
		return nil, err
	}
	p, err := MomentumParamsFromJSON(stored)
	if err != nil {
		return nil, fmt.Errorf("stored momentum parameters are invalid: %w", err)
	}
	m, _ := NewMomentum(p)
	return &Manager{store: store, cur: m}, nil
}

// Current returns the active strategy.
func (m *Manager) Current() Strategy {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cur
}

// Defaults returns the default parameters.
func (m *Manager) Defaults() any { return DefaultMomentumParams() }

// UpdateParams validates a partial update, stores it and activates it.
func (m *Manager) UpdateParams(ctx context.Context, id string, changes map[string]json.RawMessage) (Strategy, error) {
	if id != MomentumID {
		return nil, fmt.Errorf("unknown strategy %q", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	merged := ParamsToJSON(m.cur.p)
	for k, v := range changes {
		merged[k] = v
	}
	p, err := MomentumParamsFromJSON(merged)
	if err != nil {
		return nil, err
	}
	if err := m.store.SetParams(ctx, id, changes); err != nil {
		return nil, err
	}
	m.cur, _ = NewMomentum(p)
	return m.cur, nil
}
