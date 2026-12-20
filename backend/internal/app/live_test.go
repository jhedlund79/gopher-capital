package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/config"
	"github.com/jhedlund79/microtrader-ai/backend/internal/events"
)

func TestLivePumpPublishesRiskAndSessionEvents(t *testing.T) {
	env := map[string]string{"DATABASE_PATH": filepath.Join(t.TempDir(), "a.db")}
	cfg, err := config.FromLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.db.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sub, _ := a.bus.Subscribe()
	defer sub.Close()
	go a.livePump(ctx)
	time.Sleep(50 * time.Millisecond) // let the pump read its starting cursors

	if _, err := a.db.ExecContext(ctx, `INSERT INTO risk_events (session_id, occurred_at, kind, message) VALUES
		('s1', ?, 'session_paused', 'paused by user'), ('s1', ?, 'entry_rejected', 'max positions')`,
		time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	a.kickLive()
	var got []events.Type
	timeout := time.After(3 * time.Second)
	for len(got) < 3 {
		select {
		case ev := <-sub.C:
			got = append(got, ev.Type)
		case <-timeout:
			t.Fatalf("events %v", got)
		}
	}
	if got[0] != events.Risk || got[1] != events.Session || got[2] != events.Risk {
		t.Fatalf("events %v", got)
	}
}
