package tui

import (
	"testing"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

func TestPageStep(t *testing.T) {
	if got := pageStep(); got != 10 {
		t.Errorf("pageStep() = %d, want 10 (fixed step, no terminal height in TUI state)", got)
	}
}

func TestClamp(t *testing.T) {
	tests := []struct {
		name        string
		i, min, max int
		want        int
	}{
		{"below the low end", -1, 0, 10, 0},
		{"above the high end", 11, 0, 10, 10},
		{"inside the range", 5, 0, 10, 5},
		{"at the low end", 0, 0, 10, 0},
		{"at the high end", 10, 0, 10, 10},
		{"single-slot range", 7, 3, 3, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clamp(tt.i, tt.min, tt.max); got != tt.want {
				t.Errorf("clamp(%d, %d, %d) = %d, want %d", tt.i, tt.min, tt.max, got, tt.want)
			}
		})
	}
}

func TestClampIndex(t *testing.T) {
	tests := []struct {
		name   string
		index  int
		length int
		want   int
	}{
		{"inside a long list", 4, 25, 4},
		{"past the end clamps to the last slot", 30, 25, 24},
		{"negative clamps to the first slot", -2, 25, 0},
		{"empty list clamps to zero, not -1", 3, 0, 0},
		{"one-row list", 5, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampIndex(tt.index, tt.length); got != tt.want {
				t.Errorf("clampIndex(%d, %d) = %d, want %d", tt.index, tt.length, got, tt.want)
			}
		})
	}
}

func TestJumpIndex(t *testing.T) {
	tests := []struct {
		name   string
		target jumpTarget
		length int
		want   int
		wantOK bool
	}{
		{"top of a long list", jumpTop, 25, 0, true},
		{"bottom of a long list", jumpBottom, 25, 24, true},
		{"bottom of a single-row list", jumpBottom, 1, 0, true},
		{"top of an empty list", jumpTop, 0, 0, false},
		{"bottom of an empty list", jumpBottom, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := jumpIndex(tt.target, tt.length)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("jumpIndex(%q, %d) = (%d, %v), want (%d, %v)",
					tt.target, tt.length, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestPlayableVideo(t *testing.T) {
	t.Run("builds the source-agnostic play item", func(t *testing.T) {
		v := source.Video{
			Title:  "Go intro",
			URL:    "https://www.youtube.com/watch?v=abc",
			Author: strPtr("Faza"),
		}
		got := playableVideo(v)
		if got.Title != "Go intro" || got.URL != "https://www.youtube.com/watch?v=abc" {
			t.Errorf("playableVideo = %+v, want title %q and url %q", got, "Go intro", "https://www.youtube.com/watch?v=abc")
		}
		if got.Author == nil || *got.Author != "Faza" {
			t.Errorf("playableVideo author = %v, want %q", got.Author, "Faza")
		}
		if got.Local {
			t.Error("playableVideo local = true, want false (local files enter the play path through their own entries)")
		}
	})
	t.Run("author nil stays nil", func(t *testing.T) {
		got := playableVideo(source.Video{Title: "No author", URL: "https://youtu.be/x"})
		if got.Author != nil {
			t.Errorf("playableVideo author = %q, want nil", *got.Author)
		}
	})
}

func TestItemAuthor(t *testing.T) {
	tests := []struct {
		name string
		item any
		want *string
	}{
		{"video author", source.Video{Author: strPtr("Faza")}, strPtr("Faza")},
		{"video without author", source.Video{}, nil},
		{"bookmark channel", store.Bookmark{Channel: "Dojo"}, strPtr("Dojo")},
		{"playlist channel", store.Playlist{Channel: "Dojo"}, strPtr("Dojo")},
		{"queue item author", store.QueueItem{Author: strPtr("Faza")}, strPtr("Faza")},
		{"history item author", store.HistoryItem{Author: strPtr("Faza")}, strPtr("Faza")},
		{"history item without author", store.HistoryItem{}, nil},
		{"local entry has neither", source.LocalEntry{Name: "clip.mp4"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := itemAuthor(tt.item)
			if tt.want == nil {
				if got != nil {
					t.Errorf("itemAuthor(%T) = %q, want nil", tt.item, *got)
				}
				return
			}
			if got == nil || *got != *tt.want {
				t.Errorf("itemAuthor(%T) = %v, want %q", tt.item, got, *tt.want)
			}
		})
	}
}
