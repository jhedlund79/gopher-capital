package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenSafelyBacksUpBeforeMigrating(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "mt.db")
	bdir := filepath.Join(dir, "backups")

	// Fresh database: migrated, no backup needed.
	db, info, err := OpenSafely(ctx, path, bdir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Backup != "" {
		t.Fatalf("fresh db backed up: %+v", info)
	}
	// Pretend the schema is one version behind, as after an upgrade.
	if _, err := db.ExecContext(ctx, `UPDATE schema_migrations SET version = ?`, LatestVersion()-1); err != nil {
		t.Fatal(err)
	}
	// Re-running the latest migration may fail (its tables exist); either
	// way the backup must exist and any error must name it.
	db.Close()
	_, info, err = OpenSafely(ctx, path, bdir)
	if info.Backup == "" || !strings.HasPrefix(info.Backup, "premigrate-v") {
		t.Fatalf("no pre-migration backup: %+v err=%v", info, err)
	}
	if _, statErr := os.Stat(filepath.Join(bdir, info.Backup)); statErr != nil {
		t.Fatal(statErr)
	}
	if err != nil && !strings.Contains(err.Error(), info.Backup) {
		t.Fatalf("error does not name the backup: %v", err)
	}
}

func TestOpenSafelyRefusesNewerAndDirty(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "mt.db")
	db, _, err := OpenSafely(ctx, path, dir)
	if err != nil {
		t.Fatal(err)
	}
	db.ExecContext(ctx, `UPDATE schema_migrations SET version = ?`, LatestVersion()+1)
	db.Close()
	if _, _, err := OpenSafely(ctx, path, dir); err == nil || !strings.Contains(err.Error(), "newer than this build") {
		t.Fatalf("err = %v", err)
	}
	db, _ = Open(ctx, filepath.Join(dir, "other.db"))
	db.ExecContext(ctx, `UPDATE schema_migrations SET dirty = 1`)
	db.Close()
	if _, _, err := OpenSafely(ctx, filepath.Join(dir, "other.db"), dir); err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Fatalf("err = %v", err)
	}
}
