package store

import (
	"fmt"

	"github.com/jmoiron/sqlx"
)

// Playlist is a saved YouTube playlist: its url, title, and channel. It
// mirrors playmark's Playmark.Playlists.Playlist, which persists the same
// fields (a saved playlist persists only its canonical URL, title, and
// channel).
type Playlist struct {
	ID      int64  `db:"id"`
	URL     string `db:"url"`
	Title   string `db:"title"`
	Channel string `db:"channel"`
}

// PlaylistStore is the CRUD context over the playlists table.
type PlaylistStore struct {
	db *sqlx.DB
}

// NewPlaylistStore returns a PlaylistStore backed by db.
func NewPlaylistStore(db *sqlx.DB) *PlaylistStore {
	return &PlaylistStore{db: db}
}

// List returns every playlist newest first (playmark's Playlists.list_playlists/1).
func (s *PlaylistStore) List() ([]Playlist, error) {
	var playlists []Playlist
	if err := s.db.Select(&playlists,
		`SELECT id, url, title, channel FROM playlists ORDER BY inserted_at DESC, id DESC`); err != nil {
		return nil, fmt.Errorf("list playlists: %w", err)
	}
	return playlists, nil
}

// Add inserts a playlist and returns it with its generated ID. A url already
// present in the table maps the unique-index violation to ErrAlreadySaved.
func (s *PlaylistStore) Add(url, title, channel string) (Playlist, error) {
	res, err := s.db.Exec(
		`INSERT INTO playlists (url, title, channel, inserted_at, updated_at)
		 VALUES (?, ?, ?, datetime('now'), datetime('now'))`,
		url, title, channel)
	if err != nil {
		if isUniqueViolation(err) {
			return Playlist{}, fmt.Errorf("add playlist: %w", ErrAlreadySaved)
		}
		return Playlist{}, fmt.Errorf("add playlist: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Playlist{}, fmt.Errorf("playlist insert id: %w", err)
	}
	return Playlist{ID: id, URL: url, Title: title, Channel: channel}, nil
}

// Delete removes the playlist with the given id.
func (s *PlaylistStore) Delete(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM playlists WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete playlist %d: %w", id, err)
	}
	return nil
}
