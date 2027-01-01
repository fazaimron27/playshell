package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/youtube"
)

// This file is the add overlay: the two ways a row enters the database, typed
// into the add field or bookmarked from a video list — the Go mirror of
// playmark's Playmark.TUI.AddActions.
//
// Both spawn a task rather than blocking Update (the runtime is the single
// process polling the terminal; blocking it freezes rendering and floods
// queued keystrokes) and both stamp a fresh generation ref so a late or
// canceled report fails Update's stale-ref guard.
//
// These are one concept despite the two entry points: startAdd's bookmarks
// clause and bookmarkVideoRow make the same bookmark add call, reached from
// the input field and from a video row respectively. The difference is what
// the UI does while it waits — an add takes over the screen with ModeFetching,
// a bookmark leaves the list usable and only sets a status.
//
// Which context an add targets is decided by the active view. The four success
// clauses of commitAddResult are a terminal "the add finished, show me the
// row" commit and write View, Mode, and Selected:0 — playmark's documented
// exception to the per-overlay state-ownership rule.

// --- bookmarking a video ----------------------------------------------------------

// bookmarkSelectedVideo bookmarks the selected row of a video listing through
// oEmbed. The originating list stays usable; only a status is set while it
// runs. Local files carry no YouTube URL to look up, so ViewLocals is refused
// with a status (playmark's handle_videos_key("b", %{view: :locals})).
func bookmarkSelectedVideo(m Model) (Model, tea.Cmd) {
	if m.View == ViewLocals {
		return setStatus(m, "Bookmarking is for YouTube videos only")
	}
	row, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	return bookmarkVideoRow(m, row.URL, row.Title)
}

// bookmarkVideoRow bookmarks a YouTube video row through oEmbed — the funnel
// every video list (browse core, Search, Explore) shares, so a bookmark from
// any list reaches the same spawn and commit.
func bookmarkVideoRow(m Model, url, title string) (Model, tea.Cmd) {
	ref := newRef()
	m.BookmarkRequestRef = ref
	msg := "Bookmarking " + title + "…"
	cmd := spawn(ref, func() tea.Msg {
		// Fetch the oEmbed title and channel (playmark's
		// Bookmarks.add_bookmark(url) does the lookup itself), so a row whose
		// list title is a flat-playlist fallback still stores the
		// original-language title.
		fetchedTitle, author, err := m.Deps.Metadata.Fetch(contextOf(), url)
		if err != nil {
			return bookmarkResult{Err: err}
		}
		added, err := m.Deps.Bookmarks.Add(url, fetchedTitle, author)
		if err != nil {
			return bookmarkResult{Err: err}
		}
		// Re-read the list in the same task so a large table never stalls
		// the commit on the UI goroutine.
		bookmarks, reloadErr := m.Deps.Bookmarks.List()
		return bookmarkResult{Title: added.Title, Reloaded: true, ReloadErr: reloadErr, Bookmarks: bookmarks}
	})
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// commitBookmarkResult folds bookmarking a video row. The originating list
// stayed usable, so a late result only refreshes the list and reports.
func (m Model) commitBookmarkResult(msg bookmarkResult) (Model, tea.Cmd) {
	if msg.Ref == "" || msg.Ref != m.BookmarkRequestRef {
		return m, nil
	}
	m.BookmarkRequestRef = ""
	if msg.Err != nil {
		return setErrorStatus(m, "Bookmark failed: "+addError(msg.Err, targetBookmark))
	}
	if msg.Reloaded {
		if msg.ReloadErr != nil {
			return setErrorStatus(m, "failed to reload bookmarks: "+msg.ReloadErr.Error())
		}
		m.Bookmarks = msg.Bookmarks
		return setStatus(m, "Bookmarked: "+msg.Title)
	}
	bookmarks, err := m.Deps.Bookmarks.List()
	if err != nil {
		return setErrorStatus(m, "failed to reload bookmarks: "+err.Error())
	}
	m.Bookmarks = bookmarks
	return setStatus(m, "Bookmarked: "+msg.Title)
}

// --- adding a bookmark, subscription, playlist, or local ----------------------------

// startAdd spawns the add for the active view and takes over the screen with
// the fetching mode (playmark's AddActions.start_add/2). The spawned task
// mirrors playmark's context modules: each view validates/canonicalizes the
// input, resolves metadata where the record stores it, and only then writes.
func startAdd(m Model, value string) (Model, tea.Cmd) {
	ref := newRef()
	m.AddRequestRef = ref
	m.Mode = ModeFetching

	view := m.View
	deps := m.Deps
	var status string
	cmd := spawn(ref, func() tea.Msg {
		var label string
		var err error
		switch view {
		case ViewBookmarks:
			label, err = addBookmarkRow(deps, value)
		case ViewSubscriptions:
			label, err = addSubscriptionRow(deps, value)
		case ViewPlaylists:
			label, err = addPlaylistRow(deps, value)
		case ViewLocals:
			label, err = addLocalRow(deps, value)
		}
		msg := addResult{Label: label, Err: err}
		if err != nil {
			return msg
		}
		// Re-read the list in the same task so a large table never stalls
		// the commit on the UI goroutine.
		msg.Reloaded = true
		switch view {
		case ViewBookmarks:
			msg.Bookmarks, msg.ReloadErr = deps.Bookmarks.List()
		case ViewSubscriptions:
			msg.Subscriptions, msg.ReloadErr = deps.Subscriptions.List()
		case ViewPlaylists:
			msg.Playlists, msg.ReloadErr = deps.Playlists.List()
		case ViewLocals:
			msg.Locals, msg.ReloadErr = deps.Locals.List()
		}
		return msg
	})
	switch m.View {
	case ViewBookmarks:
		status = "Fetching metadata… (Esc to cancel)"
	case ViewSubscriptions:
		status = "Adding channel… (Esc to cancel)"
	case ViewPlaylists:
		status = "Adding playlist… (Esc to cancel)"
	case ViewLocals:
		status = "Registering directory… (Esc to cancel)"
	}
	m.Status = &status
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(status))
}

