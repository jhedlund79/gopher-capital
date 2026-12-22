package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenRefusesAnEmptyDatabaseNextToTheOldOne(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	old, path := filepath.Join(dir, "microtrader.db"), filepath.Join(dir, "gopher-capital.db")
	db, err := Open(ctx, old) // the old name itself still opens
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	if _, _, err := OpenSafely(ctx, path, ""); err == nil || !strings.Contains(err.Error(), "make upgrade") {
		t.Fatalf("got %v, want a refusal that names make upgrade", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("an empty database was created")
	}
	if err := os.Rename(old, path); err != nil {
		t.Fatal(err)
	}
	db, _, err = OpenSafely(ctx, path, "")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
}
