package storage

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

func TestEndedOrders(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t).Simulation()
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	add := func(name string, end simulation.SessionStatus, endedAt time.Time, orderAt ...time.Time) {
		t.Helper()
		acct := "acct_" + name
		if err := s.CreateSession(ctx, simulation.Session{ID: name, Name: name, Status: simulation.StatusRunning, StartingCapital: 100000,
			DurationDays: 30, StartedAt: now, EndsAt: now, CreatedAt: now}, broker.Account{ID: acct, StartingCash: 100000, Cash: 100000}); err != nil {
			t.Fatal(err)
		}
		for i, at := range orderAt {
			id := name + string(rune('0'+i))
			if err := s.InTx(ctx, func(tx sim.Tx) error {
				return tx.InsertOrder(ctx, broker.Order{ID: id, ClientOrderID: id, AccountID: acct, Symbol: "AAPL", Side: broker.Buy,
					Type: broker.Market, Qty: money.WholeShares(1), Status: broker.StatusAccepted, Intent: broker.IntentEntry, CreatedAt: at, UpdatedAt: at})
			}); err != nil {
				t.Fatal(err)
			}
		}
		if end != "" {
			if err := s.SetSessionStatus(ctx, name, end, endedAt, "", endedAt); err != nil {
				t.Fatal(err)
			}
		}
	}
	since := now.Add(-72 * time.Hour)
	add("old", simulation.StatusCompleted, since.Add(-time.Hour), since.Add(-2*time.Hour))
	add("done", simulation.StatusCompleted, now, now.Add(-time.Hour))
	add("stopped", simulation.StatusAborted, now, now.Add(-time.Hour), since.Add(-time.Hour))
	add("running", "", now, now)

	os, err := s.EndedOrders(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, o := range os {
		got[o.ID] = o.AccountID
	}
	if len(got) != 2 || got["done0"] != "acct_done" || got["stopped0"] != "acct_stopped" {
		t.Fatalf("want the recent orders of the two ended sessions, got %v", got)
	}
}
