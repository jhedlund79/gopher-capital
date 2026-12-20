package storage

import (
	"context"
	"path/filepath"
	"testing"
)

func openTemp(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "sub", "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestOpenMigratesAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	v, dirty, err := db.SchemaVersion(ctx)
	if err != nil || dirty || v != LatestVersion() || v < 2 {
		t.Fatalf("version=%d dirty=%v err=%v", v, dirty, err)
	}
	// Re-running migrations on an up-to-date database is a no-op.
	if err := Migrate(db.Path); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	for _, table := range []string{"application_settings", "audit_events", "simulation_sessions"} {
		var n int
		if err := db.QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s missing (n=%d err=%v)", table, n, err)
		}
	}
}

func TestPragmas(t *testing.T) {
	db := openTemp(t)
	var fk int
	var mode string
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys=%d err=%v", fk, err)
	}
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode=%q err=%v", mode, err)
	}
}

func TestRecordAudit(t *testing.T) {
	ctx := context.Background()
	db := openTemp(t)
	if err := db.RecordAudit(ctx, AuditEvent{Category: "system", Action: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordAudit(ctx, AuditEvent{Category: "system", Action: "bad", Details: "not json"}); err == nil {
		t.Fatal("expected invalid JSON details to be rejected")
	}
	var actor, details string
	if err := db.QueryRowContext(ctx, `SELECT actor, details FROM audit_events WHERE action='test'`).Scan(&actor, &details); err != nil {
		t.Fatal(err)
	}
	if actor != "system" || details != "{}" {
		t.Errorf("actor=%q details=%q", actor, details)
	}
}

func TestOnlyOneRunningSimulation(t *testing.T) {
	db := openTemp(t)
	ins := `INSERT INTO simulation_sessions (id, status, starting_capital_cents, duration_days) VALUES (?, 'running', 100000, 30)`
	if _, err := db.Exec(ins, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ins, "b"); err == nil {
		t.Fatal("expected second running session to be rejected")
	}
}
