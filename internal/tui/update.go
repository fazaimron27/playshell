package tui

import (
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
)

// This file is Update: the routing half of the state machine. It dispatches
// key messages to the per-mode browse handlers (update_browse.go) and async
// result messages to their commit clauses, mirroring playmark's
// Playmark.TUI handle_event/2 (key routing) and handle_info/2 (result
// commits). Every I/O-bound key handler spawns a tea.Cmd and never blocks —
// Update runs on the runtime process, and blocking it freezes rendering and
// floods queued keystrokes.
//
// The stale-ref discipline lives here: every async result carries the
// generation ref of the request that produced it, and a result whose ref no
// longer matches is dropped (state unchanged) so a canceled or superseded
// task reporting late can never commit over a newer result.

// statusClearMs is how long a transient footer status survives before the
// self-clear timer fires. Mirrors playmark's @status_clear_ms. A variable so
// tests can shorten it — the production value stays 5s.
var statusClearMs = 5 * time.Second

// statusClearMsg is the self-clear report: the one-shot tick delivers it and
// Update clears the footer status only when it still matches the status the
// timer was armed for, so a newer status is never clobbered by a stale clear.
type statusClearMsg struct {
	Status string
}

// armStatus arms the one-shot self-clear for a freshly set status. Each
// status set returns a fresh command; the runtime diffs subscriptions by
// their fields, so a changed status forces a fresh timer with its own full
// window (playmark's subscriptions/1 reconciliation).
func armStatus(status string) tea.Cmd {
	return func() tea.Msg {
		time.Sleep(statusClearMs)
		return statusClearMsg{Status: status}
	}
}

// setStatus records a footer status and arms its self-clear. The returned
// command must be handed to the runtime; discarding it means the status never
// clears.
func setStatus(m Model, status string) (Model, tea.Cmd) {
	m.Status = &status
	return m, armStatus(status)
}

// Update routes a message: key messages go to the mode-specific browse
// handler, async result messages to their commit clause. It never blocks.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKey(msg)
	case statusClearMsg:
		if m.Status != nil && *m.Status == msg.Status {
			m.Status = nil
		}
		return m, nil

	case channelResult:
		return m.commitChannelResult(msg)
	case playlistResult:
		return m.commitPlaylistResult(msg)
	case localResult:
		return m.commitLocalResult(msg)
	case searchResult:
		return m.commitSearchResult(msg)
	case exploreResult:
		return m.commitExploreResult(msg)
	case addResult:
		return m.commitAddResult(msg)
	case bookmarkResult:
		return m.commitBookmarkResult(msg)
	case playProgress:
		if m.Playing == nil || msg.Ref != m.Playing.Ref {
			return m, nil
		}
		switch msg.Stage {
		case ProgressControl:
			m.Playing.Control = msg.Control
		case ProgressPosition:
			m.Playing.PositionMs = &msg.PositionMs
			m.Playing.DurationMs = &msg.DurationMs
		case ProgressChapters:
			m.Playing.Chapters = &msg.Chapters
		case ProgressPaused:
			m.Playing.Paused = msg.Paused
		}
		return m, nil
	case playResult:
		return m.commitPlayResult(msg)
	}
	return m, nil
}

