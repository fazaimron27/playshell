package store

import (
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"
)

// wantTables lists the six content tables plus the migration tracker Open
// must create, and sqlite_sequence — SQLite's own bookkeeping table, present
// because every table uses AUTOINCREMENT ids (as playmark's Ecto serial ids
// do).
var wantTables = []string{
	"bookmarks",
	"history_items",
	"locals",
	"playlists",
	"queue_items",
	"schema_migrations",
	"sqlite_sequence",
	"subscriptions",
}

func tableNames(t *testing.T, db *sqlx.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`)
	if err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate sqlite_master: %v", err)
	}
	return names
}

func TestOpenCreatesAllTables(t *testing.T) {
	// A nested path exercises the parent-directory creation: Open must
	// create ~/.config/playshell-style directories that do not exist yet.
	path := filepath.Join(t.TempDir(), "config", "playshell", "playshell.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	defer db.Close()

	got := tableNames(t, db)
	if len(got) != len(wantTables) {
		t.Fatalf("tables = %v, want %v", got, wantTables)
	}
	for i, want := range wantTables {
		if got[i] != want {
			t.Fatalf("tables = %v, want %v", got, wantTables)
		}
	}
}

func TestOpenIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playshell.db")

	first, err := Open(path)
	if err != nil {
		t.Fatalf("first Open(%q): %v", path, err)
	}
	first.Close()

	// Re-opening the same file must not re-apply migrations or error.
	second, err := Open(path)
	if err != nil {
		t.Fatalf("second Open(%q): %v", path, err)
	}
	defer second.Close()

	got := tableNames(t, second)
	if len(got) != len(wantTables) {
		t.Fatalf("tables after reopen = %v, want %v", got, wantTables)
	}
}

func TestHistoryItemsCarryResumeCheckpointColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "playshell.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	defer db.Close()

	rows, err := db.Query(`SELECT name FROM pragma_table_info('history_items')`)
	if err != nil {
		t.Fatalf("query history_items columns: %v", err)
	}
	defer rows.Close()

	cols := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan column name: %v", err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate history_items columns: %v", err)
	}
	for _, want := range []string{"resume_position_ms", "duration_ms", "played_at", "url", "author", "local"} {
		if !cols[want] {
			t.Errorf("history_items missing column %q (got %v)", want, cols)
		}
	}
}

func TestOpenSkipsMigrationsWhenEnvSet(t *testing.T) {
	t.Setenv("PLAYSHELL_SKIP_MIGRATIONS", "1")
	path := filepath.Join(t.TempDir(), "playshell.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	defer db.Close()

	// Only the database itself exists — none of the schema was created.
	if got := tableNames(t, db); len(got) != 0 {
		t.Fatalf("tables = %v, want none when migrations are skipped", got)
	}
}

func TestDefaultPath(t *testing.T) {
	got := DefaultPath()
	if got == "" {
		t.Fatal("DefaultPath() returned empty string")
	}
	if filepath.Base(got) != "playshell.db" {
		t.Errorf("DefaultPath() base = %q, want playshell.db", filepath.Base(got))
	}
	if dir := filepath.Base(filepath.Dir(got)); dir != "playshell" {
		t.Errorf("DefaultPath() dir = %q, want playshell", dir)
	}
}
