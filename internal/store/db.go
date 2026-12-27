package store

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jmoiron/sqlx"
	_ "github.com/ncruces/go-sqlite3/driver"
)

// migrations holds the embedded SQL migration files. embed.FS lists them in
// lexical order, so the 0001..0006 filename prefix is the migration order —
// mirroring playmark's timestamped Ecto migrations.
//
//go:embed migrations/*.sql
var migrations embed.FS

const skipMigrationsEnv = "PLAYSHELL_SKIP_MIGRATIONS"

// DefaultPath returns the default database path:
// ~/.config/playshell/playshell.db. The parent directory may not exist yet;
// Open creates it.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	return filepath.Join(home, ".config", "playshell", "playshell.db")
}

// Open opens (creating if needed) the SQLite database at path, configures it
// for single-connection use, and runs any pending embedded migrations.
//
// The single connection mirrors playmark's pool_size: 1: a larger pool causes
// SQLite WAL-init races. Migrations are tracked in schema_migrations and are
// idempotent — re-opening an existing database applies nothing. When
// PLAYSHELL_SKIP_MIGRATIONS=1 is set, migrations do not run (test setups use
// this to own schema creation themselves).
func Open(path string) (*sqlx.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create data directory for %s: %w", path, err)
	}

	db, err := sqlx.Open("sqlite3", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite database %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)

	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrate applies every embedded migration not yet recorded in
// schema_migrations, in filename order. Each migration runs in its own
// transaction together with its tracking row, so a partially applied
// migration never leaves the tracker lying.
func migrate(db *sqlx.DB) error {
	if os.Getenv(skipMigrationsEnv) == "1" {
		return nil
	}

	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		version := entry.Name()

		var applied int
		err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&applied)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", version, err)
		}
		if applied > 0 {
			continue
		}

		sql, err := fs.ReadFile(migrations, "migrations/"+version)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}

		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", version, err)
		}
		if _, err := tx.Exec(string(sql)); err != nil {
			tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, datetime('now'))`, version); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %s: %w", version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", version, err)
		}
	}
	return nil
}
