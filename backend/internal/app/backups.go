package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/heartbeat"
	"github.com/jhedlund79/gopher-capital/backend/internal/logging"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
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

// apiCheck flags a high 5xx rate or slow responses among recent requests.
func (a *App) apiCheck() (heartbeat.Check, bool) {
	if a.metrics == nil {
		return heartbeat.Check{}, false
	}
	m := a.metrics.Snapshot()
	if m.Window < 20 {
		return heartbeat.Check{}, false
	}
	c := heartbeat.Check{Name: "api", OK: true,
		Detail: fmt.Sprintf("%d of the last %d requests failed; p95 %.0f ms", m.RecentErrors, m.Window, m.P95Ms)}
	if float64(m.RecentErrors) > 0.05*float64(m.Window) || m.P95Ms > 2000 {
		c.OK = false
		if m.LastError != nil {
			c.Detail += fmt.Sprintf("; last error %d on %s %s", m.LastError.Status, m.LastError.Method, m.LastError.Path)
		}
	}
	return c, true
}

// ollamaCheck pings the local model server when the AI is in use.
func (a *App) ollamaCheck(ctx context.Context) (heartbeat.Check, bool) {
	if a.cfg.AIMode == "off" || a.cfg.OllamaBaseURL == "" {
		return heartbeat.Check{}, false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c := heartbeat.Check{Name: "ollama"}
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, strings.TrimRight(a.cfg.OllamaBaseURL, "/")+"/api/tags", nil)
	if err != nil {
		c.Detail = err.Error()
		return c, true
	}
	start := time.Now()
	res, err := http.DefaultClient.Do(req)
	took := time.Since(start)
	if err != nil {
		c.Detail = "not answering"
		if a.cfg.AIMode == "gate" {
			c.Detail += "; AI gate blocks new entries until it is back (exits still run)"
		}
		return c, true
	}
	res.Body.Close()
	c.OK = res.StatusCode == http.StatusOK
	c.Detail = fmt.Sprintf("answered in %d ms (HTTP %d)", took.Milliseconds(), res.StatusCode)
	return c, true
}

// rotateLogs gzips and truncates oversized launchd log files.
func (a *App) rotateLogs() {
	done, err := logging.RotateDir(a.cfg.LogRotateDir, int64(a.cfg.LogMaxMB)<<20, a.cfg.LogKeep)
	if err != nil {
		a.log.Warn("log rotation failed", "err", err)
	}
	if len(done) > 0 {
		a.log.Info("rotated logs", "files", done)
	}
}
