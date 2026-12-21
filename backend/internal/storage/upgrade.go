package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// preMigratePrefix names the copies taken right before a schema upgrade.
// They are kept apart from the nightly backups (not pruned by BACKUP_KEEP).
const preMigratePrefix = "premigrate-"

// keepPreMigrate is how many pre-migration copies are kept.
const keepPreMigrate = 5

// UpgradeInfo says what OpenSafely did to the schema.
type UpgradeInfo struct {
	From, To int
	// Backup is the pre-migration copy ("" when nothing was migrated).
	Backup string
}

// diskVersion reads the schema version of an existing database without
// migrating it. ok is false for a new or empty database.
func diskVersion(ctx context.Context, path string) (version int, dirty, ok bool, err error) {
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		return 0, false, false, nil
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return 0, false, false, err
	}
	defer db.Close()
	err = db.QueryRowContext(ctx, `SELECT version, dirty FROM schema_migrations LIMIT 1`).Scan(&version, &dirty)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "no such table") {
			return 0, false, false, nil
		}
		return 0, false, false, err
	}
	return version, dirty, true, nil
}

// OpenSafely is Open with upgrade protection:
//   - a database written by a newer build is refused (no silent downgrade);
//   - a database left dirty by a failed migration is refused, with the
//     backup to restore;
//   - before pending migrations run, a consistent copy is written to
//     backupDir (if set) so a bad upgrade can be undone.
func OpenSafely(ctx context.Context, path, backupDir string) (*DB, UpgradeInfo, error) {
	latest := LatestVersion()
	info := UpgradeInfo{To: latest}
	v, dirty, ok, err := diskVersion(ctx, path)
	if err != nil {
		return nil, info, fmt.Errorf("read schema version: %w", err)
	}
	info.From = v
	if ok {
		if dirty {
			hint := ""
			if b := latestPreMigrate(backupDir); b != "" {
				hint = fmt.Sprintf("; restore %s (make restore-db FILE=%s) or fix the schema by hand", b, b)
			}
			return nil, info, fmt.Errorf("database schema v%d is dirty (a migration failed part-way)%s", v, hint)
		}
		if v > latest {
			return nil, info, fmt.Errorf("database schema v%d is newer than this build (v%d): run the newer build, or restore a backup taken before the upgrade", v, latest)
		}
		if v < latest && backupDir != "" {
			name, err := preMigrateBackup(ctx, path, backupDir, v, latest, time.Now())
			if err != nil {
				return nil, info, fmt.Errorf("backup before migrating v%d→v%d failed (nothing was changed): %w", v, latest, err)
			}
			info.Backup = name
		}
	}
	db, err := Open(ctx, path)
	if err != nil {
		if info.Backup != "" {
			err = fmt.Errorf("%w (the database before this upgrade is saved as %s)", err, info.Backup)
		}
		return nil, info, err
	}
	return db, info, nil
}

func preMigrateBackup(ctx context.Context, path, dir string, from, to int, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%sv%d-to-v%d-%s.db", preMigratePrefix, from, to, now.UTC().Format("20060102-150405"))
	dst := filepath.Join(dir, name)
	if strings.ContainsRune(dst, '\'') {
		return "", errors.New("backup path may not contain quotes")
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return "", err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `VACUUM INTO '`+dst+`'`); err != nil {
		return "", err
	}
	_ = os.Chmod(dst, 0o600)
	// Prune old pre-migration copies.
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), preMigratePrefix) && strings.HasSuffix(e.Name(), ".db") {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool { return names[i] > names[j] })
	for i, n := range names {
		if i >= keepPreMigrate {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
	return name, nil
}

func latestPreMigrate(dir string) string {
	if dir == "" {
		return ""
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, preMigratePrefix) && strings.HasSuffix(n, ".db") && n > best {
			best = n
		}
	}
	if best == "" {
		return ""
	}
	return filepath.Join(dir, best)
}
