package storage

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMonthlySentKeepsWhereItWent(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ins, now := db.Insights(), time.Now()
	if err := ins.SaveMonthly(ctx, "2026-12", map[string]string{"title": "x"}, now); err != nil {
		t.Fatal(err)
	}
	if sent, err := ins.MonthlySent(ctx, "2026-12"); sent || err != nil {
		t.Fatal(sent, err)
	}
	if err := ins.MarkMonthlySent(ctx, "2026-12", true, now); err != nil {
		t.Fatal(err)
	}
	l, err := ins.MonthlyReports(ctx)
	if err != nil || len(l) != 1 || l[0].SentAt == "" || !l[0].Phone {
		t.Fatalf("%+v %v", l, err)
	}
}

// Migration 000022 adds the new alert kind to a saved choice of kinds once.
func TestMigrationAddsMonthlyReportToSavedAlertKinds(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	body, err := migrationsFS.ReadFile("migrations/000022_monthly_phone.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	update := string(body)[strings.Index(string(body), "UPDATE"):]
	for in, want := range map[string]string{
		`{"desktop":true,"events":["trade","health"]}`: `{"desktop":true,"events":["trade","health","monthly_report"]}`,
		`{"desktop":true,"events":["monthly_report"]}`: `{"desktop":true,"events":["monthly_report"]}`,
		`{"desktop":true,"events":[]}`:                 `{"desktop":true,"events":[]}`,
		`{"desktop":true,"events":null}`:               `{"desktop":true,"events":null}`,
		`{"desktop":true}`:                             `{"desktop":true}`,
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO application_settings (key, value, updated_at) VALUES ('settings.alerts', ?, '') ON CONFLICT (key) DO UPDATE SET value = excluded.value`, in); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, update); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := db.QueryRowContext(ctx, `SELECT value FROM application_settings WHERE key = 'settings.alerts'`).Scan(&got); err != nil || got != want {
			t.Errorf("%s became %s (%v)", in, got, err)
		}
	}
}
