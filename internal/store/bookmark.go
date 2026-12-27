package store

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"
)

// ErrAlreadySaved is returned by Add on either context when a row's url is
// already present (both tables carry a unique index on url). It is a sentinel
// so the TUI layer can detect it with errors.Is and show a friendly "already
// saved" status instead of surfacing a raw SQL constraint error.
var ErrAlreadySaved = errors.New("already saved")

// Bookmark is a saved YouTube video: its url, title, and channel. It mirrors
// playmark's Playmark.Bookmarks.Bookmark, which persists the same fields.
type Bookmark struct {
	ID      int64  `db:"id"`
	URL     string `db:"url"`
	Title   string `db:"title"`
	Channel string `db:"channel"`
}

// BookmarkStore is the CRUD context over the bookmarks table.
type BookmarkStore struct {
	db *sqlx.DB
}

// NewBookmarkStore returns a BookmarkStore backed by db.
func NewBookmarkStore(db *sqlx.DB) *BookmarkStore {
	return &BookmarkStore{db: db}
}

// List returns every bookmark in insertion order.
func (s *BookmarkStore) List() ([]Bookmark, error) {
	var bookmarks []Bookmark
	if err := s.db.Select(&bookmarks,
		`SELECT id, url, title, channel FROM bookmarks ORDER BY inserted_at, id`); err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}
	return bookmarks, nil
}

// Add inserts a bookmark and returns it with its generated ID. A url already
// present in the table maps the unique-index violation to ErrAlreadySaved.
func (s *BookmarkStore) Add(url, title, channel string) (Bookmark, error) {
	res, err := s.db.Exec(
		`INSERT INTO bookmarks (url, title, channel, inserted_at, updated_at)
		 VALUES (?, ?, ?, datetime('now'), datetime('now'))`,
		url, title, channel)
	if err != nil {
		if isUniqueViolation(err) {
			return Bookmark{}, fmt.Errorf("add bookmark: %w", ErrAlreadySaved)
		}
		return Bookmark{}, fmt.Errorf("add bookmark: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Bookmark{}, fmt.Errorf("bookmark insert id: %w", err)
	}
	return Bookmark{ID: id, URL: url, Title: title, Channel: channel}, nil
}

// Delete removes the bookmark with the given id.
func (s *BookmarkStore) Delete(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM bookmarks WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete bookmark %d: %w", id, err)
	}
	return nil
}

// isUniqueViolation reports whether err is a SQLite UNIQUE-constraint failure.
// SQLite's message for these is stable across drivers ("UNIQUE constraint
// failed: <table>.<column>"), so a substring check identifies it without
// coupling this layer to a specific driver's error type.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
