package tui

import (
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"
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
	msg := "Bookmarking " + title + "..."
	cmd := spawn(ref, func() tea.Msg {
		_, author, err := m.Deps.Metadata.Fetch(contextOf(), url)
		if err != nil {
			return bookmarkResult{Err: err}
		}
		if _, err := m.Deps.Bookmarks.Add(url, title, author); err != nil {
			return bookmarkResult{Err: err}
		}
		return bookmarkResult{}
	})
	m.Status = &msg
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
		return setStatus(m, addError(msg.Err, targetBookmark))
	}
	bookmarks, err := m.Deps.Bookmarks.List()
	if err != nil {
		return setStatus(m, "failed to reload bookmarks: "+err.Error())
	}
	m.Bookmarks = bookmarks
	return setStatus(m, "Bookmarked")
}

// --- adding a bookmark, subscription, playlist, or local ----------------------------

// startAdd spawns the add for the active view and takes over the screen with
// the fetching mode (playmark's AddActions.start_add/2).
func startAdd(m Model, value string) (Model, tea.Cmd) {
	ref := newRef()
	m.AddRequestRef = ref
	m.Mode = ModeFetching

	var status string
	cmd := spawn(ref, func() tea.Msg {
		var err error
		switch m.View {
		case ViewBookmarks:
			_, err = m.Deps.Bookmarks.Add(value, value, "")
		case ViewSubscriptions:
			_, err = m.Deps.Subscriptions.Add(value, "")
		case ViewPlaylists:
			_, err = m.Deps.Playlists.Add(value, value, "")
		case ViewLocals:
			_, err = m.Deps.Locals.Add(value, filepath.Base(value))
		}
		return addResult{Err: err}
	})
	switch m.View {
	case ViewBookmarks:
		status = "Fetching metadata... (Esc to cancel)"
	case ViewSubscriptions:
		status = "Adding channel... (Esc to cancel)"
	case ViewPlaylists:
		status = "Adding playlist... (Esc to cancel)"
	case ViewLocals:
		status = "Registering directory... (Esc to cancel)"
	}
	m.Status = &status
	return m, tea.Batch(cmd, armStatus(status))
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
			return setStatus(m, addError(msg.Err, targetPlaylist))
		}
		m.Mode = ModeInput
		return setStatus(m, addError(msg.Err, m.viewAddTarget()))
	}

	if saving {
		return setStatus(m, "Saved a playlist")
	}

	m.Mode = ModeList
	m.Selected = 0
	switch m.View {
	case ViewBookmarks:
		bookmarks, err := m.Deps.Bookmarks.List()
		if err != nil {
			return setStatus(m, "failed to reload bookmarks: "+err.Error())
		}
		m.Bookmarks = bookmarks
		return setStatus(m, "Added a bookmark")
	case ViewSubscriptions:
		subs, err := m.Deps.Subscriptions.List()
		if err != nil {
			return setStatus(m, "failed to reload subscriptions: "+err.Error())
		}
		m.Subscriptions = subs
		return setStatus(m, "Subscribed")
	case ViewPlaylists:
		playlists, err := m.Deps.Playlists.List()
		if err != nil {
			return setStatus(m, "failed to reload playlists: "+err.Error())
		}
		m.Playlists = playlists
		return setStatus(m, "Saved a playlist")
	case ViewLocals:
		locals, err := m.Deps.Locals.List()
		if err != nil {
			return setStatus(m, "failed to reload locals: "+err.Error())
		}
		m.Locals = locals
		return setStatus(m, "Registered a directory")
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
