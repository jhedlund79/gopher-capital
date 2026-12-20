package strategy

import (
	"context"
	"fmt"
	"slices"
)

// Dynamic strategies (for example compiled rule strategies from the AI
// strategy lab) are registered at runtime after the built-ins. They are
// enabled and disabled through the same SetEnabled path, are evaluated after
// the built-ins in registration order, and every entry they produce still
// goes through the same risk engine. They have no editable parameters:
// a changed rule set is a new strategy with a new ID.

// known reports whether id is a registered strategy (built-in or dynamic).
func (m *Manager) known(id string) bool {
	if _, ok := kindOf(id); ok {
		return true
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.ContainsFunc(m.all, func(s Strategy) bool { return s.ID() == id })
}

// Register adds (or replaces) a dynamic strategy. It is stored in the
// strategy table (so its signals can reference it); its enabled flag is the
// stored one if it was registered before, otherwise defaultEnabled.
func (m *Manager) Register(ctx context.Context, st Strategy, defaultEnabled bool) error {
	if _, builtin := kindOf(st.ID()); builtin {
		return fmt.Errorf("strategy %q is built in", st.ID())
	}
	known, err := m.store.Enabled(ctx)
	if err != nil {
		return err
	}
	if err := m.store.EnsureStrategy(ctx, st, ParamsToJSON(st.Params())); err != nil {
		return fmt.Errorf("register strategy %s: %w", st.ID(), err)
	}
	on, ok := known[st.ID()]
	if !ok {
		on = defaultEnabled
	}
	if err := m.store.SetEnabled(ctx, st.ID(), on); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(m.all, func(s Strategy) bool { return s.ID() == st.ID() }); i >= 0 {
		m.all[i] = st
	} else {
		m.all = append(m.all, st)
	}
	m.enabled[st.ID()] = on
	return nil
}

// Unregister disables and removes a dynamic strategy. Its stored row stays
// (past signals reference it). If it was the last enabled strategy, the
// momentum strategy is enabled so the system never runs with none.
func (m *Manager) Unregister(ctx context.Context, id string) error {
	if _, builtin := kindOf(id); builtin {
		return fmt.Errorf("strategy %q is built in and cannot be removed", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.all, func(s Strategy) bool { return s.ID() == id })
	if i < 0 {
		return nil
	}
	if err := m.store.SetEnabled(ctx, id, false); err != nil {
		return err
	}
	m.all = slices.Delete(m.all, i, i+1)
	delete(m.enabled, id)
	if len(m.enabledLocked()) == 0 {
		if err := m.store.SetEnabled(ctx, MomentumID, true); err != nil {
			return err
		}
		m.enabled[MomentumID] = true
	}
	return nil
}
