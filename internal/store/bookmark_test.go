package store

import (
	"errors"
	"path/filepath"
	"testing"
)

// newTestBookmarkStore opens a real throwaway SQLite DB via Open (so the
// embedded migrations run and the bookmarks table exists) and returns a
// BookmarkStore backed by it. No mocks — the store is exercised against the
// same schema production uses.
func newTestBookmarkStore(t *testing.T) *BookmarkStore {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "playshell.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewBookmarkStore(db)
}

func TestBookmarkAddListRoundTrip(t *testing.T) {
	s := newTestBookmarkStore(t)

	b, err := s.Add("https://youtu.be/abc123", "My Video", "Some Channel")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if b.ID == 0 {
		t.Errorf("Add returned ID = %d, want nonzero", b.ID)
	}
	if b.URL != "https://youtu.be/abc123" {
		t.Errorf("Add returned URL = %q, want %q", b.URL, "https://youtu.be/abc123")
	}
	if b.Title != "My Video" {
		t.Errorf("Add returned Title = %q, want %q", b.Title, "My Video")
	}
	if b.Channel != "Some Channel" {
		t.Errorf("Add returned Channel = %q, want %q", b.Channel, "Some Channel")
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List returned %d bookmarks, want 1", len(got))
	}
	if got[0] != b {
		t.Errorf("List[0] = %+v, want %+v", got[0], b)
	}
}

func TestBookmarkDuplicateURLReturnsAlreadySaved(t *testing.T) {
	s := newTestBookmarkStore(t)

	if _, err := s.Add("https://youtu.be/abc123", "My Video", "Some Channel"); err != nil {
		t.Fatalf("first Add: %v", err)
	}
	_, err := s.Add("https://youtu.be/abc123", "Another Title", "Another Channel")
	if !errors.Is(err, ErrAlreadySaved) {
		t.Errorf("duplicate Add error = %v, want ErrAlreadySaved", err)
	}
}

func TestBookmarkDelete(t *testing.T) {
	s := newTestBookmarkStore(t)

	b, err := s.Add("https://youtu.be/abc123", "My Video", "Some Channel")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Delete(b.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List after Delete: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("List after Delete returned %d bookmarks, want 0", len(got))
	}
}

func TestBookmarkListNewestFirst(t *testing.T) {
	s := newTestBookmarkStore(t)
	if _, err := s.Add("https://youtu.be/first", "First", "Ch"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := s.Add("https://youtu.be/second", "Second", "Ch"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 || got[0].Title != "Second" || got[1].Title != "First" {
		t.Errorf("List = %+v, want newest (Second) first", got)
	}
}
