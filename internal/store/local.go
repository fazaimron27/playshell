package store

import (
	"fmt"

	"github.com/jmoiron/sqlx"
)

// Local is a registered filesystem directory: its root path and basename. It
// mirrors playmark's Playmark.Locals.Local, which persists only a root
// directory path and basename.
type Local struct {
	ID   int64  `db:"id"`
	Path string `db:"path"`
	Name string `db:"name"`
}

// LocalStore is the CRUD context over the locals table.
type LocalStore struct {
	db *sqlx.DB
}

// NewLocalStore returns a LocalStore backed by db.
func NewLocalStore(db *sqlx.DB) *LocalStore {
	return &LocalStore{db: db}
}

// List returns every local newest first (playmark's Locals.list_locals/1).
func (s *LocalStore) List() ([]Local, error) {
	var locals []Local
	if err := s.db.Select(&locals,
		`SELECT id, path, name FROM locals ORDER BY inserted_at DESC, id DESC`); err != nil {
		return nil, fmt.Errorf("list locals: %w", err)
	}
	return locals, nil
}

// Add inserts a local and returns it with its generated ID. A path already
// present in the table maps the unique-index violation to ErrAlreadySaved.
func (s *LocalStore) Add(path, name string) (Local, error) {
	res, err := s.db.Exec(
		`INSERT INTO locals (path, name, inserted_at, updated_at)
		 VALUES (?, ?, datetime('now'), datetime('now'))`,
		path, name)
	if err != nil {
		if isUniqueViolation(err) {
			return Local{}, fmt.Errorf("add local: %w", ErrAlreadySaved)
		}
		return Local{}, fmt.Errorf("add local: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Local{}, fmt.Errorf("local insert id: %w", err)
	}
	return Local{ID: id, Path: path, Name: name}, nil
}

// Delete removes the local with the given id.
func (s *LocalStore) Delete(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM locals WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete local %d: %w", id, err)
	}
	return nil
}
