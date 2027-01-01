package store

import (
	"errors"
	"path/filepath"
	"testing"
)

// newTestLocalStore opens a real throwaway SQLite DB via Open (so the embedded
// migrations run and the locals table exists) and returns a LocalStore backed
// by it. No mocks — the store is exercised against the same schema production
// uses.
func newTestLocalStore(t *testing.T) *LocalStore {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "playshell.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewLocalStore(db)
}

func TestLocalAddListRoundTrip(t *testing.T) {
	s := newTestLocalStore(t)

	l, err := s.Add("/home/user/Movies", "Movies")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if l.ID == 0 {
		t.Errorf("Add returned ID = %d, want nonzero", l.ID)
	}
	if l.Path != "/home/user/Movies" {
		t.Errorf("Add returned Path = %q, want %q", l.Path, "/home/user/Movies")
	}
	if l.Name != "Movies" {
		t.Errorf("Add returned Name = %q, want %q", l.Name, "Movies")
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List returned %d locals, want 1", len(got))
	}
	if got[0] != l {
		t.Errorf("List[0] = %+v, want %+v", got[0], l)
	}
}

func TestLocalDuplicatePathReturnsAlreadySaved(t *testing.T) {
	s := newTestLocalStore(t)

	if _, err := s.Add("/home/user/Movies", "Movies"); err != nil {
		t.Fatalf("first Add: %v", err)
	}
	_, err := s.Add("/home/user/Movies", "Movies Again")
	if !errors.Is(err, ErrAlreadySaved) {
		t.Errorf("duplicate Add error = %v, want ErrAlreadySaved", err)
	}
}

func TestLocalDelete(t *testing.T) {
	s := newTestLocalStore(t)

	l, err := s.Add("/home/user/Movies", "Movies")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Delete(l.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List after Delete: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("List after Delete returned %d locals, want 0", len(got))
	}
}

func TestLocalListNewestFirst(t *testing.T) {
	s := newTestLocalStore(t)
	if _, err := s.Add("/media/one", "one"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := s.Add("/media/two", "two"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 || got[0].Name != "two" || got[1].Name != "one" {
		t.Errorf("List = %+v, want newest (two) first", got)
	}
}
