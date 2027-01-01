package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestMeasureStoreOps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe.db")
	start := time.Now()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Open+migrate: %v", time.Since(start))
	defer db.Close()

	qs := NewQueueStore(db)
	hs := NewHistoryStore(db)
	bs := NewBookmarkStore(db)
	for i := 0; i < 50; i++ {
		_, _ = qs.Enqueue(QueueItem{Title: "t", URL: "https://youtu.be/x"})
		_, _ = hs.Record(HistoryItem{Title: "t", URL: "https://youtu.be/x"})
		_, _ = bs.Add("https://youtu.be/x", "t", "c")
	}
	n := 100
	start = time.Now()
	for i := 0; i < n; i++ {
		_, _ = qs.List()
	}
	t.Logf("Queue.List(50 rows): %v/op", time.Since(start)/time.Duration(n))
	start = time.Now()
	for i := 0; i < n; i++ {
		_, _ = qs.Enqueue(QueueItem{Title: "t", URL: "https://youtu.be/y"})
	}
	t.Logf("Queue.Enqueue: %v/op", time.Since(start)/time.Duration(n))
	start = time.Now()
	for i := 0; i < n; i++ {
		_ = hs.UpdateCheckpoint("https://youtu.be/x", nil, nil)
	}
	t.Logf("History.UpdateCheckpoint: %v/op", time.Since(start)/time.Duration(n))
	start = time.Now()
	for i := 0; i < n; i++ {
		_, _ = bs.List()
	}
	t.Logf("Bookmark.List(50 rows): %v/op", time.Since(start)/time.Duration(n))
}

func TestMeasureHistoryListLarge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe2.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hs := NewHistoryStore(db)
	for i := 0; i < 2000; i++ {
		_, _ = hs.Record(HistoryItem{Title: "t", URL: "https://youtu.be/" + string(rune('a'+i%26)) + string(rune('0'+i%10)) + string(rune('0'+(i/10)%10)) + string(rune('0'+(i/100)%10)) + string(rune('0'+(i/1000)%10)) + "xxxxx"})
	}
	start := time.Now()
	list, err := hs.List()
	t.Logf("History.List(%d rows): %v", len(list), time.Since(start))
	if err != nil {
		t.Fatal(err)
	}
}
