package settings

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/screener"
)

type memStore struct{ kv map[string]string }

func (m *memStore) Settings(context.Context) (map[string]string, error) { return m.kv, nil }
func (m *memStore) PutSettings(_ context.Context, kv map[string]string, _ time.Time) error {
	for k, v := range kv {
		m.kv[k] = v
	}
	return nil
}
func (m *memStore) DeleteSettings(_ context.Context, keys []string) error {
	for _, k := range keys {
		delete(m.kv, k)
	}
	return nil
}

func defaults() Values {
	return Values{Symbols: []string{"SPY", "AAPL"}, Risk: RiskFrom(risk.DefaultLimits()),
		AI: ai.Runtime{Mode: ai.ModeGate, Model: "qwen", MinConfidence: 0.6}}
}

func TestUpdatePersistAndReload(t *testing.T) {
	ctx := context.Background()
	st := &memStore{kv: map[string]string{}}
	b := Bounds{MaxExposure: 100000, MaxSymbols: 50}
	m, warn, err := NewManager(ctx, st, defaults(), b)
	if err != nil || len(warn) != 0 {
		t.Fatal(err, warn)
	}
	var seen []string
	m.OnChange(func(_, cur Values) { seen = cur.Symbols })
	if _, ch, err := m.Update(ctx, Patch{Symbols: []string{" msft", "nvda "}}); err != nil || len(ch) != 1 {
		t.Fatal(err, ch)
	}
	if strings.Join(seen, ",") != "MSFT,NVDA" {
		t.Errorf("listener got %v", seen)
	}
	m2, _, _ := NewManager(ctx, st, defaults(), b)
	if strings.Join(m2.Symbols(), ",") != "MSFT,NVDA" || !m2.Overridden()["symbols"] || m2.Overridden()["risk"] {
		t.Errorf("reload %v %v", m2.Symbols(), m2.Overridden())
	}
	if _, err := m2.Reset(ctx, []string{"symbols"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(m2.Symbols(), ",") != "SPY,AAPL" {
		t.Errorf("reset %v", m2.Symbols())
	}
}

func TestValidationRejectsUnsafe(t *testing.T) {
	ctx := context.Background()
	m, _, _ := NewManager(ctx, &memStore{kv: map[string]string{}}, defaults(), Bounds{MaxExposure: 100000, MaxSymbols: 3})
	r := m.Get().Risk
	r.MaxExposureCents = 200000 // leverage
	if _, _, err := m.Update(ctx, Patch{Risk: &r}); err == nil || !strings.Contains(err.Error(), "leverage") {
		t.Errorf("leverage accepted: %v", err)
	}
	if _, _, err := m.Update(ctx, Patch{Symbols: []string{"A", "B", "C", "D"}}); err == nil {
		t.Error("too many symbols accepted")
	}
	if _, _, err := m.Update(ctx, Patch{Symbols: []string{"AAPL; DROP"}}); err == nil {
		t.Error("bad ticker accepted")
	}
	if _, _, err := m.Update(ctx, Patch{AI: &ai.Runtime{Mode: "yolo"}}); err == nil {
		t.Error("bad AI mode accepted")
	}
	if _, _, err := m.Update(ctx, Patch{Alerts: &Alerts{NtfyServer: "http://evil.example", NtfyTopic: "abcdefg"}}); err == nil {
		t.Error("plain http ntfy accepted")
	}
}

func TestBadStoredRowIgnored(t *testing.T) {
	st := &memStore{kv: map[string]string{"settings.risk": `{"max_open_positions": -1}`, "settings.symbols": `["TSLA"]`}}
	m, warn, err := NewManager(context.Background(), st, defaults(), Bounds{MaxExposure: 100000})
	if err != nil || len(warn) != 1 || m.Get().Risk.MaxOpenPositions != 2 || m.Symbols()[0] != "TSLA" {
		t.Errorf("err=%v warn=%v risk=%+v sym=%v", err, warn, m.Get().Risk, m.Symbols())
	}
}

func TestScreenerSection(t *testing.T) {
	ctx := context.Background()
	st := &memStore{kv: map[string]string{}}
	d := defaults()
	d.Screener = screener.Defaults()
	m, _, err := NewManager(ctx, st, d, Bounds{MaxExposure: 100000, MaxSymbols: 50, MaxUniverse: 12})
	if err != nil {
		t.Fatal(err)
	}
	c := screener.Defaults()
	c.MaxPicks, c.Exclude = 8, []string{"tsla", "TSLA"}
	v, changed, err := m.Update(ctx, Patch{Screener: &c})
	if err != nil || len(changed) != 1 || changed[0] != "screener" || len(v.Screener.Exclude) != 1 || v.Screener.Exclude[0] != "TSLA" {
		t.Fatalf("update = %+v %v %v", v.Screener, changed, err)
	}
	if _, ok := st.kv["settings.screener"]; !ok {
		t.Error("screener not persisted")
	}
	c.MaxPicks = 11 // 2 pinned + 11 > 12
	if _, _, err := m.Update(ctx, Patch{Screener: &c}); err == nil || !strings.Contains(err.Error(), "cannot exceed 12") {
		t.Errorf("universe cap not enforced: %v", err)
	}
	if v, err := m.Reset(ctx, []string{"screener"}); err != nil || v.Screener.MaxPicks != 10 {
		t.Errorf("reset = %+v %v", v.Screener, err)
	}
}

func TestProtectionSection(t *testing.T) {
	ctx := context.Background()
	st := &memStore{kv: map[string]string{}}
	d := defaults()
	d.Protection = ProtectionFrom(risk.DefaultLimits())
	if d.Protection.RisingStop || d.Protection.LimitSimilar {
		t.Fatal("protection rules must be off by default")
	}
	b := Bounds{MaxExposure: 100000, MaxSymbols: 50}
	m, _, err := NewManager(ctx, st, d, b)
	if err != nil {
		t.Fatal(err)
	}
	p := d.Protection
	p.RisingStop, p.RisingStopDistanceR = true, 1.5
	if _, ch, err := m.Update(ctx, Patch{Protection: &p}); err != nil || len(ch) != 1 || ch[0] != "protection" {
		t.Fatalf("update: %v %v", ch, err)
	}
	m2, warn, err := NewManager(ctx, st, d, b)
	if err != nil || len(warn) != 0 || m2.Get().Protection != p || !m2.Overridden()["protection"] {
		t.Fatalf("reload: %+v %v %v", m2.Get().Protection, warn, err)
	}
	// Sent without numbers: both rules off, ready to be switched on.
	if v, _, err := m2.Update(ctx, Patch{Protection: &Protection{}}); err != nil || v.Protection != d.Protection {
		t.Errorf("no numbers: %+v %v", v.Protection, err)
	}
	if _, _, err := m2.Update(ctx, Patch{Protection: &p}); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]func(*Protection){
		"start":       func(p *Protection) { p.RisingStopStartR = -1 },
		"distance":    func(p *Protection) { p.RisingStopDistanceR = 0 },
		"correlation": func(p *Protection) { p.MaxCorrelation = 1.5 },
	} {
		q := p
		bad(&q)
		if _, _, err := m2.Update(ctx, Patch{Protection: &q}); err == nil {
			t.Errorf("bad %s accepted", name)
		}
	}
	if v, err := m2.Reset(ctx, []string{"protection"}); err != nil || v.Protection != d.Protection || m2.Overridden()["protection"] {
		t.Errorf("reset: %+v %v", v.Protection, err)
	}
}
