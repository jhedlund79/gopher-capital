package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

func TestOffsiteBackupAndDrill(t *testing.T) {
	off := filepath.Join(t.TempDir(), "icloud")
	a := newTestApp(t, map[string]string{"BACKUP_OFFSITE_DIR": off})
	ctx := context.Background()
	if c := a.backupCheck(ctx, time.Now()); c.OK || !strings.Contains(c.Detail, "no backup yet") {
		t.Fatalf("before: %+v", c)
	}
	if code, _, raw := call(t, a, "POST", "/api/v1/backups/drill", "tok", ""); code != 409 {
		t.Fatalf("drill without backups: %d %s", code, raw)
	}
	if code, _, raw := call(t, a, "POST", "/api/v1/backups", "tok", ""); code != 201 {
		t.Fatalf("backup: %d %s", code, raw)
	}
	if list, _ := storage.ListBackups(off); len(list) != 1 {
		t.Fatalf("offsite copies %v", list)
	}
	r, ok := a.lastDrill(ctx)
	if !ok || !r.OK {
		t.Fatalf("drill after backup %+v", r)
	}
	if c := a.backupCheck(ctx, time.Now()); !c.OK || !strings.Contains(c.Detail, "restore drill ok") {
		t.Fatalf("after: %+v", c)
	}
	code, body, raw := call(t, a, "POST", "/api/v1/backups/drill", "tok", "")
	if code != 200 || body["ok"] != true || body["integrity"] != "ok" {
		t.Fatalf("drill: %d %s", code, raw)
	}
	if code, _, _ := call(t, a, "POST", "/api/v1/backups/drill", "", ""); code != 401 {
		t.Fatalf("drill needs the token, got %d", code)
	}
}

func TestBackupCheckWantsOffsite(t *testing.T) {
	a := newTestApp(t, nil)
	if _, err := a.Backup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c := a.backupCheck(context.Background(), time.Now()); c.OK || !strings.Contains(c.Detail, "BACKUP_OFFSITE_DIR") {
		t.Fatalf("%+v", c)
	}
}
