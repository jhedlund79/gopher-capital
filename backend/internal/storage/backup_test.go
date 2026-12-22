package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestBackupAndRotate(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RecordAudit(ctx, AuditEvent{Category: "system", Action: "test"}); err != nil {
		t.Fatal(err)
	}
	bdir := filepath.Join(dir, "backups")
	base := time.Date(2026, 12, 1, 22, 0, 0, 0, time.UTC)
	for i := range 4 {
		if _, err := db.Backup(ctx, bdir, 2, base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := ListBackups(bdir)
	if err != nil || len(list) != 2 || list[0].Name != "gopher-capital-20261202-010000.db" {
		t.Fatalf("list %v %v", list, err)
	}
	cp, err := sql.Open("sqlite", filepath.Join(bdir, list[0].Name))
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	var n int
	if err := cp.QueryRow(`SELECT count(*) FROM audit_events WHERE action = 'test'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("backup content n=%d err=%v", n, err)
	}
}
