package tui

import (
	"errors"
	"fmt"
	"testing"

	"github.com/fazaimron27/playshell/internal/store"
)

func TestCountWithLabel(t *testing.T) {
	tests := []struct {
		name     string
		items    []int
		singular string
		plural   string
		want     string
	}{
		{"empty uses plural", nil, "video", "", "0 videos"},
		{"one uses singular", []int{1}, "video", "", "1 video"},
		{"many uses plural", []int{1, 2, 3}, "video", "", "3 videos"},
		{"explicit plural override", []int{1, 2}, "history entry", "history entries", "2 history entries"},
		{"explicit plural still singular at one", []int{1}, "history entry", "history entries", "1 history entry"},
		{"default plural for singular ending in y", []int{1, 2}, "playlist", "", "2 playlists"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := countWithLabel(tt.items, tt.singular, tt.plural); got != tt.want {
				t.Errorf("countWithLabel = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCountWithNumber(t *testing.T) {
	tests := []struct {
		name     string
		count    int
		singular string
		want     string
	}{
		{"zero", 0, "file", "0 files"},
		{"one", 1, "folder", "1 folder"},
		{"many", 4, "file", "4 files"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := countWithNumber(tt.count, tt.singular); got != tt.want {
				t.Errorf("countWithNumber = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAddErrorMapsAlreadySaved(t *testing.T) {
	tests := []struct {
		name   string
		target addTarget
		want   string
	}{
		{"bookmark", targetBookmark, "Already bookmarked"},
		{"subscription", targetSubscription, "Already subscribed to this channel"},
		{"playlist", targetPlaylist, "Playlist already saved"},
		{"local", targetLocal, "Directory already registered"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The store wraps the sentinel; errors.Is must still find it.
			err := fmt.Errorf("add: %w", store.ErrAlreadySaved)
			if got := addError(err, tt.target); got != tt.want {
				t.Errorf("addError(ErrAlreadySaved, %v) = %q, want %q", tt.target, got, tt.want)
			}
		})
	}
}

func TestAddErrorPassesOtherErrorsThrough(t *testing.T) {
	err := errors.New("yt-dlp failed (exit 1): video unavailable")
	if got := addError(err, targetBookmark); got != err.Error() {
		t.Errorf("addError(other) = %q, want %q", got, err.Error())
	}
}
