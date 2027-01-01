package tui

import (
	"fmt"
	"path/filepath"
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
// clears. A plain setStatus is an info status (playmark's {:info, msg}).
func setStatus(m Model, status string) (Model, tea.Cmd) {
	return setStatusKind(m, status, StatusInfo)
}

// setErrorStatus records an error status (playmark's {:error, msg}), colored
// red in the footer.
func setErrorStatus(m Model, status string) (Model, tea.Cmd) {
	return setStatusKind(m, status, StatusError)
}

// setLoadingStatus records a transient loading status (fetching/loading
// states), colored cyan in the footer like playmark's :cyan loading hints.
func setLoadingStatus(m Model, status string) (Model, tea.Cmd) {
	return setStatusKind(m, status, StatusLoading)
}

// setStatusKind records a footer status with its display kind and arms its
// self-clear.
func setStatusKind(m Model, status string, kind StatusKind) (Model, tea.Cmd) {
	m.Status = &status
	m.StatusKind = kind
	return m, armStatus(status)
}

// Update routes a message: key messages go to the mode-specific browse
// handler, async result messages to their commit clause. It never blocks.
func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.Width = msg.Width
		m.Height = msg.Height
		return m, nil
	case tea.KeyMsg:
		// Ctrl+C quits from every mode, including text fields and preparation
		// (bmark-tui's global ctrl+c quit). In raw mode the terminal delivers
		// it as a key rather than SIGINT, so without this it did nothing. A
		// running player is stopped and its checkpoint awaited first, exactly
		// as `q` does.
		if msg.Type == tea.KeyCtrlC {
			if m.Playing != nil {
				return stopPlayer(m)
			}
			return m, tea.Quit
		}
		return m.handleKey(msg)
	case statusClearMsg:
		if m.Status != nil && *m.Status == msg.Status {
			m.Status = nil
			m.StatusKind = ""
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
		return foldProgress(m, msg)
	case playStatusMsg:
		return setLoadingStatus(m, msg.Text)
	case initLoadedMsg:
		return commitInitLoaded(m, msg)
	case historyLoadedMsg:
		return commitHistoryLoaded(m, msg)
	case historyRemovedMsg:
		return commitHistoryRemoved(m, msg)
	case queueOpMsg:
		return commitQueueOp(m, msg)
	case deleteDoneMsg:
		return commitDeleteDone(m, msg)
	case historyRecordedMsg:
		return rememberRecorded(m, msg), nil
	case playResult:
		return m.commitPlayResult(msg)
	}
	return m, nil
}

// overlayOpenerMode reports whether S (Search) and E (Explore) may open from
// this mode: the three browse-list modes only. Mirrors playmark's positive
// allow-list in tui.ex ([:list, :videos, :channel_playlists]); Search results
// and Explore are deliberately excluded, so S and E never stack one overlay on
// the other.
func overlayOpenerMode(mode Mode) bool {
	switch mode {
	case ModeList, ModeVideos, ModeChannelPlaylists:
		return true
	}
	return false
}

// queueHistoryOpenerMode reports whether Q (Queue) and H (History) may open
// from this mode: the browse modes, including Search results and Explore.
// Mirrors playmark's positive allow-list in tui.ex
// ([:list, :videos, :channel_playlists, :search_results, :explore]) so Q/H
// never steal keys from a text field or open from a loading/fetch state.
func queueHistoryOpenerMode(mode Mode) bool {
	switch mode {
	case ModeList, ModeVideos, ModeChannelPlaylists, ModeSearchResults, ModeExplore:
		return true
	}
	return false
}

// stopModes is the allow-list of modes whose own handler treats `q` as quit:
// the one set in which `q` (stop and leave) and `X` (stop and stay) may be
// intercepted ahead of the per-mode handlers. It is exactly the browse modes,
// excluding text fields (typing "queen" must not stage a quit) and the
// preparation mode (no control socket exists yet). Mirrors playmark's
// @stop_modes.
func stopMode(mode Mode) bool {
	switch mode {
	case ModeList, ModeVideos, ModeChannelPlaylists, ModeSearchResults, ModeExplore,
		ModeQueueManage, ModeHistory, ModeHelp:
		return true
	}
	return false
}

