package store

import (
	"errors"
	"path/filepath"
	"testing"
)

// newTestSubscriptionStore opens a real throwaway SQLite DB via Open (so the
// embedded migrations run and the subscriptions table exists) and returns a
// SubscriptionStore backed by it. No mocks.
func newTestSubscriptionStore(t *testing.T) *SubscriptionStore {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "playshell.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewSubscriptionStore(db)
}

func TestSubscriptionAddListRoundTrip(t *testing.T) {
	s := newTestSubscriptionStore(t)

	sub, err := s.Add("https://www.youtube.com/channel/UCabc123", "Some Channel")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if sub.ID == 0 {
		t.Errorf("Add returned ID = %d, want nonzero", sub.ID)
	}
	if sub.URL != "https://www.youtube.com/channel/UCabc123" {
		t.Errorf("Add returned URL = %q, want %q", sub.URL, "https://www.youtube.com/channel/UCabc123")
	}
	if sub.Name != "Some Channel" {
		t.Errorf("Add returned Name = %q, want %q", sub.Name, "Some Channel")
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List returned %d subscriptions, want 1", len(got))
	}
	if got[0] != sub {
		t.Errorf("List[0] = %+v, want %+v", got[0], sub)
	}
}

func TestSubscriptionDuplicateURLReturnsAlreadySaved(t *testing.T) {
	s := newTestSubscriptionStore(t)

	if _, err := s.Add("https://www.youtube.com/channel/UCabc123", "Some Channel"); err != nil {
		t.Fatalf("first Add: %v", err)
	}
	_, err := s.Add("https://www.youtube.com/channel/UCabc123", "Renamed Channel")
	if !errors.Is(err, ErrAlreadySaved) {
		t.Errorf("duplicate Add error = %v, want ErrAlreadySaved", err)
	}
}

func TestSubscriptionDelete(t *testing.T) {
	s := newTestSubscriptionStore(t)

	sub, err := s.Add("https://www.youtube.com/channel/UCabc123", "Some Channel")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Delete(sub.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List after Delete: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("List after Delete returned %d subscriptions, want 0", len(got))
	}
}

func TestSubscriptionListSortedByNameAscending(t *testing.T) {
	s := newTestSubscriptionStore(t)
	if _, err := s.Add("https://www.youtube.com/channel/UCzeta", "Zeta"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := s.Add("https://www.youtube.com/channel/UCalpha", "Alpha"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := s.Add("https://www.youtube.com/channel/UCmiddle", "Middle"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 3 || got[0].Name != "Alpha" || got[1].Name != "Middle" || got[2].Name != "Zeta" {
		t.Errorf("List = %+v, want Alpha, Middle, Zeta", got)
	}
}
