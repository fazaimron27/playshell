package tui

import (
	"errors"
	"strconv"

	"github.com/fazaimron27/playshell/internal/store"
)

// Status holds the pure text builders for the footer status line, the Go
// mirror of playmark's Playmark.TUI.Status. Every status the TUI sets is a
// short sentence built one of a few ways — a pluralized count of what a fetch
// returned, or a readable rendering of why an add failed. Sharing the phrasing
// here keeps a new caller from forking a fourth near-copy.
//
// Nothing here touches TUI state, spawns a task, or does IO: these take plain
// slices, ints, and errors and return strings.

// addTarget names the context an add targeted, so a duplicate can be worded
// per target. Mirrors playmark's :bookmark / :subscription / :playlist /
// :local atoms.
type addTarget int

const (
	targetBookmark addTarget = iota
	targetSubscription
	targetPlaylist
	targetLocal
)

// countWithLabel renders a count with its label pluralized: "1 video",
// "3 videos". plural overrides the default singular+"s" for labels that don't
// take a bare s ("history entry" → "history entries"); an empty plural means
// the default.
func countWithLabel[T any](items []T, singular, plural string) string {
	count := len(items)
	label := plural
	if label == "" {
		label = singular + "s"
	}
	if count == 1 {
		label = singular
	}
	return strconv.Itoa(count) + " " + label
}

// countWithNumber is countWithLabel for a count that was already computed
// rather than a slice to measure — used where one collection yields two
// tallies (folders and files).
func countWithNumber(count int, singular string) string {
	label := singular + "s"
	if count == 1 {
		label = singular
	}
	return strconv.Itoa(count) + " " + label
}

// addError renders why an add failed, in words a user can act on. A duplicate —
// the unique index on url/path — is the common, expected failure, so the store
// sentinel is mapped to a per-target message; every other error passes through
// unchanged (e.g. a yt-dlp/oEmbed reason).
//
// The sentinel is matched with errors.Is because the store wraps it in
// context, not string-matched: the wording of a wrapped SQLite error is not
// this layer's to depend on.
func addError(err error, target addTarget) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, store.ErrAlreadySaved) {
		return duplicateMessage(target)
	}
	return err.Error()
}

func duplicateMessage(target addTarget) string {
	switch target {
	case targetSubscription:
		return "Already subscribed to this channel"
	case targetLocal:
		return "Directory already registered"
	case targetPlaylist:
		return "Playlist already saved"
	default:
		return "Already bookmarked"
	}
}
