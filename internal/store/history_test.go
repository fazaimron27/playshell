package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// newTestHistoryStore opens a real throwaway SQLite DB via Open (so the
// embedded migrations run and the history_items table exists) and returns a
// HistoryStore backed by it. No mocks — the store is exercised against the
// same schema production uses.
func newTestHistoryStore(t *testing.T) *HistoryStore {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "playshell.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewHistoryStore(db)
}

func TestHistoryRecordInsertsFreshURL(t *testing.T) {
	s := newTestHistoryStore(t)
	author := "Some Channel"
	recorded := time.Date(2026, 3, 1, 10, 30, 0, 0, time.UTC)

	got, err := s.Record(HistoryItem{
		Title: "Video A", URL: "https://youtu.be/aaa",
		Author: &author, PlayedAt: recorded,
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}
	if got.ID == 0 {
		t.Errorf("Record returned ID = %d, want nonzero", got.ID)
	}
	if !got.PlayedAt.Equal(recorded) {
		t.Errorf("Record returned PlayedAt = %v, want %v", got.PlayedAt, recorded)
	}
	if got.Author == nil || *got.Author != "Some Channel" {
		t.Errorf("Record returned Author = %v, want pointer to %q", got.Author, "Some Channel")
	}
	if got.ResumePositionMs != nil || got.DurationMs != nil {
		t.Errorf("Record returned checkpoint ResumePositionMs = %v, DurationMs = %v, want both nil",
			got.ResumePositionMs, got.DurationMs)
	}

	if _, err := s.Record(HistoryItem{
		Title: "Video B", URL: "https://youtu.be/bbb",
		Local: true, PlayedAt: recorded,
	}); err != nil {
		t.Fatalf("Record second: %v", err)
	}

	items, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("List returned %d items, want 2 (one per distinct URL)", len(items))
	}
}

func TestHistoryRecordUpsertsOnURL(t *testing.T) {
	s := newTestHistoryStore(t)
	first := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	rewatch := first.Add(48 * time.Hour)
	oldAuthor, newAuthor := "Old Channel", "Renamed Channel"

	if _, err := s.Record(HistoryItem{
		Title: "Video A", URL: "https://youtu.be/aaa",
		Author: &oldAuthor, PlayedAt: first,
	}); err != nil {
		t.Fatalf("Record first: %v", err)
	}

	// A checkpoint exists before the rewatch; the upsert must preserve it.
	pos, dur := int64(60_000), int64(600_000)
	if err := s.UpdateCheckpoint("https://youtu.be/aaa", &pos, &dur); err != nil {
		t.Fatalf("UpdateCheckpoint: %v", err)
	}

	got, err := s.Record(HistoryItem{
		Title: "Video A (rewatch)", URL: "https://youtu.be/aaa",
		Author: &newAuthor, PlayedAt: rewatch,
	})
	if err != nil {
		t.Fatalf("Record rewatch: %v", err)
	}

	items, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("List returned %d items after rewatch, want 1 (upsert on url, not a duplicate row)", len(items))
	}
	item := items[0]
	if item.Title != "Video A (rewatch)" {
		t.Errorf("rewatched item Title = %q, want %q", item.Title, "Video A (rewatch)")
	}
	if item.Author == nil || *item.Author != "Renamed Channel" {
		t.Errorf("rewatched item Author = %v, want pointer to %q", item.Author, "Renamed Channel")
	}
	if !item.PlayedAt.Equal(rewatch) {
		t.Errorf("rewatched item PlayedAt = %v, want bumped to %v", item.PlayedAt, rewatch)
	}
	if item.ResumePositionMs == nil || *item.ResumePositionMs != 60_000 {
		t.Errorf("rewatched item ResumePositionMs = %v, want preserved 60000", item.ResumePositionMs)
	}
	if item.DurationMs == nil || *item.DurationMs != 600_000 {
		t.Errorf("rewatched item DurationMs = %v, want preserved 600000", item.DurationMs)
	}
	if got.ID != item.ID {
		t.Errorf("Record returned ID = %d, but List says the row's ID is %d", got.ID, item.ID)
	}
}