// addBookmarkRow mirrors Playmark.Bookmarks.add_bookmark/1: trim, validate the
// URL as a YouTube video URL before any network call, fetch oEmbed metadata
// (title and channel), then insert.
func addBookmarkRow(deps Deps, raw string) (string, error) {
	url := strings.TrimSpace(raw)
	if err := youtube.Validate(url); err != nil {
		return "", err
	}
	title, channel, err := deps.Metadata.Fetch(contextOf(), url)
	if err != nil {
		return "", err
	}
	added, err := deps.Bookmarks.Add(url, title, channel)
	if err != nil {
		return "", err
	}
	return added.Title, nil
}

// addSubscriptionRow mirrors Playmark.Subscriptions.add_subscription/1: trim,
// canonicalize the channel URL, validate it, resolve the channel name, then
// insert.
func addSubscriptionRow(deps Deps, raw string) (string, error) {
	url, err := youtube.CanonicalChannelURL(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if err := youtube.Validate(url); err != nil {
		return "", err
	}
	name, err := deps.Channel.Name(contextOf(), url)
	if err != nil {
		return "", err
	}
	added, err := deps.Subscriptions.Add(url, name)
	if err != nil {
		return "", err
	}
	return added.Name, nil
}

// addPlaylistRow mirrors Playmark.Playlists.add_playlist/1: canonicalize the
// playlist URL (requires list=), validate it, resolve the playlist title and
// channel, then insert.
func addPlaylistRow(deps Deps, raw string) (string, error) {
	url, err := youtube.CanonicalPlaylistURL(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if err := youtube.Validate(url); err != nil {
		return "", err
	}
	meta, err := deps.YouTubePlaylist.Metadata(contextOf(), url)
	if err != nil {
		return "", err
	}
	added, err := deps.Playlists.Add(url, meta.Title, meta.Channel)
	if err != nil {
		return "", err
	}
	return added.Title, nil
}

// addLocalRow mirrors Playmark.Locals.add_local/1: trim, expand the path,
// confirm it is a directory on disk, then register the expanded path with its
// basename as the name.
func addLocalRow(deps Deps, raw string) (string, error) {
	path, err := expandPath(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	if err := requireDirectory(path, os.Stat); err != nil {
		return "", err
	}
	added, err := deps.Locals.Add(path, filepath.Base(path))
	if err != nil {
		return "", err
	}
	return added.Name, nil
}

// expandPath mirrors Elixir's Path.expand/1: a leading "~" is replaced with
// the user's home directory and the result is cleaned. Any other path is
// cleaned as-is.
func expandPath(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			return filepath.Clean(home), nil
		}
		return filepath.Clean(filepath.Join(home, path[2:])), nil
	}
	return filepath.Clean(path), nil
}

// requireDirectory reports "not a directory: <path>" unless path names an
// existing directory. stat is injected so tests can exercise it without disk
// state (and so the check stays one place).
func requireDirectory(path string, stat func(string) (os.FileInfo, error)) error {
	info, err := stat(path)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("not a directory: %s", path)
	}
	return nil
}

