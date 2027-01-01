package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/store"
)

// --- fakes ------------------------------------------------------------------

type fakeBookmarkStore struct {
	bookmarks []store.Bookmark
	err       error
}

func (f fakeBookmarkStore) List() ([]store.Bookmark, error) { return f.bookmarks, f.err }
func (f fakeBookmarkStore) Add(url, title, channel string) (store.Bookmark, error) {
	return store.Bookmark{ID: 1, URL: url, Title: title, Channel: channel}, nil
}
func (f fakeBookmarkStore) Delete(id int64) error { return nil }

type fakeSubscriptionStore struct {
	subs []store.Subscription
	err  error
}

func (f fakeSubscriptionStore) List() ([]store.Subscription, error) { return f.subs, f.err }
func (f fakeSubscriptionStore) Add(url, name string) (store.Subscription, error) {
	return store.Subscription{ID: 1, URL: url, Name: name}, nil
}
func (f fakeSubscriptionStore) Delete(id int64) error { return nil }

type fakePlaylistStore struct {
	playlists []store.Playlist
	err       error
}

func (f fakePlaylistStore) List() ([]store.Playlist, error) { return f.playlists, f.err }
func (f fakePlaylistStore) Add(url, title, channel string) (store.Playlist, error) {
	return store.Playlist{ID: 1, URL: url, Title: title, Channel: channel}, nil
}
func (f fakePlaylistStore) Delete(id int64) error { return nil }

type fakeLocalStore struct {
	locals []store.Local
	err    error
}

func (f fakeLocalStore) List() ([]store.Local, error) { return f.locals, f.err }
func (f fakeLocalStore) Add(path, name string) (store.Local, error) {
	return store.Local{ID: 1, Path: path, Name: name}, nil
}
func (f fakeLocalStore) Delete(id int64) error { return nil }

// fakeQueueStore accumulates enqueued items so tests can assert the write
// path fired; the in-memory items list is appended alongside. Move/Remove/Clear
// mutate items in place, mirroring the concrete store's swap-based semantics.
type fakeQueueStore struct {
	items    []store.QueueItem
	err      error
	enqueued []store.QueueItem
	nextNext []store.QueueItem
}

func (f *fakeQueueStore) List() ([]store.QueueItem, error) { return f.items, f.err }
func (f *fakeQueueStore) Enqueue(item store.QueueItem) (store.QueueItem, error) {
	if f.err != nil {
		return store.QueueItem{}, f.err
	}
	item.ID = int64(len(f.enqueued) + 1)
	f.enqueued = append(f.enqueued, item)
	f.items = append(f.items, item)
	return item, nil
}
func (f *fakeQueueStore) EnqueueNext(item store.QueueItem) (store.QueueItem, error) {
	if f.err != nil {
		return store.QueueItem{}, f.err
	}
	item.ID = int64(len(f.enqueued) + 1)
	f.enqueued = append(f.enqueued, item)
	// Mirror the real store: append, then promote to just after the head.
	f.items = append(f.items, item)
	if len(f.items) > 1 {
		f.items[1], f.items[len(f.items)-1] = f.items[len(f.items)-1], f.items[1]
	}
	return item, nil
}

// MoveUp/MoveDown swap the item with its neighbour, mirroring the concrete
// store's swap/2. The cursor the modal keeps follows the moved id.
func (f *fakeQueueStore) MoveUp(id int64) error   { return f.swapNeighbour(id, -1) }
func (f *fakeQueueStore) MoveDown(id int64) error { return f.swapNeighbour(id, +1) }

func (f *fakeQueueStore) swapNeighbour(id int64, dir int) error {
	idx := -1
	for i, it := range f.items {
		if it.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil
	}
	target := idx + dir
	if target < 0 || target >= len(f.items) {
		return nil // already at the head or tail
	}
	f.items[idx], f.items[target] = f.items[target], f.items[idx]
	return nil
}

func (f *fakeQueueStore) Remove(id int64) error {
	for i, it := range f.items {
		if it.ID == id {
			f.items = append(f.items[:i], f.items[i+1:]...)
			break
		}
	}
	return nil
}

func (f *fakeQueueStore) Clear() error {
	f.items = nil
	return nil
}

type fakeHistoryStore struct {
	items []store.HistoryItem
	err   error
}

func (f fakeHistoryStore) List() ([]store.HistoryItem, error) { return f.items, f.err }
func (f fakeHistoryStore) Record(item store.HistoryItem) (store.HistoryItem, error) {
	return item, nil
}
func (f fakeHistoryStore) UpdateCheckpoint(url string, resumePositionMs, durationMs *int64) error {
	return nil
}
func (f fakeHistoryStore) Remove(id int64) error {
	for i, it := range f.items {
		if it.ID == id {
			f.items = append(f.items[:i], f.items[i+1:]...)
			break
		}
	}
	return nil
}
func (f fakeHistoryStore) Clear() error { return nil }

// removeTrackingHistory records remove/clear calls so the confirm-staged
// actions can be asserted without a real database.
type removeTrackingHistory struct {
	items   []store.HistoryItem
	removed []int64
	cleared int
}

func (f *removeTrackingHistory) List() ([]store.HistoryItem, error) { return f.items, nil }
func (f *removeTrackingHistory) Record(item store.HistoryItem) (store.HistoryItem, error) {
	return item, nil
}
func (f *removeTrackingHistory) UpdateCheckpoint(url string, resumePositionMs, durationMs *int64) error {
	return nil
}
func (f *removeTrackingHistory) Remove(id int64) error {
	f.removed = append(f.removed, id)
	for i, it := range f.items {
		if it.ID == id {
			f.items = append(f.items[:i], f.items[i+1:]...)
			break
		}
	}
	return nil
}
func (f *removeTrackingHistory) Clear() error {
	f.cleared++
	f.items = nil
	return nil
}

