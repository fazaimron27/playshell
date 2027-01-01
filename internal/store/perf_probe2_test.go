package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestMeasureHistoryList10k(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe3.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hs := NewHistoryStore(db)
	for i := 0; i < 10000; i++ {
		_, _ = hs.Record(HistoryItem{Title: "t", URL: fmt.Sprintf("https://youtu.be/%011d", i)})
	}
	start := time.Now()
	list, err := hs.List()
	t.Logf("History.List(%d rows): %v", len(list), time.Since(start))
	if err != nil {
		t.Fatal(err)
	}
}