// commitAddResult folds an add from the input field: the view decides which
// context was targeted (the same fork startAdd makes in playmark), so the
// commit re-reads that context, lands on it, and reports. A container save
// (the ChannelPlaylistSaveRef slot) reports through its own wording.
func (m Model) commitAddResult(msg addResult) (Model, tea.Cmd) {
	if msg.Ref == "" || (msg.Ref != m.AddRequestRef && msg.Ref != m.ChannelPlaylistSaveRef) {
		return m, nil
	}
	saving := msg.Ref == m.ChannelPlaylistSaveRef && msg.Ref != m.AddRequestRef
	if msg.Ref == m.AddRequestRef {
		m.AddRequestRef = ""
	}
	if saving {
		m.ChannelPlaylistSaveRef = ""
	}

	if msg.Err != nil {
		if saving {
			return setErrorStatus(m, addError(msg.Err, targetPlaylist))
		}
		m.Mode = ModeInput
		return setErrorStatus(m, addError(msg.Err, m.viewAddTarget()))
	}

	if saving {
		if msg.Reloaded {
			if msg.ReloadErr != nil {
				return setErrorStatus(m, "failed to reload playlists: "+msg.ReloadErr.Error())
			}
			m.Playlists = msg.Playlists
			return setStatus(m, "Saved playlist: "+msg.Label)
		}
		playlists, err := m.Deps.Playlists.List()
		if err != nil {
			return setErrorStatus(m, "failed to reload playlists: "+err.Error())
		}
		m.Playlists = playlists
		return setStatus(m, "Saved playlist: "+msg.Label)
	}

	m.Mode = ModeList
	m.Selected = 0
	switch m.View {
	case ViewBookmarks:
		if msg.Reloaded {
			if msg.ReloadErr != nil {
				return setErrorStatus(m, "failed to reload bookmarks: "+msg.ReloadErr.Error())
			}
			m.Bookmarks = msg.Bookmarks
			return setStatus(m, "Added: "+msg.Label)
		}
		bookmarks, err := m.Deps.Bookmarks.List()
		if err != nil {
			return setErrorStatus(m, "failed to reload bookmarks: "+err.Error())
		}
		m.Bookmarks = bookmarks
		return setStatus(m, "Added: "+msg.Label)
	case ViewSubscriptions:
		if msg.Reloaded {
			if msg.ReloadErr != nil {
				return setErrorStatus(m, "failed to reload subscriptions: "+msg.ReloadErr.Error())
			}
			m.Subscriptions = msg.Subscriptions
			return setStatus(m, "Subscribed: "+msg.Label)
		}
		subs, err := m.Deps.Subscriptions.List()
		if err != nil {
			return setErrorStatus(m, "failed to reload subscriptions: "+err.Error())
		}
		m.Subscriptions = subs
		return setStatus(m, "Subscribed: "+msg.Label)
	case ViewPlaylists:
		if msg.Reloaded {
			if msg.ReloadErr != nil {
				return setErrorStatus(m, "failed to reload playlists: "+msg.ReloadErr.Error())
			}
			m.Playlists = msg.Playlists
			return setStatus(m, "Added: "+msg.Label)
		}
		playlists, err := m.Deps.Playlists.List()
		if err != nil {
			return setErrorStatus(m, "failed to reload playlists: "+err.Error())
		}
		m.Playlists = playlists
		return setStatus(m, "Added: "+msg.Label)
	case ViewLocals:
		if msg.Reloaded {
			if msg.ReloadErr != nil {
				return setErrorStatus(m, "failed to reload locals: "+msg.ReloadErr.Error())
			}
			m.Locals = msg.Locals
			return setStatus(m, "Added: "+msg.Label)
		}
		locals, err := m.Deps.Locals.List()
		if err != nil {
			return setErrorStatus(m, "failed to reload locals: "+err.Error())
		}
		m.Locals = locals
		return setStatus(m, "Added: "+msg.Label)
	}
	return setStatus(m, "Added")
}

// viewAddTarget maps the active view to the add target addError words per.
func (m Model) viewAddTarget() addTarget {
	switch m.View {
	case ViewSubscriptions:
		return targetSubscription
	case ViewPlaylists:
		return targetPlaylist
	case ViewLocals:
		return targetLocal
	default:
		return targetBookmark
	}
}