// --- tests ------------------------------------------------------------------

func TestInitLoadsContextLists(t *testing.T) {
	bookmarks := []store.Bookmark{{ID: 1, URL: "https://youtu.be/a", Title: "A", Channel: "Ch"}}
	subs := []store.Subscription{{ID: 1, URL: "https://youtube.com/c/x", Name: "X"}}
	playlists := []store.Playlist{{ID: 1, URL: "https://youtube.com/playlist?list=P", Title: "P", Channel: "Ch"}}
	locals := []store.Local{{ID: 1, Path: "/media", Name: "media"}}

	deps := Deps{
		Bookmarks:     fakeBookmarkStore{bookmarks: bookmarks},
		Subscriptions: fakeSubscriptionStore{subs: subs},
		Playlists:     fakePlaylistStore{playlists: playlists},
		Locals:        fakeLocalStore{locals: locals},
		Queue:         &fakeQueueStore{},
		History:       fakeHistoryStore{},
	}

	m, cmd := Init(deps)
	m, _ = m.Update(runCmd(t, cmd))

	if m.View != ViewBookmarks {
		t.Errorf("View = %v, want ViewBookmarks", m.View)
	}
	if m.Mode != ModeList {
		t.Errorf("Mode = %v, want ModeList", m.Mode)
	}
	if len(m.Bookmarks) != 1 || m.Bookmarks[0] != bookmarks[0] {
		t.Errorf("Bookmarks = %v, want %v", m.Bookmarks, bookmarks)
	}
	if len(m.Subscriptions) != 1 || m.Subscriptions[0] != subs[0] {
		t.Errorf("Subscriptions = %v, want %v", m.Subscriptions, subs)
	}
	if len(m.Playlists) != 1 || m.Playlists[0] != playlists[0] {
		t.Errorf("Playlists = %v, want %v", m.Playlists, playlists)
	}
	if len(m.Locals) != 1 || m.Locals[0] != locals[0] {
		t.Errorf("Locals = %v, want %v", m.Locals, locals)
	}
}

func TestInitDefaults(t *testing.T) {
	m, _ := Init(Deps{
		Bookmarks:     fakeBookmarkStore{},
		Subscriptions: fakeSubscriptionStore{},
		Playlists:     fakePlaylistStore{},
		Locals:        fakeLocalStore{},
		Queue:         &fakeQueueStore{},
		History:       fakeHistoryStore{},
		Player:        fakePlayer{},
	})

	if m.Playing != nil {
		t.Errorf("Playing = %v, want nil", m.Playing)
	}
	if m.Selected != 0 {
		t.Errorf("Selected = %d, want 0", m.Selected)
	}
	if m.Filter != "" {
		t.Errorf("Filter = %q, want empty", m.Filter)
	}
	if m.Confirm != nil {
		t.Errorf("Confirm = %v, want nil", m.Confirm)
	}
	if m.Status != nil {
		t.Errorf("Status = %v, want nil", m.Status)
	}
	if m.Deps.Player == nil {
		t.Error("Deps.Player should be carried into the model")
	}
}

func TestInitQueueAndHistoryLoaded(t *testing.T) {
	queue := []store.QueueItem{{ID: 1, Position: 0, Title: "Q", URL: "https://youtu.be/q"}}
	history := []store.HistoryItem{{ID: 1, Title: "H", URL: "https://youtu.be/h"}}

	m, cmd := Init(Deps{
		Bookmarks:     fakeBookmarkStore{},
		Subscriptions: fakeSubscriptionStore{},
		Playlists:     fakePlaylistStore{},
		Locals:        fakeLocalStore{},
		Queue:         &fakeQueueStore{items: queue},
		History:       fakeHistoryStore{items: history},
	})
	m, _ = m.Update(runCmd(t, cmd))

	if len(m.Queue) != 1 || m.Queue[0] != queue[0] {
		t.Errorf("Queue = %v, want %v", m.Queue, queue)
	}
	if len(m.History) != 1 || m.History[0] != history[0] {
		t.Errorf("History = %v, want %v", m.History, history)
	}
}

func TestInitStoreErrorSurfacedInStatus(t *testing.T) {
	sentinel := errors.New("db closed")

	m, cmd := Init(Deps{
		Bookmarks:     fakeBookmarkStore{err: sentinel},
		Subscriptions: fakeSubscriptionStore{},
		Playlists:     fakePlaylistStore{},
		Locals:        fakeLocalStore{locals: []store.Local{{ID: 1, Path: "/media", Name: "media"}}},
		Queue:         &fakeQueueStore{},
		History:       fakeHistoryStore{},
	})
	m, _ = m.Update(runCmd(t, cmd))

	if m.Status == nil {
		t.Fatal("Status = nil, want an error message")
	}
	if !strings.Contains(*m.Status, "bookmarks") || !strings.Contains(*m.Status, sentinel.Error()) {
		t.Errorf("Status = %q, want it to mention bookmarks and %q", *m.Status, sentinel.Error())
	}
	if len(m.Bookmarks) != 0 {
		t.Errorf("Bookmarks = %v, want empty on error", m.Bookmarks)
	}
	// A failing store must not take the others down with it.
	if len(m.Locals) != 1 {
		t.Errorf("Locals = %v, want the healthy store still loaded", m.Locals)
	}
}

type fakePlayer struct{}

func (fakePlayer) Play(ctx context.Context, url string, opts player.Opts) (player.Result, error) {
	return player.Result{}, nil
}
func (fakePlayer) PlayLocal(ctx context.Context, path string, opts player.Opts) (player.Result, error) {
	return player.Result{}, nil
}
func (fakePlayer) Executable() string { return "fakeplayer" }