func TestHistoryUpdateCheckpointIndependentOfPlayedAt(t *testing.T) {
	s := newTestHistoryStore(t)
	recorded := time.Date(2026, 5, 5, 8, 0, 0, 0, time.UTC)

	if _, err := s.Record(HistoryItem{
		Title: "Video C", URL: "https://youtu.be/ccc", PlayedAt: recorded,
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}

	pos, dur := int64(120_000), int64(900_000)
	if err := s.UpdateCheckpoint("https://youtu.be/ccc", &pos, &dur); err != nil {
		t.Fatalf("UpdateCheckpoint: %v", err)
	}

	items, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("List returned %d items, want 1", len(items))
	}
	item := items[0]
	if item.ResumePositionMs == nil || *item.ResumePositionMs != 120_000 {
		t.Errorf("ResumePositionMs = %v, want 120000", item.ResumePositionMs)
	}
	if item.DurationMs == nil || *item.DurationMs != 900_000 {
		t.Errorf("DurationMs = %v, want 900000", item.DurationMs)
	}
	if !item.PlayedAt.Equal(recorded) {
		t.Errorf("checkpoint update moved PlayedAt to %v, want unchanged %v", item.PlayedAt, recorded)
	}

	// Nil values clear the checkpoint, again without touching played_at.
	if err := s.UpdateCheckpoint("https://youtu.be/ccc", nil, nil); err != nil {
		t.Fatalf("UpdateCheckpoint nil: %v", err)
	}
	items, err = s.List()
	if err != nil {
		t.Fatalf("List after clear: %v", err)
	}
	if items[0].ResumePositionMs != nil || items[0].DurationMs != nil {
		t.Errorf("cleared checkpoint = (%v, %v), want (nil, nil)",
			items[0].ResumePositionMs, items[0].DurationMs)
	}
	if !items[0].PlayedAt.Equal(recorded) {
		t.Errorf("clearing checkpoint moved PlayedAt to %v, want unchanged %v", items[0].PlayedAt, recorded)
	}

	// A URL that was never recorded has no checkpoint to update.
	if err := s.UpdateCheckpoint("https://youtu.be/zzz", &pos, &dur); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateCheckpoint on unknown URL returned %v, want ErrNotFound", err)
	}
}

func TestHistoryListNewestFirst(t *testing.T) {
	s := newTestHistoryStore(t)
	older := time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)

	if _, err := s.Record(HistoryItem{
		Title: "Video Older", URL: "https://youtu.be/aaa", PlayedAt: older,
	}); err != nil {
		t.Fatalf("Record older: %v", err)
	}
	if _, err := s.Record(HistoryItem{
		Title: "Video Newer", URL: "https://youtu.be/bbb", PlayedAt: newer,
	}); err != nil {
		t.Fatalf("Record newer: %v", err)
	}

	items, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("List returned %d items, want 2", len(items))
	}
	if items[0].URL != "https://youtu.be/bbb" || items[1].URL != "https://youtu.be/aaa" {
		t.Errorf("List order = [%s, %s], want newest (bbb) first", items[0].URL, items[1].URL)
	}

	// Rewatching the older video bumps it back to the top.
	if _, err := s.Record(HistoryItem{
		Title: "Video Older", URL: "https://youtu.be/aaa",
		PlayedAt: newer.Add(time.Hour),
	}); err != nil {
		t.Fatalf("Record rewatch: %v", err)
	}
	items, err = s.List()
	if err != nil {
		t.Fatalf("List after rewatch: %v", err)
	}
	if items[0].URL != "https://youtu.be/aaa" {
		t.Errorf("after rewatch, List[0].URL = %s, want https://youtu.be/aaa", items[0].URL)
	}
}

func TestHistoryRemoveAndClear(t *testing.T) {
	s := newTestHistoryStore(t)
	recorded := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)

	first, err := s.Record(HistoryItem{
		Title: "Video A", URL: "https://youtu.be/aaa", PlayedAt: recorded,
	})
	if err != nil {
		t.Fatalf("Record first: %v", err)
	}
	if _, err := s.Record(HistoryItem{
		Title: "Video B", URL: "https://youtu.be/bbb", PlayedAt: recorded,
	}); err != nil {
		t.Fatalf("Record second: %v", err)
	}

	if err := s.Remove(first.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	items, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(items) != 1 || items[0].URL != "https://youtu.be/bbb" {
		t.Errorf("after Remove, List = %+v, want only bbb", items)
	}

	// Removing an id that's already gone is a no-op, not an error.
	if err := s.Remove(9999); err != nil {
		t.Errorf("Remove of missing id returned %v, want nil", err)
	}

	if err := s.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	items, err = s.List()
	if err != nil {
		t.Fatalf("List after Clear: %v", err)
	}
	if len(items) != 0 {
		t.Errorf("after Clear, List returned %d items, want 0", len(items))
	}
}
