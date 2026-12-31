package tui

import (
	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// Nav holds the pure cursor and row helpers shared by the browse-core key
// handlers. Every browse list in the TUI — the base lists, videos, channel
// playlists, Search, Explore, the queue, and history — moves its cursor the
// same way: a signed delta for j/k and PageUp/PageDown, a top/bottom jump
// for g/G/Home/End, and a clamp at both ends. Each list owns a separate
// cursor field so the movers themselves can't be shared, but the arithmetic
// under them can — that is what lives here.
//
// Nothing here touches TUI state, spawns a task, or does IO: these take
// plain ints, rows, and results, so they're testable without a runtime.
// (Go mirror of playmark's Playmark.TUI.Nav.)

// jumpTarget is a jump-to-edge destination for a browse cursor.
type jumpTarget string

const (
	jumpTop    jumpTarget = "top"    // g / Home
	jumpBottom jumpTarget = "bottom" // G / End
)

// pageStep reports how many rows PageUp/PageDown move. There is no
// terminal-height value in TUI state (lists render through an auto-scrolling
// table), so paging uses a fixed step rather than a real screenful; clamp
// bounds the ends.
func pageStep() int { return 10 }

// clamp bounds i to the inclusive min..max range.
func clamp(i, min, max int) int {
	if i < min {
		return min
	}
	if i > max {
		return max
	}
	return i
}

// clampIndex bounds index to a selectable position in a list of the given
// length. An empty list clamps to 0 rather than -1, so a cursor left over
// an emptied list still points at a renderable slot.
func clampIndex(index, length int) int {
	return clamp(index, 0, max(length-1, 0))
}

// jumpIndex resolves a jump-to-edge target to an absolute index. The bool
// is false for an empty list — no selectable position exists, so callers
// leave the cursor untouched.
func jumpIndex(target jumpTarget, length int) (int, bool) {
	if length == 0 {
		return 0, false
	}
	if target == jumpTop {
		return 0, true
	}
	return length - 1, true
}

// playItem is the source-agnostic row the play and enqueue paths take: what
// the player needs and nothing else. (Mirrors playmark's
// `%{title, url, local, author}` map.)
type playItem struct {
	Title  string
	URL    string
	Author *string
	Local  bool
	// QueueID is the queue row this item came from (zero when not from the
	// queue). The play funnel stores it on Playing and removes that exact row
	// when the queue advances.
	QueueID int64
}

// playableVideo builds the source-agnostic play item for a YouTube video
// row. Local is always false — local files reach those paths through their
// own entry rows, never through this.
func playableVideo(video source.Video) playItem {
	return playItem{
		Title:  video.Title,
		URL:    video.URL,
		Author: itemAuthor(video),
		Local:  false,
	}
}

// itemAuthor returns the channel name for an item, fed to the player as
// artist metadata. The key differs by source, so this normalizes it across
// the item types: a video, queue item, or history item carries Author; a
// bookmark or saved playlist carries Channel; a local entry has neither.
// nil when absent — the player then sets no artist flag.
func itemAuthor(item any) *string {
	switch v := item.(type) {
	case source.Video:
		return v.Author
	case store.QueueItem:
		return v.Author
	case store.HistoryItem:
		return v.Author
	case store.Bookmark:
		return &v.Channel
	case store.Playlist:
		return &v.Channel
	default:
		return nil
	}
}
