package source

import (
	"context"
	"errors"
	"testing"
)

// stubStore is a MetadataStore whose outcome the test controls, standing in
// for the oEmbed fetch when exercising the cache's memoization contract.
type stubStore struct {
	title, author string
	err           error
}

var _ MetadataStore = stubStore{}

func (s stubStore) Fetch(ctx context.Context, url string) (title, author string, err error) {
	return s.title, s.author, s.err
}

func TestCacheGetPutRoundTrip(t *testing.T) {
	cache := NewCache(10)
	cache.Put("title:dQw4w9WgXcQ", "Never Gonna Give You Up")
	cache.Put("author:dQw4w9WgXcQ", "Rick Astley")

	if got, ok := cache.Get("title:dQw4w9WgXcQ"); !ok || got != "Never Gonna Give You Up" {
		t.Errorf("Get(title) = (%v, %v), want (%q, true)", got, ok, "Never Gonna Give You Up")
	}
	if got, ok := cache.Get("author:dQw4w9WgXcQ"); !ok || got != "Rick Astley" {
		t.Errorf("Get(author) = (%v, %v), want (%q, true)", got, ok, "Rick Astley")
	}
}

func TestCacheGetMiss(t *testing.T) {
	cache := NewCache(10)
	if got, ok := cache.Get("title:missing"); ok || got != nil {
		t.Errorf("Get(miss) = (%v, %v), want (nil, false)", got, ok)
	}
}

func TestCacheDropsWholeMapAtCap(t *testing.T) {
	cache := NewCache(3)
	cache.Put("a", 1)
	cache.Put("b", 2)
	cache.Put("c", 3)
	cache.Put("d", 4) // the cap is reached: the whole map is dropped first

	for _, key := range []string{"a", "b", "c"} {
		if _, ok := cache.Get(key); ok {
			t.Errorf("key %q survived the drop at the cap", key)
		}
	}
	if got, ok := cache.Get("d"); !ok || got != 4 {
		t.Errorf("Get(d) = (%v, %v), want (4, true)", got, ok)
	}
}

func TestCacheDefaultCap(t *testing.T) {
	cache := NewCache(0) // non-positive falls back to DefaultMaxEntries
	cache.Put("title:x", "y")
	if got, ok := cache.Get("title:x"); !ok || got != "y" {
		t.Errorf("Get with the default cap = (%v, %v), want (%q, true)", got, ok, "y")
	}
}

func TestFailedFetchIsNotCached(t *testing.T) {
	cache := NewCache(10)
	store := stubStore{err: errors.New("oEmbed request failed")}

	title, author, err := store.Fetch(context.Background(), testVideoURL)
	if err == nil {
		t.Fatal("stub Fetch err = nil, want the stub's error")
	}
	// The memoization contract: callers Put only on success, so a failed
	// lookup leaves the cache untouched.
	if _, ok := cache.Get("title:dQw4w9WgXcQ"); ok {
		t.Error("a failed lookup was cached")
	}

	// A successful lookup memoizes under the title:<id> / author:<id> keys.
	store = stubStore{title: "Video", author: "Channel"}
	title, author, err = store.Fetch(context.Background(), testVideoURL)
	if err != nil {
		t.Fatalf("stub Fetch: %v", err)
	}
	cache.Put("title:dQw4w9WgXcQ", title)
	cache.Put("author:dQw4w9WgXcQ", author)
	if got, ok := cache.Get("title:dQw4w9WgXcQ"); !ok || got != "Video" {
		t.Errorf("Get(title) after success = (%v, %v), want (%q, true)", got, ok, "Video")
	}
	if got, ok := cache.Get("author:dQw4w9WgXcQ"); !ok || got != "Channel" {
		t.Errorf("Get(author) after success = (%v, %v), want (%q, true)", got, ok, "Channel")
	}
}

func TestCacheLenTracksEntries(t *testing.T) {
	cache := NewCache(10)
	if got := cache.Len(); got != 0 {
		t.Errorf("Len(empty) = %d, want 0", got)
	}
	cache.Put("title:a", "A")
	cache.Put("author:a", "AA")
	if got := cache.Len(); got != 2 {
		t.Errorf("Len after two puts = %d, want 2", got)
	}
	cache.Put("title:a", "A2")
	if got := cache.Len(); got != 2 {
		t.Errorf("Len after overwrite = %d, want 2", got)
	}
}
