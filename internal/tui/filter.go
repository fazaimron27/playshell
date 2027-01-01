package tui

import (
	"strings"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// Filter holds the pure list filtering for the TUI, shared by navigation,
// rendering, and actions so the three can never diverge on what's visible.
// (Go mirror of playmark's Playmark.TUI.Filter.)
//
// The filter is a case-insensitive substring match over a row's visible
// columns. Which fields to match depend on the current view/mode. The lists
// are small in-memory slices (dozens of rows), so this stays plain Go — no
// shelling out, no async.

// effectiveMode resolves the modes that are overlays rather than pages of
// their own to the page underneath. returnMode is the saved return mode for
// the overlay: the caller passes FilterReturn when the filter field is open
// and ConfirmReturn when a confirm is staged.
//
// BOTH clauses are required: without the confirm one, a confirm staged over
// a videos listing resolved its base list by view instead and handed back
// the wrong table (the registered locals, not the open folder). The cursor
// is read while a confirm is staged, so what is navigated and what is
// rendered must agree.
func effectiveMode(mode, returnMode Mode) Mode {
	switch mode {
	case ModeFilter:
		// The filter field is open over the list it was opened on.
		return returnMode
	case ModeConfirm:
		// A confirmation is staged over the list underneath.
		return returnMode
	default:
		return mode
	}
}

// narrow keeps the rows matching term in any of fields — a
// case-insensitive substring match. An empty term is the identity filter
// (the whole list). Pure: no state, no IO.
func narrow[T any](rows []T, term string, fields []func(T) string) []T {
	if term == "" {
		return rows
	}
	needle := strings.ToLower(term)
	// A small initial capacity: a narrow filter over a large list usually
	// matches a handful of rows, and preallocating len(rows) would copy every
	// element into a huge slice on every frame.
	capHint := len(rows)
	if capHint > 64 {
		capHint = 64
	}
	out := make([]T, 0, capHint)
	for _, row := range rows {
		for _, field := range fields {
			if containsFold(field(row), needle) {
				out = append(out, row)
				break
			}
		}
	}
	return out
}

// containsFold reports whether s contains lowerNeedle (already lowercased)
// case-insensitively. ASCII text takes a byte-wise scan with no allocation —
// the filter runs on every frame over the whole list, and strings.ToLower per
// row per field allocated megabytes on a large list. Anything non-ASCII falls
// back to strings.ToLower so Unicode folding stays exactly what it was.
func containsFold(s, lowerNeedle string) bool {
	if lowerNeedle == "" {
		return true
	}
	if !isASCII(s) {
		return strings.Contains(strings.ToLower(s), lowerNeedle)
	}
	n := len(lowerNeedle)
	for i := 0; i+n <= len(s); i++ {
		if foldEqual(s[i:i+n], lowerNeedle) {
			return true
		}
	}
	return false
}

// isASCII reports whether every byte of s is ASCII.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// foldEqual compares two equal-length ASCII strings case-insensitively.
func foldEqual(a, b string) bool {
	for i := 0; i < len(b); i++ {
		ca, cb := a[i], b[i]
		if ca == cb {
			continue
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

// The per-view match fields, mirroring playmark's Filter.fields/1 table.
// The video list matches on title only; the persisted lists match on their
// two visible columns.

func bookmarkFields() []func(store.Bookmark) string {
	return []func(store.Bookmark) string{
		func(b store.Bookmark) string { return b.Title },
		func(b store.Bookmark) string { return b.Channel },
	}
}

func subscriptionFields() []func(store.Subscription) string {
	return []func(store.Subscription) string{
		func(s store.Subscription) string { return s.Name },
		func(s store.Subscription) string { return s.URL },
	}
}

func playlistFields() []func(store.Playlist) string {
	return []func(store.Playlist) string{
		func(p store.Playlist) string { return p.Title },
		func(p store.Playlist) string { return p.Channel },
	}
}

func localFields() []func(store.Local) string {
	return []func(store.Local) string{
		func(l store.Local) string { return l.Name },
		func(l store.Local) string { return l.Path },
	}
}

func videoFields() []func(source.Video) string {
	return []func(source.Video) string{
		func(v source.Video) string { return v.Title },
	}
}