// handleKey dispatches a key press to the mode's browse handler. The
// S/E/Q/H overlay openers (each over its own positive allow-list) and the q/X
// playback stops are intercepted here ahead of the per-mode handlers so every
// browse mode reaches them without each handler re-wiring the keys.
func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	// q and X with a player running: q stops the player, waits bounded for the
	// checkpoint, and quits; X stops the player and stays. Both intercepted
	// ahead of the per-mode handlers, over the stop-mode allow-list, so no
	// overlay module needs to read Playing and a text field's "queen" is not
	// caught. Mirrors playmark's tui.ex handle_event clauses.
	if msg.Type == tea.KeyRunes && m.Playing != nil && stopMode(m.Mode) {
		switch string(msg.Runes) {
		case "q":
			return stopPlayer(m)
		case "X":
			return stopPlaying(m)
		}
	}
	// S, E, Q, and H open the search/explore/queue/history overlays from
	// browse modes. Text-input modes keep the keystroke: an uppercase S/E/Q/H
	// typed into the add field or a filter must edit the text, not open an
	// overlay and clear the field (playmark's tui.ex guards its openers to the
	// browse-list modes for the same reason — :input/:filter keys fall through
	// to the text handler). ModeHelp is excluded too, so the help overlay
	// accepts only q, ?, and Esc (playmark's HelpActions.handle_help_key/2);
	// ModeResume and ModePlaying are preparation modes that accept only their
	// own keys (y/n/Esc and Esc), like playmark's positive allow-lists.
	// Already-inside modes dispatch through their own handlers below.
	if msg.Type == tea.KeyRunes && m.Mode != ModeInput && m.Mode != ModeFilter &&
		m.Mode != ModeConfirm && m.Mode != ModeHelp && m.Mode != ModeResume && m.Mode != ModePlaying {
		switch string(msg.Runes) {
		case "?":
			// ? opens help from the browse modes (playmark's positive
			// allow-list), not from a fetch, the search field, or the resume
			// prompt. Help itself is outside the list, so a second ? falls
			// through to handleHelpKey, which closes rather than reopens.
			if helpOpenMode(m.Mode) {
				return openHelp(m)
			}
		case "S":
			if overlayOpenerMode(m.Mode) {
				return openSearch(m)
			}
		case "E":
			if overlayOpenerMode(m.Mode) {
				return openExplore(m)
			}
		case "Q":
			if queueHistoryOpenerMode(m.Mode) {
				return openQueue(m)
			}
		case "H":
			if queueHistoryOpenerMode(m.Mode) {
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
	case ModeHelp:
		return handleHelpKey(m, msg)
	case ModePlaying:
		return handlePlayingKey(m, msg)
	case ModeResume:
		return handleResumeKey(m, msg)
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
		return m.commitChannelError(msg.Err, msg.Tab)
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
	if msg.Tab == source.TabStreams {
		// A Videos fetch that fell back to Streams reports the tab it really
		// came from (playmark's result_tab).
		tab = source.TabStreams
		m.VideoTab = source.TabStreams
	}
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

// commitChannelError handles a failed channel-tab or channel-playlists load:
// it clears the request ref(s), restores the mode the load was opened over,
// and reports the failure. Mirrors playmark's tui.ex error clauses: a
// playlists load returns to channel_playlists_return ("Could not load
// playlists: ..."); a videos load returns to channel_playlists when that was
// where it came from, keeps an already-open videos listing, and otherwise
// falls back to the list ("Could not load videos/streams: ...").
func (m Model) commitChannelError(err error, tab source.Tab) (Model, tea.Cmd) {
	label := "videos"
	if tab == source.TabStreams || m.VideoTab == source.TabStreams {
		label = "streams"
	}
	m.ChannelRequestRef = ""

	if m.Mode == ModeChannelPlaylistsLoading {
		m.ChannelPlaylistsRequestRef = ""
		ret := m.ChannelPlaylistsReturn
		if ret == "" {
			ret = m.LoadingReturn
		}
		if ret == "" {
			ret = ModeList
		}
		m.Mode = ret
		return setErrorStatus(m, "Could not load playlists: "+err.Error())
	}

	switch {
	case m.LoadingReturn == ModeChannelPlaylists:
		m.Mode = ModeChannelPlaylists
	case m.ChannelURL != nil && len(m.Videos) > 0:
		m.Mode = ModeVideos
	case m.LoadingReturn != "" && m.LoadingReturn != ModeLoading:
		m.Mode = m.LoadingReturn
	default:
		m.Mode = ModeList
	}
	return setErrorStatus(m, "Could not load "+label+": "+err.Error())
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
		if m.PlaylistReturn == ModeChannelPlaylists {
			// The container level's channel context was overwritten by the
			// playlist's own title when its videos load started; restore it
			// before returning there, mirroring playmark's tui.ex error clause.
			m.ChannelName = m.ChannelPlaylistChannelName
			m.ChannelURL = m.ChannelPlaylistChannelURL
			m.Mode = ModeChannelPlaylists
		} else if m.PlaylistReturn != "" && m.PlaylistReturn != ModeVideos {
			m.Mode = m.PlaylistReturn
		} else {
			m.Mode = ModeList
		}
		return setErrorStatus(m, "Could not load playlist: "+msg.Err.Error())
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
	pending := m.PendingRefresh
	if msg.Err != nil {
		m.LocalRequestRef = ""
		m.PendingRefresh = nil
		if m.LoadingReturn != "" && m.LoadingReturn != ModeLoading {
			m.Mode = m.LoadingReturn
		} else {
			m.Mode = ModeList
		}
		if pending != nil && pending.Delete {
			// A delete failure is worded by the operation that failed, not by
			// the listing: LocalFiles.Delete already names the file and the
			// reason, so the directory wording below would misattribute it.
			// The cached rows stay as they were.
			return setErrorStatus(m, msg.Err.Error())
		}
		if m.LocalRoot != nil && m.LocalPath != nil && *m.LocalPath != *m.LocalRoot {
			// A subfolder's read failure names the folder, not the registered
			// root (playmark's local_entries_error/2).
			return setErrorStatus(m, "Local folder \""+filepath.Base(*m.LocalPath)+"\" is unavailable: "+msg.Err.Error())
		}
		name := ""
		if m.LocalRootName != nil {
			name = *m.LocalRootName
		}
		return setErrorStatus(m, "Local directory \""+name+"\" is offline or unavailable: "+msg.Err.Error())
	}

	m.LocalRows = msg.Entries
	m.LocalRequestRef = ""
	m.Mode = ModeVideos
	deletedName := ""
	refreshed := false
	if pending != nil {
		// A `r` re-read or a delete's re-read restores the frame's cursor and
		// filter; an ordinary open starts fresh.
		m.PendingRefresh = nil
		m.Filter = pending.Filter
		visible := narrow(msg.Entries, m.Filter, []func(source.LocalEntry) string{
			func(e source.LocalEntry) string { return e.Name },
		})
		selected := clampIndex(pending.Cursor, len(visible))
		if pending.SelectedID != "" {
			for i, e := range visible {
				if e.Path == pending.SelectedID {
					selected = i
					break
				}
			}
		}
		m.Selected = selected
		if pending.Delete {
			deletedName = pending.DeleteName
		} else if pending.Refresh {
			refreshed = true
		}
	} else {
		m.Selected = 0
		m.Filter = ""
	}
	name := ""
	if m.LocalRootName != nil {
		name = *m.LocalRootName
	}
	if len(msg.Entries) == 0 {
		status := "No media files or folders in " + name
		if deletedName != "" {
			status = "Deleted " + deletedName + ". " + status
		}
		return setStatus(m, status)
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
	status := parts + " in " + name
	if deletedName != "" {
		status = "Deleted " + deletedName + ". " + status
	} else if refreshed {
		status = "Refreshed: " + status
	}
	return setStatus(m, status)
}

// commitPlayResult lives in update_playback.go: it ends a play, writes the
// final checkpoint, advances a queue-origin play, and restores a
// browse-origin play to the mode it was started from.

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