// handleKey dispatches a key press to the mode's browse handler. The
// S/E overlay openers are intercepted here ahead of the per-mode handlers so
// every browse mode (and the queue/history/help/resume modes of later tasks)
// reaches them without each handler re-wiring the keys. Modes whose handlers
// land in later tasks (queue, history, help, resume) pass through for now.
func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	// S, E, Q, and H open the search/explore/queue/history overlays from
	// browse modes. Text-input modes keep the keystroke: an uppercase S/E/Q/H
	// typed into the add field or a filter must edit the text, not open an
	// overlay and clear the field (playmark's tui.ex guards its openers to the
	// browse-list modes for the same reason — :input/:filter keys fall through
	// to the text handler). Already-inside modes dispatch through their own
	// handlers below.
	if msg.Type == tea.KeyRunes && m.Mode != ModeInput && m.Mode != ModeFilter && m.Mode != ModeConfirm {
		switch string(msg.Runes) {
		case "S":
			if !isSearchMode(m.Mode) {
				return openSearch(m)
			}
		case "E":
			if m.Mode != ModeExplore && m.Mode != ModeExploreLoading {
				return openExplore(m)
			}
		case "Q":
			if m.Mode != ModeQueueManage {
				return openQueue(m)
			}
		case "H":
			if m.Mode != ModeHistory {
				return openHistory(m)
			}
		}
	}
	switch m.Mode {
	case ModeList:
		return handleListKey(m, msg)
	case ModeVideos:
		return handleVideosKey(m, msg)
	case ModeFilter:
		return handleFilterKey(m, msg)
	case ModeInput:
		return handleInputKey(m, msg)
	case ModeConfirm:
		return handleConfirmKey(m, msg)
	case ModeChannelPlaylists:
		return handleChannelPlaylistsKey(m, msg)
	case ModeChannelPlaylistsFilter:
		return handleChannelPlaylistsFilterKey(m, msg)
	case ModeSearchInput, ModeSearchLoading, ModeSearchResults, ModeSearchFilter:
		return handleSearchKey(m, msg)
	case ModeExplore, ModeExploreLoading:
		return handleExploreKey(m, msg)
	case ModeQueueManage:
		return handleQueueKey(m, msg)
	case ModeHistory:
		return handleHistoryKey(m, msg)
	case ModePlaying:
		return handlePlayingKey(m, msg)
	case ModeFetching, ModeLoading, ModeChannelPlaylistsLoading:
		return handleFetchCancelKey(m, msg)
	}
	return m, nil
}

// --- async result commits ------------------------------------------------------

// commitChannelResult folds a channel-tab load. The payload decides the
// level: playlists commit the channel-playlists container (from `p`),
// videos commit the playable listing.
func (m Model) commitChannelResult(msg channelResult) (Model, tea.Cmd) {
	if msg.Ref == "" || msg.Ref != m.ChannelRequestRef {
		return m, nil
	}
	if msg.Err != nil {
		return setStatus(m, "Could not load channel listings: "+msg.Err.Error())
	}

	if msg.Playlists != nil {
		// The container level remembers its own channel context; fall back
		// to the videos listing's when it was never set (a direct open).
		if m.ChannelPlaylistChannelName == nil {
			m.ChannelPlaylistChannelName = m.ChannelName
		}
		if m.ChannelPlaylistChannelURL == nil {
			m.ChannelPlaylistChannelURL = m.ChannelURL
		}
		name := ""
		if m.ChannelPlaylistChannelName != nil {
			name = *m.ChannelPlaylistChannelName
		}
		m.ChannelPlaylists = msg.Playlists
		m.ChannelPlaylistSelected = 0
		m.ChannelPlaylistFilter = ""
		m.ChannelRequestRef = ""
		m.ChannelPlaylistsRequestRef = ""
		if m.Mode == ModeChannelPlaylistsLoading {
			m.Mode = ModeChannelPlaylists
		}
		if len(msg.Playlists) == 0 {
			return setStatus(m, "No playlists found for "+name)
		}
		return setStatus(m, countWithLabel(msg.Playlists, "playlist", "")+" from "+name)
	}

	tab := m.VideoTab
	name := ""
	if m.ChannelName != nil {
		name = *m.ChannelName
	}
	m.Videos = msg.Videos
	m.ChannelRequestRef = ""
	m.Selected = 0
	m.Filter = ""
	m.VideosReturn = modeOrList(m.VideosReturn)
	if m.Mode == ModeLoading {
		m.Mode = ModeVideos
	}
	if len(msg.Videos) == 0 {
		label := "videos"
		if tab == source.TabStreams {
			label = "streams"
		}
		return setStatus(m, "No "+label+" found for "+name)
	}
	if tab == source.TabStreams {
		return setStatus(m, countWithLabel(msg.Videos, "stream", "streams")+" from "+name)
	}
	return setStatus(m, countWithLabel(msg.Videos, "video", "")+" from "+name)
}

