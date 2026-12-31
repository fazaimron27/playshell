package source

import "sync"

// DefaultMaxEntries is the cache's crude size cap, mirroring playmark's
// Playmark.Cache @max_entries.
const DefaultMaxEntries = 2000

// Cache is a generic in-memory key/value cache mirroring Playmark.Cache: a
// map guarded by a sync.RWMutex whose size cap is crude on purpose — at
// maxEntries the whole map is dropped rather than tracking an LRU, because
// cached values are cheap to rebuild and this is a single-user local app.
//
// Callers own their own key scheme (playmark uses "title:<id>" and
// "author:<id>") and should memoize only effectively immutable values, or
// values where a stale read is harmless. A failed lookup is not cached:
// callers Put only on success.
type Cache struct {
	mu         sync.RWMutex
	entries    map[string]any
	maxEntries int
}

// NewCache returns a Cache holding at most maxEntries entries; a
// non-positive maxEntries falls back to DefaultMaxEntries.
func NewCache(maxEntries int) *Cache {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxEntries
	}
	return &Cache{
		entries:    make(map[string]any),
		maxEntries: maxEntries,
	}
}

// Get returns the value stored under key and whether it was present.
func (c *Cache) Get(key string) (any, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	value, ok := c.entries[key]
	return value, ok
}

// Len returns how many entries the cache currently holds. Used by
// `playshell debug --mem` to show the title cache's footprint.
func (c *Cache) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}

// Put stores value under key. When the cache already holds maxEntries
// entries, the whole map is dropped first — the crude bound, mirroring
// playmark's Cache.
func (c *Cache) Put(key string, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.maxEntries {
		c.entries = make(map[string]any)
	}
	c.entries[key] = value
}
