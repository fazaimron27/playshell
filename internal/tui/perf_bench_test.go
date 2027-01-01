package tui

import (
	"fmt"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

func benchModel() Model {
	var bms []store.Bookmark
	for i := 0; i < 100; i++ {
		bms = append(bms, store.Bookmark{ID: int64(i + 1), URL: fmt.Sprintf("https://youtu.be/v%011d", i), Title: fmt.Sprintf("Video title number %d with some length", i), Channel: "Some Channel Name"})
	}
	return Model{Mode: ModeList, View: ViewBookmarks, Width: 100, Height: 30, Bookmarks: bms, Selected: 50}
}

func BenchmarkViewList100(b *testing.B) {
	m := benchModel()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkViewVideos100(b *testing.B) {
	var vs []source.Video
	for i := 0; i < 100; i++ {
		d, v := 125, 12400
		vs = append(vs, source.Video{ID: "v", Title: fmt.Sprintf("Video title number %d with some length", i), URL: "https://youtu.be/x", Duration: &d, Views: &v})
	}
	m := Model{Mode: ModeVideos, View: ViewSubscriptions, Width: 100, Height: 30, Videos: vs, Selected: 50}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkViewPlayingStrip(b *testing.B) {
	m := benchModel()
	m.Playing = &Playing{Title: "A long video title", Player: "mpv"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkViewHelp(b *testing.B) {
	m := benchModel()
	m.Mode = ModeHelp
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkViewFilter100(b *testing.B) {
	m := benchModel()
	m.Mode = ModeFilter
	m.FilterReturn = ModeList
	m.Filter = "title"
	m.Input = "title"
	m.InputCursor = 5
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkKeyMove(b *testing.B) {
	m := benchModel()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
}

func BenchmarkTypingFilter(b *testing.B) {
	m := benchModel()
	m.Mode = ModeFilter
	m.FilterReturn = ModeList
	m.Filter = "title"
	m.Input = "title"
	m.InputCursor = 5
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
		m.Input = "title"
		m.InputCursor = 5
		m.Filter = "title"
	}
}

func TestMeasureViewAndUpdate(t *testing.T) {
	m := benchModel()
	n := 200
	start := time.Now()
	for i := 0; i < n; i++ {
		_ = View(m)
	}
	t.Logf("View(list100): %v/op", time.Since(start)/time.Duration(n))
	start = time.Now()
	for i := 0; i < n; i++ {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
	t.Logf("Update(j): %v/op", time.Since(start)/time.Duration(n))
}

func BenchmarkViewList100TrueColor(b *testing.B) {
	old := lipglossProfile()
	setTrueColorProfile()
	defer restoreProfile(old)
	m := benchModel()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkViewVideos100TrueColor(b *testing.B) {
	old := lipglossProfile()
	setTrueColorProfile()
	defer restoreProfile(old)
	var vs []source.Video
	for i := 0; i < 100; i++ {
		d, v := 125, 12400
		vs = append(vs, source.Video{ID: "v", Title: fmt.Sprintf("Video title number %d with some length", i), URL: "https://youtu.be/x", Duration: &d, Views: &v})
	}
	m := Model{Mode: ModeVideos, View: ViewSubscriptions, Width: 100, Height: 30, Videos: vs, Selected: 50}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkViewList100Wide(b *testing.B) {
	old := lipglossProfile()
	setTrueColorProfile()
	defer restoreProfile(old)
	m := benchModel()
	m.Width = 200
	m.Height = 60
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkViewHistory10k(b *testing.B) {
	old := lipglossProfile()
	setTrueColorProfile()
	defer restoreProfile(old)
	var hs []store.HistoryItem
	for i := 0; i < 10000; i++ {
		hs = append(hs, store.HistoryItem{ID: int64(i + 1), Title: fmt.Sprintf("Watched video number %d", i), URL: fmt.Sprintf("https://youtu.be/h%011d", i), PlayedAt: time.Now().Add(-time.Duration(i) * time.Minute)})
	}
	m := Model{Mode: ModeHistory, View: ViewBookmarks, Width: 100, Height: 30, History: hs, HistorySelected: 5000}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkMoveHistory10k(b *testing.B) {
	var hs []store.HistoryItem
	for i := 0; i < 10000; i++ {
		hs = append(hs, store.HistoryItem{ID: int64(i + 1), Title: fmt.Sprintf("Watched video number %d", i), URL: fmt.Sprintf("https://youtu.be/h%011d", i), PlayedAt: time.Now().Add(-time.Duration(i) * time.Minute)})
	}
	m := Model{Mode: ModeHistory, View: ViewBookmarks, Width: 100, Height: 30, History: hs, HistorySelected: 5000}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	}
}

func BenchmarkViewBookmarks1k(b *testing.B) {
	old := lipglossProfile()
	setTrueColorProfile()
	defer restoreProfile(old)
	var bms []store.Bookmark
	for i := 0; i < 1000; i++ {
		bms = append(bms, store.Bookmark{ID: int64(i + 1), URL: "https://youtu.be/x", Title: fmt.Sprintf("Video title number %d with some length", i), Channel: "Some Channel Name"})
	}
	m := Model{Mode: ModeList, View: ViewBookmarks, Width: 100, Height: 30, Bookmarks: bms, Selected: 500}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}

func BenchmarkViewBookmarks10kFiltered(b *testing.B) {
	old := lipglossProfile()
	setTrueColorProfile()
	defer restoreProfile(old)
	var bms []store.Bookmark
	for i := 0; i < 10000; i++ {
		bms = append(bms, store.Bookmark{ID: int64(i + 1), URL: fmt.Sprintf("https://youtu.be/%011d", i), Title: fmt.Sprintf("Bookmark title %d", i), Channel: "Channel"})
	}
	m := Model{Mode: ModeList, View: ViewBookmarks, Width: 100, Height: 30, Bookmarks: bms, Filter: "title 9"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = View(m)
	}
}
