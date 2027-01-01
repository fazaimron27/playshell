package store

import (
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// HistoryItem is a persisted log entry of what was played. Like QueueItem —
// and unlike Bookmark, Subscription, Playlist, and Local, which store a source
// handle — history stores content outright: a fact about the past that can't
// be re-derived. The `local` flag forks the replay path downstream exactly as
// the queue's does.
//
// It mirrors playmark's Playmark.History.Item. The deliberate opposite of the
// queue: history has a unique index on url, so rewatching upserts (bumping
// played_at and refreshing title/author) instead of adding a duplicate row.
// History is unbounded — there is no retention cap.
type HistoryItem struct {
	ID               int64     `db:"id"`
	Title            string    `db:"title"`
	URL              string    `db:"url"`
	Author           *string   `db:"author"`
	Local            bool      `db:"local"`
	PlayedAt         time.Time `db:"played_at"`
	ResumePositionMs *int64    `db:"resume_position_ms"`
	DurationMs       *int64    `db:"duration_ms"`
}

// historyRow is the raw scan shape for history_items: played_at comes back as
// the TEXT the column stores, converted to time.Time by toItem. (The sibling
// stores never read their timestamps back, so history is the first table that
// needs the round trip.)
type historyRow struct {
	ID               int64   `db:"id"`
	Title            string  `db:"title"`
	URL              string  `db:"url"`
	Author           *string `db:"author"`
	Local            bool    `db:"local"`
	PlayedAt         string  `db:"played_at"`
	ResumePositionMs *int64  `db:"resume_position_ms"`
	DurationMs       *int64  `db:"duration_ms"`
}

func (r historyRow) toItem() (HistoryItem, error) {
	playAt, err := parseTimestamp(r.PlayedAt)
	if err != nil {
		return HistoryItem{}, fmt.Errorf("history item %d played_at %q: %w", r.ID, r.PlayedAt, err)
	}
	return HistoryItem{
		ID:               r.ID,
		Title:            r.Title,
		URL:              r.URL,
		Author:           r.Author,
		Local:            r.Local,
		PlayedAt:         playAt,
		ResumePositionMs: r.ResumePositionMs,
		DurationMs:       r.DurationMs,
	}, nil
}

// formatTimestamp writes a time for a TEXT column: UTC, RFC3339. Every value
// in played_at is written this way, so the column's lexicographic order is
// also its chronological order (which List relies on for "newest first").
func formatTimestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// parseTimestamp reads back what formatTimestamp wrote. The common shape
// ("2006-01-02T15:04:05Z", exactly what formatTimestamp writes) is parsed by
// hand — time.Parse costs ~2µs a row, which made a 10k-row history load take
// ~20ms on the UI goroutine — and anything else (fractional seconds, an
// offset) falls back to time.Parse.
func parseTimestamp(s string) (time.Time, error) {
	if len(s) == 20 && s[4] == '-' && s[7] == '-' && s[10] == 'T' && s[13] == ':' && s[16] == ':' && s[19] == 'Z' {
		y, ok1 := parseDigits(s[0:4])
		mo, ok2 := parseDigits(s[5:7])
		d, ok3 := parseDigits(s[8:10])
		h, ok4 := parseDigits(s[11:13])
		mi, ok5 := parseDigits(s[14:16])
		se, ok6 := parseDigits(s[17:19])
		if ok1 && ok2 && ok3 && ok4 && ok5 && ok6 &&
			mo >= 1 && mo <= 12 && d >= 1 && d <= 31 && h <= 23 && mi <= 59 && se <= 60 {
			return time.Date(y, time.Month(mo), d, h, mi, se, 0, time.UTC), nil
		}
	}
	return time.Parse(time.RFC3339, s)
}

// parseDigits parses a non-empty run of ASCII digits, rejecting signs and
// spaces so a malformed timestamp falls back to time.Parse's error.
func parseDigits(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// HistoryStore is the CRUD context over the history_items table.
type HistoryStore struct {
	db *sqlx.DB
}

// NewHistoryStore returns a HistoryStore backed by db.
func NewHistoryStore(db *sqlx.DB) *HistoryStore {
	return &HistoryStore{db: db}
}

// List returns every history item, most recently played first.
func (s *HistoryStore) List() ([]HistoryItem, error) {
	var rows []historyRow
	if err := s.db.Select(&rows,
		`SELECT id, title, url, author, local, played_at, resume_position_ms, duration_ms
		 FROM history_items ORDER BY played_at DESC`); err != nil {
		return nil, fmt.Errorf("list history items: %w", err)
	}
	items := make([]HistoryItem, 0, len(rows))
	for _, row := range rows {
		item, err := row.toItem()
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// Record records a play. If the url is new, the item is inserted; if it is
// already in history, the row is upserted — title, author, and played_at are
// replaced (a rewatch bumps the item to the top) — while any resume checkpoint
// is preserved, mirroring playmark's Playmark.History.record/1. A zero
// PlayedAt is stamped with the current UTC time; otherwise the caller's value
// is stored. Returns the persisted row, including its ID and preserved
// checkpoint.
func (s *HistoryStore) Record(item HistoryItem) (HistoryItem, error) {
	playedAt := item.PlayedAt
	if playedAt.IsZero() {
		playedAt = time.Now().UTC()
	}
	// The ON CONFLICT clause deliberately leaves resume_position_ms and
	// duration_ms alone: a rewatch must not silently discard a checkpoint.
	_, err := s.db.Exec(
		`INSERT INTO history_items (title, url, author, local, played_at, inserted_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, datetime('now'), datetime('now'))
		 ON CONFLICT(url) DO UPDATE SET
		 	title = excluded.title,
		 	author = excluded.author,
		 	played_at = excluded.played_at,
		 	updated_at = datetime('now')`,
		item.Title, item.URL, item.Author, item.Local, formatTimestamp(playedAt))
	if err != nil {
		return HistoryItem{}, fmt.Errorf("record history item: %w", err)
	}
	return s.byURL(item.URL)
}

// UpdateCheckpoint sets the nullable resume fields for url independently of
// played_at — a checkpoint update never moves the item in the history order.
// Nil values clear the corresponding field. Returns ErrNotFound when the url
// has no history row.
func (s *HistoryStore) UpdateCheckpoint(url string, resumePositionMs, durationMs *int64) error {
	res, err := s.db.Exec(
		`UPDATE history_items
		 SET resume_position_ms = ?, duration_ms = ?, updated_at = datetime('now')
		 WHERE url = ?`,
		resumePositionMs, durationMs, url)
	if err != nil {
		return fmt.Errorf("update checkpoint for %s: %w", url, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checkpoint rows affected for %s: %w", url, err)
	}
	if affected == 0 {
		return fmt.Errorf("checkpoint for %s: %w", url, ErrNotFound)
	}
	return nil
}

// Remove deletes the history item with the given id, if it still exists. A
// no-op (returns nil) when the id is already gone, mirroring QueueStore.Remove.
func (s *HistoryStore) Remove(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM history_items WHERE id = ?`, id); err != nil {
		return fmt.Errorf("remove history item %d: %w", id, err)
	}
	return nil
}

// Clear empties the history.
func (s *HistoryStore) Clear() error {
	if _, err := s.db.Exec(`DELETE FROM history_items`); err != nil {
		return fmt.Errorf("clear history: %w", err)
	}
	return nil
}

// byURL reads back the row for url — Record uses it so the returned item
// reflects the persisted row (its ID, and any checkpoint the upsert preserved)
// rather than echoing the caller's input.
func (s *HistoryStore) byURL(url string) (HistoryItem, error) {
	var row historyRow
	if err := s.db.Get(&row,
		`SELECT id, title, url, author, local, played_at, resume_position_ms, duration_ms
		 FROM history_items WHERE url = ?`, url); err != nil {
		return HistoryItem{}, fmt.Errorf("get history item %s: %w", url, err)
	}
	return row.toItem()
}
