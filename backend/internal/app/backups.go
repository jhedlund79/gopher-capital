package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/heartbeat"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// keyBackupDrill stores the last restore drill (JSON storage.DrillResult).
const keyBackupDrill = "backup.last_drill"

// backupMaxAge is how old the newest backup may get before the
// self-check complains (covers a long weekend).
const backupMaxAge = 4 * 24 * time.Hour

// offsiteDir expands a leading ~ in BACKUP_OFFSITE_DIR.
func (a *App) offsiteDir() string {
	d := a.cfg.BackupOffsiteDir
	if strings.HasPrefix(d, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			d = filepath.Join(home, d[2:])
		}
	}
	return d
}

// afterBackup copies a fresh backup off this disk and restore-drills the
// copy, alerting on any failure. Failures never fail the backup itself.
func (a *App) afterBackup(ctx context.Context, b storage.BackupInfo) {
	path := filepath.Join(a.cfg.BackupDir, b.Name)
	if dir := a.offsiteDir(); dir != "" {
		o, err := storage.CopyOffsite(path, dir, a.cfg.BackupOffsiteKeep)
		if err != nil {
			a.log.Warn("offsite backup failed", "err", err)
			a.alerts.Send(ctx, "health", "Offsite backup failed", err.Error())
		} else {
			path = filepath.Join(dir, o.Name)
			a.audit(ctx, "backup_offsite", map[string]any{"file": o.Name, "bytes": o.SizeBytes})
		}
	}
	a.drill(ctx, path)
}

// drill restore-drills one backup file and records the result.
func (a *App) drill(ctx context.Context, path string) storage.DrillResult {
	want, _, err := a.db.SchemaVersion(ctx)
	if err != nil {
		want = 0
	}
	r := storage.VerifyBackup(ctx, path, want, time.Now())
	if raw, err := json.Marshal(r); err == nil {
		_ = a.db.Insights().PutSettings(ctx, map[string]string{keyBackupDrill: string(raw)}, time.Now().UTC())
	}
	a.audit(ctx, "backup_drill", map[string]any{"file": r.File, "ok": r.OK, "detail": r.Detail})
	if !r.OK {
		a.alerts.Send(ctx, "health", "Backup restore drill failed", r.File+": "+r.Detail)
	}
	return r
}

// BackupDrill restore-drills the newest backup now (the offsite copy when
// configured). POST /api/v1/backups/drill.
func (a *App) BackupDrill(ctx context.Context) (storage.DrillResult, error) {
	dir := a.offsiteDir()
	if dir == "" {
		dir = a.cfg.BackupDir
	}
	if dir == "" {
		return storage.DrillResult{}, fmt.Errorf("backups are disabled (BACKUP_DIR is empty)")
	}
	list, err := storage.ListBackups(dir)
	if err != nil {
		return storage.DrillResult{}, err
	}
	if len(list) == 0 {
		return storage.DrillResult{}, fmt.Errorf("no backups in %s yet; run a backup first", filepath.Base(dir))
	}
	return a.drill(ctx, filepath.Join(dir, list[0].Name)), nil
}

// lastDrill reads the stored restore-drill result.
func (a *App) lastDrill(ctx context.Context) (storage.DrillResult, bool) {
	kv, err := a.db.Insights().Settings(ctx)
	if err != nil || kv[keyBackupDrill] == "" {
		return storage.DrillResult{}, false
	}
	var r storage.DrillResult
	if json.Unmarshal([]byte(kv[keyBackupDrill]), &r) != nil {
		return storage.DrillResult{}, false
	}
	return r, true
}

// backupCheck is the self-check entry for backups: recent, off this disk
// and restorable.
func (a *App) backupCheck(ctx context.Context, now time.Time) heartbeat.Check {
	c := heartbeat.Check{Name: "backups"}
	if a.cfg.BackupDir == "" {
		c.Detail = "backups are off (BACKUP_DIR is empty)"
		return c
	}
	list, err := storage.ListBackups(a.cfg.BackupDir)
	if err != nil {
		c.Detail = err.Error()
		return c
	}
	var parts []string
	ok := true
	if len(list) == 0 {
		ok = false
		parts = append(parts, "no backup yet (the first runs after the close)")
	} else {
		age := now.Sub(list[0].CreatedAt)
		parts = append(parts, fmt.Sprintf("newest %s old", age.Round(time.Hour)))
		if age > backupMaxAge {
			ok = false
		}
	}
	if a.offsiteDir() == "" {
		ok = false
		parts = append(parts, "no offsite copy (set BACKUP_OFFSITE_DIR)")
	} else {
		parts = append(parts, "copied offsite")
	}
	if r, have := a.lastDrill(ctx); have {
		if r.OK {
			parts = append(parts, fmt.Sprintf("restore drill ok %s (%d orders)", r.CheckedAt.Local().Format("Jan 2"), r.Orders))
		} else {
			ok = false
			parts = append(parts, "restore drill FAILED: "+r.Detail)
		}
	} else if len(list) > 0 {
		parts = append(parts, "no restore drill yet")
	}
	c.OK = ok
	c.Detail = strings.Join(parts, "; ")
	return c
}
