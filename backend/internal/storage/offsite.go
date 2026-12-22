package storage

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// CopyOffsite copies a backup file into dir (an external drive or a
// synced folder such as iCloud Drive) and keeps the newest keep copies.
// The copy is written to a temporary name and renamed, so a half-written
// file is never mistaken for a backup.
func CopyOffsite(src, dir string, keep int) (BackupInfo, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return BackupInfo{}, fmt.Errorf("offsite dir: %w", err)
	}
	name := filepath.Base(src)
	dst := filepath.Join(dir, name)
	tmp := dst + ".partial"
	in, err := os.Open(src)
	if err != nil {
		return BackupInfo{}, err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return BackupInfo{}, fmt.Errorf("offsite copy: %w", err)
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return BackupInfo{}, fmt.Errorf("offsite copy: %w", err)
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return BackupInfo{}, fmt.Errorf("offsite sync: %w", err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return BackupInfo{}, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return BackupInfo{}, err
	}
	st, err := os.Stat(dst)
	if err != nil {
		return BackupInfo{}, err
	}
	if list, err := ListBackups(dir); err == nil && len(list) > keep {
		for _, b := range list[keep:] {
			_ = os.Remove(filepath.Join(dir, b.Name))
		}
	}
	return BackupInfo{Name: name, SizeBytes: st.Size(), CreatedAt: st.ModTime().UTC()}, nil
}

// DrillResult is the outcome of a restore drill on one backup file.
type DrillResult struct {
	File          string    `json:"file"`
	OK            bool      `json:"ok"`
	Integrity     string    `json:"integrity"`
	SchemaVersion int       `json:"schema_version"`
	Sessions      int       `json:"sessions"`
	Orders        int       `json:"orders"`
	Fills         int       `json:"fills"`
	Detail        string    `json:"detail,omitempty"`
	CheckedAt     time.Time `json:"checked_at"`
}

// VerifyBackup is a restore drill: it opens a backup read-only, runs
// SQLite's integrity check, reads the schema version and counts the core
// tables. It never writes to the file.
func VerifyBackup(ctx context.Context, path string, wantSchema int, now time.Time) DrillResult {
	r := DrillResult{File: filepath.Base(path), CheckedAt: now.UTC()}
	if _, err := os.Stat(path); err != nil {
		r.Detail = err.Error()
		return r
	}
	// The path must be absolute: in file://data/backups/x.db SQLite would
	// take "data" as the URI host and refuse to open the file.
	abs, err := filepath.Abs(path)
	if err != nil {
		r.Detail = err.Error()
		return r
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		r.Detail = err.Error()
		return r
	}
	defer db.Close()
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&r.Integrity); err != nil {
		r.Detail = "integrity check: " + err.Error()
		return r
	}
	var dirty bool
	if err := db.QueryRowContext(ctx, `SELECT version, dirty FROM schema_migrations LIMIT 1`).Scan(&r.SchemaVersion, &dirty); err != nil {
		r.Detail = "schema version: " + err.Error()
		return r
	}
	for _, c := range []struct {
		table string
		n     *int
	}{{"simulation_sessions", &r.Sessions}, {"orders", &r.Orders}, {"fills", &r.Fills}} {
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+c.table).Scan(c.n); err != nil {
			r.Detail = c.table + ": " + err.Error()
			return r
		}
	}
	switch {
	case r.Integrity != "ok":
		r.Detail = "integrity check failed: " + r.Integrity
	case dirty:
		r.Detail = "backup has a dirty schema"
	case wantSchema > 0 && r.SchemaVersion != wantSchema:
		r.Detail = fmt.Sprintf("schema v%d, app expects v%d", r.SchemaVersion, wantSchema)
	default:
		r.OK = true
	}
	return r
}
