package strategy

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type memStore struct {
	enabled map[string]bool
	params  map[string]map[string]json.RawMessage
}

func newMemStore() *memStore {
	return &memStore{enabled: map[string]bool{}, params: map[string]map[string]json.RawMessage{}}
}
func (s *memStore) EnsureStrategy(_ context.Context, st Strategy, d map[string]json.RawMessage) error {
	if s.params[st.ID()] == nil {
		s.params[st.ID()] = d
	}
	if _, ok := s.enabled[st.ID()]; !ok {
		s.enabled[st.ID()] = true // like the SQL upsert default
	}
	return nil
}
func (s *memStore) Params(_ context.Context, id string) (map[string]json.RawMessage, error) {
	return s.params[id], nil
}
func (s *memStore) SetParams(context.Context, string, map[string]json.RawMessage) error { return nil }
func (s *memStore) Enabled(context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	for k, v := range s.enabled {
		out[k] = v
	}
	return out, nil
}
func (s *memStore) SetEnabled(_ context.Context, id string, on bool) error {
	s.enabled[id] = on
	return nil
}

type dynStrat struct{ *Momentum }

func (dynStrat) ID() string { return "rules-test-abc123" }

func TestDynamicRegistration(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	m, err := NewManager(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	mo, _ := NewMomentum(DefaultMomentumParams())
	d := dynStrat{mo}
	if err := m.Register(ctx, d, true); err != nil {
		t.Fatal(err)
	}
	if !m.IsEnabled(d.ID()) || len(m.All()) != 3 || m.All()[2].ID() != d.ID() {
		t.Fatalf("not registered: %v", m.IsEnabled(d.ID()))
	}
	if sel, err := m.Select([]string{d.ID()}); err != nil || len(sel) != 1 {
		t.Fatalf("select %v %v", sel, err)
	}
	// Disable momentum, so the rule strategy is the only one enabled.
	if _, err := m.SetEnabled(ctx, MomentumID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetEnabled(ctx, d.ID(), false); !errors.Is(err, ErrLastEnabled) {
		t.Fatalf("expected ErrLastEnabled, got %v", err)
	}
	if err := m.Register(ctx, d, false); err != nil { // re-register keeps the stored flag
		t.Fatal(err)
	}
	if !m.IsEnabled(d.ID()) || len(m.All()) != 3 {
		t.Fatal("re-register changed state")
	}
	if err := m.Unregister(ctx, d.ID()); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get(d.ID()); ok || store.enabled[d.ID()] || !m.IsEnabled(MomentumID) {
		t.Fatal("unregister did not remove it or left nothing enabled")
	}
	if _, err := m.Select([]string{d.ID()}); err == nil {
		t.Fatal("selected a removed strategy")
	}
	if err := m.Register(ctx, mo, true); err == nil {
		t.Fatal("registered over a built-in")
	}
	if err := m.Unregister(ctx, ORBID); err == nil {
		t.Fatal("removed a built-in")
	}
}
