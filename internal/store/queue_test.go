package store

import (
	"path/filepath"
	"testing"
)

// newTestQueueStore opens a real throwaway SQLite DB via Open (so the
// embedded migrations run and the queue_items table exists) and returns a
// QueueStore backed by it. No mocks — the store is exercised against the
// same schema production uses.
func newTestQueueStore(t *testing.T) *QueueStore {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "playshell.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewQueueStore(db)
}

func TestQueueEnqueueTailAppends(t *testing.T) {
	s := newTestQueueStore(t)

	author := "Some Channel"
	first, err := s.Enqueue(QueueItem{Title: "Video A", URL: "https://youtu.be/aaa", Author: &author, Local: false})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if first.ID == 0 {
		t.Errorf("Enqueue returned ID = %d, want nonzero", first.ID)
	}
	if first.Position != 1 {
		t.Errorf("Enqueue on empty queue returned Position = %d, want 1 (max+1 with empty max = 0)", first.Position)
	}
	if first.Author == nil || *first.Author != "Some Channel" {
		t.Errorf("Enqueue returned Author = %v, want pointer to %q", first.Author, "Some Channel")
	}

	second, err := s.Enqueue(QueueItem{Title: "Video B", URL: "https://youtu.be/bbb", Local: true})
	if err != nil {
		t.Fatalf("Enqueue second: %v", err)
	}
	if second.Position != 2 {
		t.Errorf("Enqueue second returned Position = %d, want 2", second.Position)
	}
	if second.Author != nil {
		t.Errorf("Enqueue second returned Author = %v, want nil", *second.Author)
	}

	third, err := s.Enqueue(QueueItem{Title: "Video C", URL: "https://youtu.be/ccc"})
	if err != nil {
		t.Fatalf("Enqueue third: %v", err)
	}
	if third.Position != 3 {
		t.Errorf("Enqueue third returned Position = %d, want 3", third.Position)
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("List returned %d items, want 3", len(got))
	}
	wantPositions := []int{1, 2, 3}
	for i, want := range wantPositions {
		if got[i].Position != want {
			t.Errorf("List[%d].Position = %d, want %d (ordered by position)", i, got[i].Position, want)
		}
	}
	if got[0].Title != "Video A" || got[1].Title != "Video B" || got[2].Title != "Video C" {
		t.Errorf("List titles out of order: %q, %q, %q", got[0].Title, got[1].Title, got[2].Title)
	}
}

func TestQueueEnqueueNextLandsAfterHead(t *testing.T) {
	s := newTestQueueStore(t)

	head, err := s.Enqueue(QueueItem{Title: "Head", URL: "https://youtu.be/head"})
	if err != nil {
		t.Fatalf("Enqueue head: %v", err)
	}
	if _, err := s.Enqueue(QueueItem{Title: "Tail", URL: "https://youtu.be/tail"}); err != nil {
		t.Fatalf("Enqueue tail: %v", err)
	}

	next, err := s.EnqueueNext(QueueItem{Title: "Next", URL: "https://youtu.be/next"})
	if err != nil {
		t.Fatalf("EnqueueNext: %v", err)
	}
	if next.Position != 2 {
		t.Errorf("EnqueueNext returned Position = %d, want 2 (just after head at 1)", next.Position)
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("List returned %d items, want 3", len(got))
	}
	// Head stays at position 1; Next sits at index 1; the previous tail is
	// pushed back but keeps its place relative to the others.
	if got[0].ID != head.ID || got[0].Position != 1 {
		t.Errorf("List[0] = %+v (pos %d), want head %+v at position 1", got[0], got[0].Position, head)
	}
	if got[1].Title != "Next" {
		t.Errorf("List[1].Title = %q, want %q", got[1].Title, "Next")
	}
	if got[2].Title != "Tail" {
		t.Errorf("List[2].Title = %q, want %q", got[2].Title, "Tail")
	}
}

func TestQueueEnqueueNextOnEmptyQueueBecomesHead(t *testing.T) {
	s := newTestQueueStore(t)

	item, err := s.EnqueueNext(QueueItem{Title: "Solo", URL: "https://youtu.be/solo"})
	if err != nil {
		t.Fatalf("EnqueueNext on empty queue: %v", err)
	}
	if item.Position != 1 {
		t.Errorf("EnqueueNext on empty queue returned Position = %d, want 1", item.Position)
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].ID != item.ID {
		t.Errorf("List after EnqueueNext on empty queue = %+v, want single item %d", got, item.ID)
	}
}

