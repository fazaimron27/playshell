package store

import (
	"errors"
	"path/filepath"
	"testing"
)

// newTestPlaylistStore opens a real throwaway SQLite DB via Open (so the
// embedded migrations run and the playlists table exists) and returns a
// PlaylistStore backed by it. No mocks — the store is exercised against the
// same schema production uses.
func newTestPlaylistStore(t *testing.T) *PlaylistStore {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "playshell.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewPlaylistStore(db)
}

func TestPlaylistAddListRoundTrip(t *testing.T) {
	s := newTestPlaylistStore(t)

	p, err := s.Add("https://www.youtube.com/playlist?list=PLabc123", "My Playlist", "Some Channel")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if p.ID == 0 {
		t.Errorf("Add returned ID = %d, want nonzero", p.ID)
	}
	if p.URL != "https://www.youtube.com/playlist?list=PLabc123" {
		t.Errorf("Add returned URL = %q, want %q", p.URL, "https://www.youtube.com/playlist?list=PLabc123")
	}
	if p.Title != "My Playlist" {
		t.Errorf("Add returned Title = %q, want %q", p.Title, "My Playlist")
	}
	if p.Channel != "Some Channel" {
		t.Errorf("Add returned Channel = %q, want %q", p.Channel, "Some Channel")
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List returned %d playlists, want 1", len(got))
	}
	if got[0] != p {
		t.Errorf("List[0] = %+v, want %+v", got[0], p)
	}
}

func TestPlaylistDuplicateURLReturnsAlreadySaved(t *testing.T) {
	s := newTestPlaylistStore(t)

	if _, err := s.Add("https://www.youtube.com/playlist?list=PLabc123", "My Playlist", "Some Channel"); err != nil {
		t.Fatalf("first Add: %v", err)
	}
	_, err := s.Add("https://www.youtube.com/playlist?list=PLabc123", "Another Title", "Another Channel")
	if !errors.Is(err, ErrAlreadySaved) {
		t.Errorf("duplicate Add error = %v, want ErrAlreadySaved", err)
	}
}

func TestPlaylistDelete(t *testing.T) {
	s := newTestPlaylistStore(t)

	p, err := s.Add("https://www.youtube.com/playlist?list=PLabc123", "My Playlist", "Some Channel")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Delete(p.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List after Delete: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("List after Delete returned %d playlists, want 0", len(got))
	}
}

func TestPlaylistListNewestFirst(t *testing.T) {
	s := newTestPlaylistStore(t)
	if _, err := s.Add("https://www.youtube.com/playlist?list=PLone", "One", "Ch"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := s.Add("https://www.youtube.com/playlist?list=PLtwo", "Two", "Ch"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 || got[0].Title != "Two" || got[1].Title != "One" {
		t.Errorf("List = %+v, want newest (Two) first", got)
	}
}
