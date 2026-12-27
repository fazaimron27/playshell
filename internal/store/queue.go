package store

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
)

// QueueItem is a user-curated playback-queue entry. Unlike the Bookmark,
// Subscription, Playlist, and Local contexts — which store a source handle and
// fetch contents live — the queue stores content outright (title, url, author,
// local flag) because it can't be re-derived from a handle. The `local` flag
// forks the play path downstream: local files play directly, everything else
// is a YouTube URL that may need stream resolution.
//
// It mirrors playmark's Playmark.Queue.Item. Order is an explicit integer
// position; the queue allows duplicate URLs (no unique index on url), the
// deliberate opposite of the other contexts' "already saved" pattern.
type QueueItem struct {
	ID       int64   `db:"id"`
	Position int     `db:"position"`
	Title    string  `db:"title"`
	URL      string  `db:"url"`
	Author   *string `db:"author"`
	Local    bool    `db:"local"`
}

// QueueStore is the CRUD context over the queue_items table.
type QueueStore struct {
	db *sqlx.DB
}

// NewQueueStore returns a QueueStore backed by db.
func NewQueueStore(db *sqlx.DB) *QueueStore {
	return &QueueStore{db: db}
}

// List returns every queue item in play order (lowest position first).
func (s *QueueStore) List() ([]QueueItem, error) {
	var items []QueueItem
	if err := s.db.Select(&items,
		`SELECT id, position, title, url, author, local FROM queue_items ORDER BY position`); err != nil {
		return nil, fmt.Errorf("list queue items: %w", err)
	}
	return items, nil
}

// Enqueue appends an item to the tail of the queue, assigning its position as
// max(position)+1 (an empty queue starts at 1), and returns it with its
// generated ID.
func (s *QueueStore) Enqueue(item QueueItem) (QueueItem, error) {
	var next int
	if err := s.db.Get(&next,
		`SELECT COALESCE(MAX(position), 0) + 1 FROM queue_items`); err != nil {
		return QueueItem{}, fmt.Errorf("next queue position: %w", err)
	}
	item.Position = next
	res, err := s.db.Exec(
		`INSERT INTO queue_items (title, url, author, local, position, inserted_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, datetime('now'), datetime('now'))`,
		item.Title, item.URL, item.Author, item.Local, item.Position)
	if err != nil {
		return QueueItem{}, fmt.Errorf("enqueue queue item: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return QueueItem{}, fmt.Errorf("queue item insert id: %w", err)
	}
	item.ID = id
	return item, nil
}

// EnqueueNext inserts an item so it plays *next* — immediately after the
// current head. It appends via Enqueue (landing at the tail), then walks the
// new row toward the head with MoveUp until it sits at index 1 (just after
// the head), mirroring playmark's Playmark.Queue.enqueue_next/1. The swap-based
// walk is reused rather than computing a between-position because `position` is
// a plain integer with no unique constraint and no contiguity guarantee — a
// direct insert would need a localized renumber the walk avoids. On an empty
// queue the item becomes the head; on a single-item queue it's already second.
// Returns the item with its final position.
func (s *QueueStore) EnqueueNext(item QueueItem) (QueueItem, error) {
	added, err := s.Enqueue(item)
	if err != nil {
		return QueueItem{}, err
	}
	if err := s.promoteToSecond(added.ID); err != nil {
		return QueueItem{}, err
	}
	final, err := s.itemByID(added.ID)
	if err != nil {
		return QueueItem{}, err
	}
	return final, nil
}

// promoteToSecond walks item toward the head until exactly one item precedes it
// (index 1), or it reaches the head (index 0, empty/single-item queue). Each
// MoveUp swaps with the immediate predecessor, so re-reading positions after
// every step is unnecessary — the item's own position is what shifts.
func (s *QueueStore) promoteToSecond(id int64) error {
	var ids []int64
	if err := s.db.Select(&ids, `SELECT id FROM queue_items ORDER BY position`); err != nil {
		return fmt.Errorf("promote queue item %d: %w", id, err)
	}
	index := -1
	for i, qid := range ids {
		if qid == id {
			index = i
			break
		}
	}
	if index <= 1 {
		return nil // already second, or the head of an empty/single-item queue
	}
	for n := 0; n < index-1; n++ {
		if err := s.MoveUp(id); err != nil {
			return err
		}
	}
	return nil
}

// MoveUp moves the item one step towards the head, swapping positions with its
// predecessor. A no-op (returns nil) when the item is already at the head.
func (s *QueueStore) MoveUp(id int64) error {
	item, err := s.itemByID(id)
	if err != nil {
		return err
	}
	var prev QueueItem
	err = s.db.Get(&prev,
		`SELECT id, position, title, url, author, local FROM queue_items
		 WHERE position < ? ORDER BY position DESC LIMIT 1`, item.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // already at the head
	}
	if err != nil {
		return fmt.Errorf("move up queue item %d: %w", id, err)
	}
	return s.swap(item, prev)
}

// MoveDown moves the item one step towards the tail, swapping positions with
// its successor. A no-op (returns nil) when the item is already at the tail.
func (s *QueueStore) MoveDown(id int64) error {
	item, err := s.itemByID(id)
	if err != nil {
		return err
	}
	var next QueueItem
	err = s.db.Get(&next,
		`SELECT id, position, title, url, author, local FROM queue_items
		 WHERE position > ? ORDER BY position ASC LIMIT 1`, item.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // already at the tail
	}
	if err != nil {
		return fmt.Errorf("move down queue item %d: %w", id, err)
	}
	return s.swap(item, next)
}

// Remove deletes the queue item with the given id, if it still exists. A
// no-op (returns nil) when the id is already gone, mirroring
// playmark's remove_by_id/1.
func (s *QueueStore) Remove(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM queue_items WHERE id = ?`, id); err != nil {
		return fmt.Errorf("remove queue item %d: %w", id, err)
	}
	return nil
}

// Clear empties the queue.
func (s *QueueStore) Clear() error {
	if _, err := s.db.Exec(`DELETE FROM queue_items`); err != nil {
		return fmt.Errorf("clear queue: %w", err)
	}
	return nil
}

func (s *QueueStore) itemByID(id int64) (QueueItem, error) {
	var item QueueItem
	if err := s.db.Get(&item,
		`SELECT id, position, title, url, author, local FROM queue_items WHERE id = ?`, id); err != nil {
		return QueueItem{}, fmt.Errorf("get queue item %d: %w", id, err)
	}
	return item, nil
}

// swap exchanges two items' positions. The two updates run in one transaction
// so a crash between them can't leave the swap half-applied (two items sharing
// a position, i.e. a non-deterministic order) — either both land or neither
// does. Mirrors playmark's private swap/2; SQLite has a single writer and this
// app a single connection, so there's no concurrent-writer race to guard
// against.
func (s *QueueStore) swap(a, b QueueItem) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin queue swap: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE queue_items SET position = ?, updated_at = datetime('now') WHERE id = ?`,
		b.Position, a.ID); err != nil {
		return fmt.Errorf("swap queue positions: %w", err)
	}
	if _, err := tx.Exec(`UPDATE queue_items SET position = ?, updated_at = datetime('now') WHERE id = ?`,
		a.Position, b.ID); err != nil {
		return fmt.Errorf("swap queue positions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit queue swap: %w", err)
	}
	return nil
}