func TestQueueMoveUpAndDownSwapPositions(t *testing.T) {
	s := newTestQueueStore(t)

	var ids []int64
	for _, title := range []string{"A", "B", "C"} {
		item, err := s.Enqueue(QueueItem{Title: title, URL: "https://youtu.be/" + title})
		if err != nil {
			t.Fatalf("Enqueue %s: %v", title, err)
		}
		ids = append(ids, item.ID)
	}

	// Move C up: it swaps with B.
	if err := s.MoveUp(ids[2]); err != nil {
		t.Fatalf("MoveUp: %v", err)
	}
	got, err := s.List()
	if err != nil {
		t.Fatalf("List after MoveUp: %v", err)
	}
	if got[0].Title != "A" || got[1].Title != "C" || got[2].Title != "B" {
		t.Errorf("after MoveUp(C): titles = %q, %q, %q; want A, C, B", got[0].Title, got[1].Title, got[2].Title)
	}

	// Move C back down: it swaps with B again.
	if err := s.MoveDown(ids[2]); err != nil {
		t.Fatalf("MoveDown: %v", err)
	}
	got, err = s.List()
	if err != nil {
		t.Fatalf("List after MoveDown: %v", err)
	}
	if got[0].Title != "A" || got[1].Title != "B" || got[2].Title != "C" {
		t.Errorf("after MoveDown(C): titles = %q, %q, %q; want A, B, C", got[0].Title, got[1].Title, got[2].Title)
	}

	// MoveUp on the head is a no-op, not an error.
	if err := s.MoveUp(ids[0]); err != nil {
		t.Errorf("MoveUp(head): %v", err)
	}
	// MoveDown on the tail is a no-op, not an error.
	if err := s.MoveDown(ids[2]); err != nil {
		t.Errorf("MoveDown(tail): %v", err)
	}
	got, err = s.List()
	if err != nil {
		t.Fatalf("List after no-op moves: %v", err)
	}
	if got[0].Title != "A" || got[1].Title != "B" || got[2].Title != "C" {
		t.Errorf("after no-op moves: titles = %q, %q, %q; want A, B, C unchanged", got[0].Title, got[1].Title, got[2].Title)
	}
}

func TestQueueAllowsDuplicates(t *testing.T) {
	s := newTestQueueStore(t)

	url := "https://youtu.be/dup"
	first, err := s.Enqueue(QueueItem{Title: "Same Video", URL: url})
	if err != nil {
		t.Fatalf("first Enqueue: %v", err)
	}
	second, err := s.Enqueue(QueueItem{Title: "Same Video", URL: url})
	if err != nil {
		t.Fatalf("duplicate Enqueue: %v", err)
	}
	if second.ID == first.ID {
		t.Errorf("duplicate Enqueue reused ID %d; want distinct rows", second.ID)
	}

	got, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("List returned %d items, want 2 (duplicates allowed)", len(got))
	}
	if got[0].URL != url || got[1].URL != url {
		t.Errorf("duplicate rows lost the URL: %q, %q; want both %q", got[0].URL, got[1].URL, url)
	}
}

func TestQueueRemoveAndClear(t *testing.T) {
	s := newTestQueueStore(t)

	var ids []int64
	for _, title := range []string{"A", "B", "C"} {
		item, err := s.Enqueue(QueueItem{Title: title, URL: "https://youtu.be/" + title})
		if err != nil {
			t.Fatalf("Enqueue %s: %v", title, err)
		}
		ids = append(ids, item.ID)
	}

	if err := s.Remove(ids[1]); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	got, err := s.List()
	if err != nil {
		t.Fatalf("List after Remove: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("List after Remove returned %d items, want 2", len(got))
	}
	if got[0].Title != "A" || got[1].Title != "C" {
		t.Errorf("after Remove(B): titles = %q, %q; want A, C", got[0].Title, got[1].Title)
	}

	// Removing an id that is already gone is a no-op, mirroring
	// Playmark.Queue.remove_by_id/1.
	if err := s.Remove(ids[1]); err != nil {
		t.Errorf("Remove(already-removed id): %v", err)
	}

	if err := s.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	got, err = s.List()
	if err != nil {
		t.Fatalf("List after Clear: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("List after Clear returned %d items, want 0", len(got))
	}
}
