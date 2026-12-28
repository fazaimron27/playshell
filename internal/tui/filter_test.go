package tui

import (
	"testing"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

func TestEffectiveMode(t *testing.T) {
	tests := []struct {
		name       string
		mode       Mode
		returnMode Mode
		want       Mode
	}{
		{"filter over videos resolves to videos", ModeFilter, ModeVideos, ModeVideos},
		{"filter over a base list resolves to it", ModeFilter, ModeList, ModeList},
		{"confirm over a base list resolves to it", ModeConfirm, ModeList, ModeList},
		{"confirm over videos resolves to videos", ModeConfirm, ModeVideos, ModeVideos},
		{"plain mode passes through", ModeVideos, ModeList, ModeVideos},
		{"list mode passes through", ModeList, ModeFilter, ModeList},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := effectiveMode(tt.mode, tt.returnMode); got != tt.want {
				t.Errorf("effectiveMode(%q, %q) = %q, want %q", tt.mode, tt.returnMode, got, tt.want)
			}
		})
	}
}

func TestNarrowVideos(t *testing.T) {
	rows := []source.Video{
		{Title: "Go for it"},
		{Title: "Rust intro"},
		{Title: "go deep"},
		{Title: "Python basics"},
	}
	got := narrow(rows, "go", videoFields())
	if len(got) != 2 {
		t.Fatalf("narrow(videos, %q) kept %d rows, want 2: %+v", "go", len(got), got)
	}
	if got[0].Title != "Go for it" || got[1].Title != "go deep" {
		t.Errorf("narrow kept %q and %q, want %q and %q", got[0].Title, got[1].Title, "Go for it", "go deep")
	}
}

func TestNarrowEmptyTerm(t *testing.T) {
	rows := []source.Video{{Title: "A"}, {Title: "B"}, {Title: "C"}}
	got := narrow(rows, "", videoFields())
	if len(got) != len(rows) {
		t.Errorf("narrow with empty term kept %d rows, want all %d", len(got), len(rows))
	}
}

func TestNarrowBookmarkFields(t *testing.T) {
	rows := []store.Bookmark{
		{Title: "Elixir school", Channel: "Dojo"},
		{Title: "Go talk", Channel: "Faza"},
		{Title: "Rust conf", Channel: "Conf"},
	}
	tests := []struct {
		name string
		term string
		want []string
	}{
		{"matches title", "elixir", []string{"Elixir school"}},
		{"matches channel case-insensitively", "FAZA", []string{"Go talk"}},
		{"no match keeps nothing", "zzz", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := narrow(rows, tt.term, bookmarkFields())
			if len(got) != len(tt.want) {
				t.Fatalf("narrow(bookmarks, %q) kept %d rows, want %d", tt.term, len(got), len(tt.want))
			}
			for i, row := range got {
				if row.Title != tt.want[i] {
					t.Errorf("narrow(bookmarks, %q)[%d] = %q, want %q", tt.term, i, row.Title, tt.want[i])
				}
			}
		})
	}
}

func TestNarrowSubscriptionFields(t *testing.T) {
	rows := []store.Subscription{
		{Name: "Faza", URL: "https://youtube.com/faza"},
		{Name: "Dojo", URL: "https://youtube.com/dojo"},
	}
	tests := []struct {
		name string
		term string
		want []string
	}{
		{"matches name", "dojo", []string{"Dojo"}},
		{"matches url", "youtube.com/faza", []string{"Faza"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := narrow(rows, tt.term, subscriptionFields())
			if len(got) != len(tt.want) {
				t.Fatalf("narrow(subscriptions, %q) kept %d rows, want %d", tt.term, len(got), len(tt.want))
			}
			for i, row := range got {
				if row.Name != tt.want[i] {
					t.Errorf("narrow(subscriptions, %q)[%d] = %q, want %q", tt.term, i, row.Name, tt.want[i])
				}
			}
		})
	}
}

func TestNarrowPlaylistFields(t *testing.T) {
	rows := []store.Playlist{
		{Title: "Elixir courses", Channel: "Dojo"},
		{Title: "Go talks", Channel: "Faza"},
	}
	tests := []struct {
		name string
		term string
		want []string
	}{
		{"matches title", "courses", []string{"Elixir courses"}},
		{"matches channel", "faza", []string{"Go talks"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := narrow(rows, tt.term, playlistFields())
			if len(got) != len(tt.want) {
				t.Fatalf("narrow(playlists, %q) kept %d rows, want %d", tt.term, len(got), len(tt.want))
			}
			for i, row := range got {
				if row.Title != tt.want[i] {
					t.Errorf("narrow(playlists, %q)[%d] = %q, want %q", tt.term, i, row.Title, tt.want[i])
				}
			}
		})
	}
}

func TestNarrowLocalFields(t *testing.T) {
	rows := []store.Local{
		{Name: "Videos", Path: "/home/faza/videos"},
		{Name: "Music", Path: "/home/faza/music"},
	}
	tests := []struct {
		name string
		term string
		want []string
	}{
		{"matches name", "videos", []string{"Videos"}},
		{"matches path", "/home/faza/music", []string{"Music"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := narrow(rows, tt.term, localFields())
			if len(got) != len(tt.want) {
				t.Fatalf("narrow(locals, %q) kept %d rows, want %d", tt.term, len(got), len(tt.want))
			}
			for i, row := range got {
				if row.Name != tt.want[i] {
					t.Errorf("narrow(locals, %q)[%d] = %q, want %q", tt.term, i, row.Name, tt.want[i])
				}
			}
		})
	}
}

func TestNarrowVideoMatchesTitleOnly(t *testing.T) {
	rows := []source.Video{
		{Title: "Go talk", Author: strPtr("Faza")},
		{Title: "Rust deep dive", Author: strPtr("Dojo")},
	}
	got := narrow(rows, "faza", videoFields())
	if len(got) != 0 {
		t.Errorf("narrow(videos, %q) kept %d rows, want 0 — author is not a videos match field", "faza", len(got))
	}
}
