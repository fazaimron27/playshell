package store

import (
	"fmt"

	"github.com/jmoiron/sqlx"
)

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

// List returns every bookmark newest first (playmark's Bookmarks.list_bookmarks/1).
func (s *BookmarkStore) List() ([]Bookmark, error) {
	var bookmarks []Bookmark
	if err := s.db.Select(&bookmarks,
		`SELECT id, url, title, channel FROM bookmarks ORDER BY inserted_at DESC, id DESC`); err != nil {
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
