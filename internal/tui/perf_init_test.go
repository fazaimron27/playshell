package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/fazaimron27/playshell/internal/store"
)

func TestMeasureOpenHistory10k(t *testing.T) {
	var hs []store.HistoryItem
	for i := 0; i < 10000; i++ {
		hs = append(hs, store.HistoryItem{ID: int64(i + 1), Title: fmt.Sprintf("Watched %d", i), URL: fmt.Sprintf("https://youtu.be/%011d", i), PlayedAt: time.Now()})
	}
	m := browseModel(t, smokeDeps())
	m.Deps.History = fakeHistoryStore{items: hs}
	start := time.Now()
	h, cmd := openHistory(m)
	_ = cmd()
	t.Logf("openHistory(10k fake rows): %v mode=%v", time.Since(start), h.Mode)
}