// commitPlaylistResult folds a playlist's entries — a saved playlist opened
// from the list, or a channel-playlist container resolved through
// Deps.YouTubePlaylist. PlaylistReturn decides where Esc goes from here.
func (m Model) commitPlaylistResult(msg playlistResult) (Model, tea.Cmd) {
	if msg.Ref == "" || msg.Ref != m.PlaylistRequestRef {
		return m, nil
	}
	if msg.Err != nil {
		m.PlaylistRequestRef = ""
		if m.PlaylistReturn != "" && m.PlaylistReturn != ModeVideos {
			m.Mode = m.PlaylistReturn
		} else {
			m.Mode = ModeList
		}
		return setStatus(m, "Could not load playlist: "+msg.Err.Error())
	}

	title := ""
	if m.ChannelName != nil {
		title = *m.ChannelName
	}
	m.Videos = msg.Videos
	m.PlaylistRequestRef = ""
	m.Selected = 0
	m.Filter = ""
	m.ChannelURL = nil
	m.Mode = ModeVideos
	if m.PlaylistReturn != "" {
		m.VideosReturn = m.PlaylistReturn
	} else if m.VideosReturn == "" {
		m.VideosReturn = ModeList
	}
	if len(msg.Videos) == 0 {
		return setStatus(m, "No available videos in "+title)
	}
	return setStatus(m, countWithLabel(msg.Videos, "video", "")+" from "+title)
}

// commitLocalResult folds one frame of a local-directory read.
func (m Model) commitLocalResult(msg localResult) (Model, tea.Cmd) {
	if msg.Ref == "" || msg.Ref != m.LocalRequestRef {
		return m, nil
	}
	if msg.Err != nil {
		m.LocalRequestRef = ""
		if m.LoadingReturn != "" && m.LoadingReturn != ModeLoading {
			m.Mode = m.LoadingReturn
		} else {
			m.Mode = ModeList
		}
		name := ""
		if m.LocalRootName != nil {
			name = *m.LocalRootName
		}
		return setStatus(m, "Local directory \""+name+"\" is offline or unavailable: "+msg.Err.Error())
	}

	m.LocalRows = msg.Entries
	m.LocalRequestRef = ""
	m.Selected = 0
	m.Filter = ""
	m.Mode = ModeVideos
	if m.PendingRefresh != nil {
		// A `r` re-read restores the frame's cursor and filter; an ordinary
		// open starts fresh.
		m.Selected = clampIndex(m.PendingRefresh.Cursor, len(msg.Entries))
		m.Filter = m.PendingRefresh.Filter
		m.PendingRefresh = nil
	}
	if len(msg.Entries) == 0 {
		name := ""
		if m.LocalRootName != nil {
			name = *m.LocalRootName
		}
		return setStatus(m, "No media files or folders in "+name)
	}
	dirs, files := 0, 0
	for _, e := range msg.Entries {
		if e.IsDir {
			dirs++
		} else {
			files++
		}
	}
	parts := ""
	if dirs > 0 {
		parts += countWithNumber(dirs, "folder")
	}
	if files > 0 {
		if parts != "" {
			parts += ", "
		}
		parts += countWithNumber(files, "file")
	}
	name := ""
	if m.LocalRootName != nil {
		name = *m.LocalRootName
	}
	return setStatus(m, parts+" in "+name)
}

// commitAddResult folds an add from the input field: the view decides which
// context was targeted (the same fork start_add/2 makes in playmark), so the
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

// commitPlayResult ends a play. A launch failure reports through the status;
// an ordinary exit clears the play and returns to the mode the play was
// started from (a finished play does not move the user — playmark's
// play_return_mode/1 rule).
func (m Model) commitPlayResult(msg playResult) (Model, tea.Cmd) {
	if m.Playing == nil || msg.Ref != m.Playing.Ref {
		return m, nil
	}
	returnMode := m.Playing.ReturnMode
	m.Playing = nil
	if msg.Err != nil {
		return setStatus(m, "Playback failed: "+msg.Err.Error())
	}
	if msg.Status == PlayStopped {
		// A stopped play reports its reason through the footer without moving
		// the user — the stopped item's exit never forces an overlay open
		// (playmark's stopped/failed queue items rule). The mode is left where
		// it stands: a stopped queued item returns to browse with the reason
		// in the footer rather than into the queue modal.
		return setStatus(m, "Playback stopped")
	}
	if m.Mode == ModePlaying {
		// Restore the mode the play was started from (playmark's
		// play_return_mode/1: a play that ends on its own does not move the
		// user).
		m.Mode = modeOrList(returnMode)
	}
	return m, nil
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

// modeOrList normalizes a return mode for a play started from a list: an
// unset return (older/forced states) resolves to the base list.
func modeOrList(mode Mode) Mode {
	if mode == "" {
		return ModeList
	}
	return mode
}

// loadLabel names what a fetch status is loading, per source.
func loadLabel(kind string) string {
	return fmt.Sprintf("Loading %s… (Esc to cancel)", kind)
}
