package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOffsiteCopyAndDrill(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ver, _, err := db.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bdir, odir := filepath.Join(dir, "backups"), filepath.Join(dir, "offsite")
	base := time.Date(2026, 12, 1, 22, 0, 0, 0, time.UTC)
	var last BackupInfo
	for i := range 3 {
		b, err := db.Backup(ctx, bdir, 5, base.Add(time.Duration(i)*24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if last, err = CopyOffsite(filepath.Join(bdir, b.Name), odir, 2); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := ListBackups(odir)
	if len(list) != 2 || list[0].Name != last.Name {
		t.Fatalf("offsite %v", list)
	}
	if m, _ := filepath.Glob(filepath.Join(odir, "*.partial")); len(m) != 0 {
		t.Fatalf("leftover partials %v", m)
	}
	r := VerifyBackup(ctx, filepath.Join(odir, last.Name), ver, base)
	if !r.OK || r.Integrity != "ok" || r.SchemaVersion != ver {
		t.Fatalf("drill %+v", r)
	}
	if r := VerifyBackup(ctx, filepath.Join(odir, last.Name), ver+1, base); r.OK {
		t.Fatal("schema mismatch must fail the drill")
	}
	bad := filepath.Join(dir, "microtrader-bad.db")
	if err := os.WriteFile(bad, []byte("not a database at all, just text padding padding"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := VerifyBackup(ctx, bad, ver, base); r.OK {
		t.Fatalf("garbage passed: %+v", r)
	}
	if r := VerifyBackup(ctx, filepath.Join(dir, "missing.db"), ver, base); r.OK || r.Detail == "" {
		t.Fatalf("missing passed: %+v", r)
	}
}
