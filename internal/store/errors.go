package store

import (
	"errors"
	"strings"
)

// ErrAlreadySaved is returned by Add on any context when a row's unique field
// (url for bookmarks/subscriptions/playlists, path for locals) is already
// present in its table. It is a sentinel so the TUI layer can detect it with
// errors.Is and show a friendly "already saved" status instead of surfacing a
// raw SQL constraint error.
var ErrAlreadySaved = errors.New("already saved")

// ErrNotFound is returned when a store method addresses a row that does not
// exist (e.g. HistoryStore.UpdateCheckpoint for a url never recorded). It is
// a sentinel so callers can detect it with errors.Is, mirroring playmark's
// :not_found tuples.
var ErrNotFound = errors.New("not found")

// isUniqueViolation reports whether err is a SQLite UNIQUE-constraint failure.
// SQLite's message for these is stable across drivers ("UNIQUE constraint
// failed: <table>.<column>"), so a substring check identifies it without
// coupling this layer to a specific driver's error type.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
