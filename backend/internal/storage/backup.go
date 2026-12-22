package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BackupInfo describes one backup file.
type BackupInfo struct {
	Name      string    `json:"name"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

const backupPrefix = "gopher-capital-"

// Backup writes a consistent copy of the database into dir (VACUUM INTO,
// safe while the app is running) and keeps the newest keep files.
func (db *DB) Backup(ctx context.Context, dir string, keep int, now time.Time) (BackupInfo, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return BackupInfo{}, fmt.Errorf("backup dir: %w", err)
	}
	name := backupPrefix + now.UTC().Format("20060102-150405") + ".db"
	path := filepath.Join(dir, name)
	if strings.ContainsRune(path, '\'') {
		return BackupInfo{}, fmt.Errorf("backup path may not contain quotes")
	}
	if _, err := db.ExecContext(ctx, `VACUUM INTO '`+path+`'`); err != nil {
		return BackupInfo{}, fmt.Errorf("backup: %w", err)
	}
	_ = os.Chmod(path, 0o600)
	st, err := os.Stat(path)
	if err != nil {
		return BackupInfo{}, err
	}
	list, err := ListBackups(dir)
	if err == nil && len(list) > keep {
		for _, b := range list[keep:] {
			_ = os.Remove(filepath.Join(dir, b.Name))
		}
	}
	return BackupInfo{Name: name, SizeBytes: st.Size(), CreatedAt: st.ModTime().UTC()}, nil
}

// ListBackups lists backups in dir, newest first.
func ListBackups(dir string) ([]BackupInfo, error) {
	ents, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []BackupInfo{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []BackupInfo{}
	for _, e := range ents {
		if e.IsDir() || !strings.HasPrefix(e.Name(), backupPrefix) || !strings.HasSuffix(e.Name(), ".db") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupInfo{Name: e.Name(), SizeBytes: info.Size(), CreatedAt: info.ModTime().UTC()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}
