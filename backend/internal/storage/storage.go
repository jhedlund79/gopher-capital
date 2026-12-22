// Package storage owns the SQLite connection and schema migrations.
package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/golang-migrate/migrate/v4"
	sqlitemigrate "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers "sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// DB wraps the application's SQLite handle.
type DB struct {
	*sql.DB
	Path string
}

// dsn builds a modernc.org/sqlite DSN with the pragmas every connection needs.
func dsn(path string) string {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Set("_txlock", "immediate")
	return "file:" + path + "?" + q.Encode()
}

// databaseName is the default file name; oldDatabaseName is what it was
// before the app was renamed.
const (
	databaseName    = "gopher-capital.db"
	oldDatabaseName = "microtrader.db"
)

// refuseUnmoved stops the app from starting on a new, empty database while
// the one with the owner's data still has its old name next to it.
func refuseUnmoved(path string) error {
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || filepath.Base(path) != databaseName {
		return nil
	}
	old := filepath.Join(filepath.Dir(path), oldDatabaseName)
	if _, err := os.Stat(old); err != nil {
		return nil
	}
	return fmt.Errorf("%s does not exist, but %s does: run `make upgrade` to move it to the new name", path, old)
}

// Open creates the parent directory if needed, opens the database, verifies
// the connection and applies all pending migrations.
func Open(ctx context.Context, path string) (*DB, error) {
	if err := refuseUnmoved(path); err != nil {
		return nil, err
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create database dir: %w", err)
		}
	}
	if err := Migrate(path); err != nil {
		return nil, err
	}

	sqlDB, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	return &DB{DB: sqlDB, Path: path}, nil
}

// Migrate applies all pending up migrations. It uses its own connection
// because golang-migrate closes the handle it is given.
func Migrate(path string) error {
	sqlDB, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return fmt.Errorf("open sqlite for migration: %w", err)
	}
	driver, err := sqlitemigrate.WithInstance(sqlDB, &sqlitemigrate.Config{})
	if err != nil {
		sqlDB.Close()
		return fmt.Errorf("migration driver: %w", err)
	}
	src, err := iofs.New(migrationsFS, "migrations")
	if err != nil {
		driver.Close()
		return fmt.Errorf("migration source: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "sqlite", driver)
	if err != nil {
		driver.Close()
		return fmt.Errorf("migrator: %w", err)
	}
	defer m.Close()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// SchemaVersion reports the current migration version and dirty flag.
func (db *DB) SchemaVersion(ctx context.Context) (version int, dirty bool, err error) {
	row := db.QueryRowContext(ctx, `SELECT version, dirty FROM schema_migrations LIMIT 1`)
	if err := row.Scan(&version, &dirty); err != nil {
		return 0, false, fmt.Errorf("read schema version: %w", err)
	}
	return version, dirty, nil
}

// AuditEvent is one row for the audit_events table.
type AuditEvent struct {
	Category string
	Action   string
	Actor    string
	Subject  string
	Details  string // JSON object; empty means {}
}

// RecordAudit appends an audit event.
func (db *DB) RecordAudit(ctx context.Context, e AuditEvent) error {
	if e.Actor == "" {
		e.Actor = "system"
	}
	if e.Details == "" {
		e.Details = "{}"
	}
	_, err := db.ExecContext(ctx,
		`INSERT INTO audit_events (category, action, actor, subject, details) VALUES (?, ?, ?, ?, ?)`,
		e.Category, e.Action, e.Actor, e.Subject, e.Details)
	if err != nil {
		return fmt.Errorf("record audit event: %w", err)
	}
	return nil
}

// RealMoneyBetween reports whether the live broker was armed at any moment
// from start up to end, going by the audit log, or filled an order then
// (exits still work after disarming).
func (db *DB) RealMoneyBetween(ctx context.Context, start, end time.Time) (bool, error) {
	const layout = "2006-01-02T15:04:05.000Z" // as written by the table's default
	var armed bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM audit_events a
		WHERE a.category = 'live' AND a.action = 'live_armed' AND a.occurred_at < ?
		AND NOT EXISTS (SELECT 1 FROM audit_events d WHERE d.category = 'live' AND d.action = 'live_disarmed' AND d.id > a.id AND d.occurred_at < ?))
		OR EXISTS (SELECT 1 FROM fills WHERE price_source = 'alpaca_live' AND filled_at >= ? AND filled_at < ?)`,
		end.UTC().Format(layout), start.UTC().Format(layout), ts(start), ts(end)).Scan(&armed)
	if err != nil {
		return false, fmt.Errorf("live periods: %w", err)
	}
	return armed, nil
}

// LatestVersion returns the highest migration version embedded in the binary.
func LatestVersion() int {
	entries, _ := migrationsFS.ReadDir("migrations")
	latest := 0
	for _, e := range entries {
		var v int
		if _, err := fmt.Sscanf(e.Name(), "%d_", &v); err == nil && v > latest {
			latest = v
		}
	}
	return latest
}
