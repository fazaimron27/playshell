package tui

import (
	"context"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/player"
	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
	"github.com/fazaimron27/playshell/internal/youtube"
)

// contextOf is the background context every spawned task runs under: the
// TUI's Update never cancels a task directly (cancellation is ref-guarded),
// so each task's IO runs to completion on its own.
func contextOf() context.Context { return context.Background() }

// The browse-core key handlers: list, videos, filter, input, confirm, and the
// channel-playlists level. Each mirrors playmark's Playmark.TUI.Actions
// handlers. Every I/O-bound key spawns a tea.Cmd (never blocks Update); every
// spawn stamps a fresh generation ref so a late or canceled report fails the
// stale-ref guard in Update.

// --- list mode --------------------------------------------------------------------

func handleListKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "j":
			return moveBy(m, 1), nil
		case "k":
			return moveBy(m, -1), nil
		case "g":
			return moveJump(m, jumpTop), nil
		case "G":
			return moveJump(m, jumpBottom), nil
		case "/":
			return openFilter(m)
		case "a":
			return startInput(m)
		case "d":
			return confirmDeleteSelected(m)
		case "e":
			if m.View == ViewBookmarks {
				return enqueueSelected(m, false)
			}
		case "n":
			if m.View == ViewBookmarks {
				return enqueueSelected(m, true)
			}
		}
	case tea.KeyTab:
		return toggleView(m), nil
	case tea.KeyDown:
		return moveBy(m, 1), nil
	case tea.KeyUp:
		return moveBy(m, -1), nil
	case tea.KeyHome:
		return moveJump(m, jumpTop), nil
	case tea.KeyEnd:
		return moveJump(m, jumpBottom), nil
	case tea.KeyPgUp:
		return moveBy(m, -pageStep()), nil
	case tea.KeyPgDown:
		return moveBy(m, pageStep()), nil
	case tea.KeyEnter:
		return activateSelected(m)
	case tea.KeyEsc:
		if m.Filter != "" {
			m.Filter = ""
			m.Selected = 0
		}
		return m, nil
	}
	return m, nil
}

// moveBy moves the list cursor by a signed delta, clamped to the visible list.
func moveBy(m Model, delta int) Model {
	visible := visibleList(m)
	if len(visible) == 0 {
		return m
	}
	m.Selected = clamp(m.Selected+delta, 0, len(visible)-1)
	return m
}

// moveJump moves the list cursor to a jump target, leaving an empty list's
// cursor untouched (jumpIndex reports no selectable position).
func moveJump(m Model, target jumpTarget) Model {
	if idx, ok := jumpIndex(target, len(visibleList(m))); ok {
		m.Selected = idx
	}
	return m
}

// toggleView cycles the four base views (playmark's toggle_view/1): clear the
// local browser state, the videos listing, the channel context, the cursor,
// the filter, and any transient status.
func toggleView(m Model) Model {
	next := m.View
	switch m.View {
	case ViewBookmarks:
		next = ViewSubscriptions
	case ViewSubscriptions:
		next = ViewPlaylists
	case ViewPlaylists:
		next = ViewLocals
	case ViewLocals:
		next = ViewBookmarks
	}
	m = clearLocalBrowser(m)
	m.View = next
	m.Videos = nil
	m.ChannelName = nil
	m.ChannelURL = nil
	m.VideoTab = source.TabVideos
	m.Selected = 0
	m.Status = nil
	m.StatusKind = ""
	m.Filter = ""
	return m
}

// clearLocalBrowser wipes the local-browsing frame state, mirroring
// playmark's clear_local_browser/1.
func clearLocalBrowser(m Model) Model {
	m.LocalRoot = nil
	m.LocalRootName = nil
	m.LocalPath = nil
	m.LocalStack = nil
	m.LocalRequestRef = ""
	m.LocalRows = nil
	m.PendingRefresh = nil
	return m
}

// startInput opens the add field, clearing any leftover text (playmark's
// start_input/1). A status set here arms the footer's self-clear.
func startInput(m Model) (Model, tea.Cmd) {
	m.Mode = ModeInput
	m.Input = ""
	m.InputCursor = 0
	m.Status = nil
	m.StatusKind = ""
	return m, nil
}

// activateSelected is Enter on the base list: play a bookmark or open a
// saved source (playmark's activate_selected/1).
func activateSelected(m Model) (Model, tea.Cmd) {
	switch m.View {
	case ViewBookmarks:
		return playSelected(m)
	case ViewSubscriptions:
		return loadVideos(m)
	case ViewPlaylists:
		return loadPlaylistVideos(m)
	case ViewLocals:
		return loadFiles(m)
	}
	return m, nil
}

// playSelected starts a play for the selected row: the active view decides
// the local flag (playmark's play_selected/1), the player call spawns in a
// task, and the TUI drops into the preparation mode.
func playSelected(m Model) (Model, tea.Cmd) {
	item, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	if m.View == ViewLocals {
		// A local entry is a real path handed straight to the player; the
		// generic builder assumes a YouTube URL, so the local flag forks it.
		return startPlay(m, playItem{
			Title:  item.Title,
			URL:    item.URL,
			Local:  true,
			Author: itemAuthor(item.Value),
		})
	}
	// The shared builder keeps this path and every other YouTube-row play
	// path (videos, search, explore in later tasks) on one item shape.
	play := playableVideo(source.Video{
		Title:  item.Title,
		URL:    item.URL,
		Author: itemAuthor(item.Value),
	})
	return startPlay(m, play)
}

// callPlayer runs one player call and classifies its exit, mapping the
// backend's Reason strings onto the TUI's PlayStatus. The context comes from
// the play's own cancellable context (update_playback.go's launchPlay), so a
// cancel or takeover asks the player to exit through its ctx.
func callPlayer(p player.Player, item playItem, ctx context.Context, opts player.Opts) (playStatusRes, error) {
	var res player.Result
	var err error
	if item.Local {
		res, err = p.PlayLocal(ctx, item.URL, opts)
	} else {
		res, err = p.Play(ctx, item.URL, opts)
	}
	return playStatusRes{Status: classifyPlay(res, err)}, err
}

type playStatusRes struct{ Status PlayStatus }

func classifyPlay(res player.Result, err error) PlayStatus {
	if err != nil {
		return PlayUnknown
	}
	switch res.Reason {
	case player.ReasonCompleted:
		return PlayCompleted
	case player.ReasonStopped:
		return PlayStopped
	default:
		return PlayUnknown
	}
}

// loadVideos opens a subscription's listing: spawns the channel fetch and
// drops into the loading state (playmark's load_videos/1 + fetch_videos_tab).
func loadVideos(m Model) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	name := row.Title
	// Canonicalize the stored URL so the channel_url held in state (and
	// reused by switchTab) is tab-free even for a legacy subscription that
	// still carries a `/videos` segment (playmark's load_videos/1).
	url := row.URL
	if canonical, err := youtube.CanonicalChannelURL(url); err == nil {
		url = canonical
	}
	// The channel context is set here, before the spawn: the spawned task
	// captures m, so the closure sees the values the commit half reads back.
	m.ChannelName = &name
	m.ChannelURL = &url
	m.VideoTab = source.TabVideos
	return fetchVideosTab(m, url, name, source.TabVideos)
}

// fetchVideosTab spawns the channel fetch and enters the loading state.
// LoadingReturn remembers where Esc lands when the fetch is canceled.
func fetchVideosTab(m Model, url, name string, tab source.Tab) (Model, tea.Cmd) {
	ref := newRef()
	// Initial open from the list may fall back to Streams when the channel has
	// no Videos tab (playmark's fallback_to_streams? guard).
	fallbackToStreams := m.Mode == ModeList && tab == source.TabVideos
	m.ChannelRequestRef = ref
	m.LoadingReturn = m.Mode
	m.Mode = ModeLoading

	label := "videos"
	if tab == source.TabStreams {
		label = "streams"
	}
	msg := "Loading " + label + " from " + name + "… (Esc to cancel)"

	cmd := spawn(ref, func() tea.Msg {
		videos, err := m.Deps.Channel.ListVideos(contextOf(), url, tab)
		resultTab := tab
		if err != nil && fallbackToStreams && strings.Contains(err.Error(), "This channel does not have a videos tab") {
			videos, err = m.Deps.Channel.ListVideos(contextOf(), url, source.TabStreams)
			resultTab = source.TabStreams
		}
		if err != nil {
			return channelResult{Err: err, Tab: resultTab}
		}
		return channelResult{Videos: videos, Tab: resultTab}
	})
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// loadPlaylistVideos opens a saved playlist: spawns the YouTubePlaylist
// fetch and drops into the loading state (playmark's load_playlist_videos/1
// + fetch_playlist_videos).
func loadPlaylistVideos(m Model) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	title := row.Title
	url := row.URL
	m.ChannelName = &title
	m.ChannelURL = nil
	m.VideoTab = source.TabVideos
	return fetchPlaylistVideos(m, url, title, ModeList)
}

// fetchPlaylistVideos spawns the playlist-entries fetch. PlaylistReturn
// decides where the listing goes on commit and where Esc lands on cancel.
func fetchPlaylistVideos(m Model, url, title string, returnMode Mode) (Model, tea.Cmd) {
	ref := newRef()
	m.PlaylistRequestRef = ref
	m.PlaylistReturn = returnMode
	m.LoadingReturn = returnMode
	m.Mode = ModeLoading

	msg := "Loading " + title + "… (Esc to cancel)"

	cmd := spawn(ref, func() tea.Msg {
		videos, err := m.Deps.YouTubePlaylist.ListVideos(contextOf(), url)
		if err != nil {
			return playlistResult{Err: err}
		}
		return playlistResult{Videos: videos}
	})
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// loadFiles opens a registered local directory (playmark's load_files/1):
// clears the local browser, then fetches the root frame.
func loadFiles(m Model) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	m = clearLocalBrowser(m)
	name := row.Title
	path := row.URL
	m.LocalRoot = &path
	m.LocalRootName = &name
	m.LocalPath = &path
	m.ChannelName = &name
	m.ChannelURL = nil
	m.VideoTab = source.TabVideos
	return fetchLocalEntries(m, path, name, nil, ModeList)
}

// fetchLocalEntries spawns one folder read. The stack preserves the parent
// frames so Esc restores them (playmark's fetch_local_entries).
func fetchLocalEntries(m Model, path, name string, stack []LocalSnapshot, returnMode Mode) (Model, tea.Cmd) {
	ref := newRef()
	m.LocalRequestRef = ref
	m.LocalStack = stack
	m.LoadingReturn = returnMode
	m.Mode = ModeLoading

	msg := "Reading " + name + "… (Esc to cancel)"

	cmd := spawn(ref, func() tea.Msg {
		entries, err := m.Deps.LocalFiles.ListEntries(contextOf(), path)
		if err != nil {
			return localResult{Err: err}
		}
		return localResult{Entries: entries}
	})
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// confirmDeleteSelected stages the list delete behind a confirmation
// (playmark's confirm_delete_selected/1): the row and a prompt go into
// Confirm, mode flips, and the delete runs from handleConfirmKey on "y". A
// no-op when nothing is selected. The status is cleared — staging a question
// must not leave the old answer on screen.
func confirmDeleteSelected(m Model) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	m.Confirm = &Confirm{Action: "delete_selected", Prompt: deletePrompt(m, row)}
	m.ConfirmReturn = m.Mode
	m.Mode = ModeConfirm
	m.Status = nil
	m.StatusKind = ""
	// Staging the confirm clears any prior status; a nil status arms no
	// self-clear (nothing to clear).
	return m, nil
}

// deletePrompt words the delete prompt per view (playmark's delete_prompt/1).
func deletePrompt(m Model, row rowItem) string {
	switch m.View {
	case ViewBookmarks:
		return `Delete bookmark "` + row.Title + `"?`
	case ViewSubscriptions:
		return `Unsubscribe from "` + row.Title + `"?`
	case ViewPlaylists:
		return `Remove playlist "` + row.Title + `"?`
	case ViewLocals:
		return `Remove local directory "` + row.Title + `"?`
	}
	return `Delete "` + row.Title + `"?`
}

// --- confirm mode ------------------------------------------------------------------

// handleConfirmKey: "y" performs the staged action; any other key (including
// Esc) cancels (playmark's handle_confirm_key/2). The staging half clears the
// status by hand; the performing half arms the self-clear through setStatus.
func handleConfirmKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.Type == tea.KeyRunes && string(msg.Runes) == "y" {
		return performConfirmed(m)
	}
	return cancelConfirm(m)
}

func performConfirmed(m Model) (Model, tea.Cmd) {
	switch m.Confirm.Action {
	case "delete_selected":
		return deleteSelected(m)
	case "delete_local_entry":
		return deleteLocalEntry(m)
	case "remove_queued":
		return removeQueued(m)
	case "clear_queue":
		return clearQueue(m)
	case "remove_history":
		return removeHistory(m)
	case "clear_history":
		return clearHistory(m)
	}
	return cancelConfirm(m)
}

func cancelConfirm(m Model) (Model, tea.Cmd) {
	m.Mode = m.ConfirmReturn
	m.Confirm = nil
	return setStatus(m, "Canceled")
}

// deleteSelected runs the staged delete: calls the view's store Delete,
// re-reads the list, clamps the cursor, and reports (playmark's
// delete_selected/1).
func deleteSelected(m Model) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		m.Mode = m.ConfirmReturn
		m.Confirm = nil
		return m, nil
	}

	// Delete and the re-read run in the spawned task: re-reading a large list
	// scans the whole table, and Update must not block on it. The confirm
	// closes now and commitDeleteDone fills the list in.
	view := m.View
	ref := newRef()
	m.DeleteRequestRef = ref
	m.Confirm = nil
	m.Mode = m.ConfirmReturn
	deps := m.Deps
	return m, spawn(ref, func() tea.Msg {
		msg := deleteDoneMsg{View: view}
		var err error
		switch view {
		case ViewBookmarks:
			if err = deps.Bookmarks.Delete(row.ID); err == nil {
				msg.Bookmarks, err = deps.Bookmarks.List()
			}
			msg.Status = "Deleted"
		case ViewSubscriptions:
			if err = deps.Subscriptions.Delete(row.ID); err == nil {
				msg.Subscriptions, err = deps.Subscriptions.List()
			}
			msg.Status = "Unsubscribed"
		case ViewPlaylists:
			if err = deps.Playlists.Delete(row.ID); err == nil {
				msg.Playlists, err = deps.Playlists.List()
			}
			msg.Status = "Removed"
		case ViewLocals:
			if err = deps.Locals.Delete(row.ID); err == nil {
				msg.Locals, err = deps.Locals.List()
			}
			msg.Status = "Removed"
		}
		msg.Err = err
		return msg
	})
}

// commitDeleteDone folds a finished base-list delete into the model. A stale
// ref (a newer delete superseded it) is dropped.
func commitDeleteDone(m Model, msg deleteDoneMsg) (Model, tea.Cmd) {
	if msg.Ref != m.DeleteRequestRef {
		return m, nil
	}
	if msg.Err != nil {
		return setErrorStatus(m, "Delete failed: "+msg.Err.Error())
	}
	switch msg.View {
	case ViewBookmarks:
		m.Bookmarks = msg.Bookmarks
	case ViewSubscriptions:
		m.Subscriptions = msg.Subscriptions
	case ViewPlaylists:
		m.Playlists = msg.Playlists
	case ViewLocals:
		m.Locals = msg.Locals
	}
	m.Selected = clampIndex(m.Selected, len(visibleList(m)))
	return setStatus(m, msg.Status)
}

// deleteLocalEntry runs the staged local-file delete: delete and re-read are
// one task (playmark's delete_local_entry/1), reported through the ordinary
// localResult so no new message tag is needed.
func deleteLocalEntry(m Model) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		m.Mode = m.ConfirmReturn
		m.Confirm = nil
		return m, nil
	}
	dir := ""
	if m.LocalPath != nil {
		dir = *m.LocalPath
	}
	name := row.Title

	// Reuse the local re-read pending record: the commit half is the ordinary
	// localResult handler, and Delete tells it to report "Deleted <name>. ..."
	// and to keep the cached listing on a failure rather than the directory
	// error wording. The cursor is carried over and clamped by the commit.
	selectedID := ""
	if row, ok := selectedRow(m); ok {
		selectedID = row.URL
	}
	m.PendingRefresh = &localRefresh{
		Cursor:     m.Selected,
		Filter:     m.Filter,
		SelectedID: selectedID,
		Delete:     true,
		DeleteName: name,
	}

	ref := newRef()
	m.LocalRequestRef = ref
	m.Confirm = nil
	m.LoadingReturn = ModeVideos
	m.Mode = ModeLoading
	m.Status = nil
	m.StatusKind = ""

	cmd := spawn(ref, func() tea.Msg {
		if err := m.Deps.LocalFiles.Delete(contextOf(), dir, name); err != nil {
			return localResult{Err: err}
		}
		entries, err := m.Deps.LocalFiles.ListEntries(contextOf(), dir)
		if err != nil {
			return localResult{Err: err}
		}
		return localResult{Entries: entries}
	})
	msg := "Deleting " + name + "… (Esc to cancel)"
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// --- videos mode -------------------------------------------------------------------

func handleVideosKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "j":
			return moveBy(m, 1), nil
		case "k":
			return moveBy(m, -1), nil
		case "g":
			return moveJump(m, jumpTop), nil
		case "G":
			return moveJump(m, jumpBottom), nil
		case "b":
			return bookmarkSelectedVideo(m)
		case "d":
			if m.View == ViewLocals {
				return confirmDeleteLocalFile(m)
			}
		case "e":
			return enqueueSelected(m, false)
		case "n":
			return enqueueSelected(m, true)
		case "s":
			return switchTab(m, source.TabStreams)
		case "v":
			return switchTab(m, source.TabVideos)
		case "p":
			return openChannelPlaylistsLevel(m)
		case "r":
			if m.View == ViewLocals && m.LocalPath != nil && m.LocalRoot != nil {
				return refreshLocalEntries(m)
			}
		case "/":
			return openFilter(m)
		}
	case tea.KeyDown:
		return moveBy(m, 1), nil
	case tea.KeyUp:
		return moveBy(m, -1), nil
	case tea.KeyHome:
		return moveJump(m, jumpTop), nil
	case tea.KeyEnd:
		return moveJump(m, jumpBottom), nil
	case tea.KeyPgUp:
		return moveBy(m, -pageStep()), nil
	case tea.KeyPgDown:
		return moveBy(m, pageStep()), nil
	case tea.KeyEnter:
		if m.View == ViewLocals {
			return activateLocalEntry(m)
		}
		return playSelected(m)
	case tea.KeyEsc:
		return videosEsc(m), nil
	}
	return m, nil
}

// videosEsc mirrors playmark's handle_videos_key("esc", ...) ladder: a
// filter clears first; otherwise a channel-playlists origin restores the
// container level; otherwise a local stack pops a parent; otherwise the
// listing is dropped and the base list restored.
func videosEsc(m Model) Model {
	if m.Filter != "" {
		m.Filter = ""
		m.Selected = 0
		return m
	}
	if m.VideosReturn == ModeChannelPlaylists {
		m.Mode = ModeChannelPlaylists
		m.Videos = nil
		m.VideosReturn = ModeList
		m.ChannelName = m.ChannelPlaylistChannelName
		m.ChannelURL = m.ChannelPlaylistChannelURL
		m.VideoTab = source.TabVideos
		m.Selected = 0
		m.Filter = ""
		m.Status = nil
		m.StatusKind = ""
		return m
	}
	if m.View == ViewLocals && len(m.LocalStack) > 0 {
		parent := m.LocalStack[0]
		m.LocalStack = m.LocalStack[1:]
		m.LocalRows = parent.Rows
		m.LocalPath = &parent.Path
		m.Selected = parent.Cursor
		m.Filter = parent.Filter
		m.Status = nil
		m.StatusKind = ""
		return m
	}
	if m.View == ViewLocals {
		m = clearLocalBrowser(m)
	}
	m.Mode = ModeList
	m.Videos = nil
	m.ChannelName = nil
	m.ChannelURL = nil
	m.VideoTab = source.TabVideos
	m.Selected = 0
	m.Status = nil
	m.StatusKind = ""
	m.Filter = ""
	return m
}

// activateLocalEntry is Enter in a local folder: a child directory pushes a
// parent frame and loads the next frame; a file plays (playmark's
// activate_local_entry/1).
func activateLocalEntry(m Model) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	if row.IsDir {
		dir := ""
		if m.LocalPath != nil {
			dir = *m.LocalPath
		}
		name := row.Title
		parent := LocalSnapshot{
			Path:   dir,
			Rows:   m.LocalRows,
			Cursor: m.Selected,
			Filter: m.Filter,
		}
		stack := append(append([]LocalSnapshot{}, m.LocalStack...), parent)
		return fetchLocalEntries(m, row.URL, name, stack, ModeVideos)
	}
	return playSelected(m)
}

// switchTab re-fetches the currently-open channel's other tab in place. Only
// meaningful in videos mode with a channel URL; a no-op otherwise (playmark's
// switch_tab/2).
func switchTab(m Model, tab source.Tab) (Model, tea.Cmd) {
	if m.Mode != ModeVideos || m.ChannelURL == nil || m.VideoTab == tab {
		return m, nil
	}
	name := ""
	if m.ChannelName != nil {
		name = *m.ChannelName
	}
	// Set VideoTab before the spawn: the spawn closure captures m, and the
	// commit reads the tab back off it.
	m.VideoTab = tab
	ref := newRef()
	m.ChannelRequestRef = ref
	m.LoadingReturn = m.Mode
	m.Mode = ModeLoading

	label := "videos"
	if tab == source.TabStreams {
		label = "streams"
	}
	msg := "Loading " + label + " from " + name + "… (Esc to cancel)"

	cmd := spawn(ref, func() tea.Msg {
		videos, err := m.Deps.Channel.ListVideos(contextOf(), *m.ChannelURL, m.VideoTab)
		if err != nil {
			return channelResult{Err: err, Tab: m.VideoTab}
		}
		return channelResult{Videos: videos, Tab: m.VideoTab}
	})
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// openChannelPlaylistsLevel opens the non-playable playlist-container level
// for a channel listing (playmark's open_channel_playlists/1).
func openChannelPlaylistsLevel(m Model) (Model, tea.Cmd) {
	if m.ChannelURL == nil {
		return m, nil
	}
	name := ""
	if m.ChannelName != nil {
		name = *m.ChannelName
	}
	m.ChannelPlaylistChannelName = m.ChannelName
	m.ChannelPlaylistChannelURL = m.ChannelURL
	m.ChannelPlaylistsReturn = ModeVideos
	ref := newRef()
	// The channel-tab fetch reports through the channel request ref, so the
	// commit guard matches it; the playlists-level ref tracks the container
	// level's own cancellation.
	m.ChannelRequestRef = ref
	m.ChannelPlaylistsRequestRef = ref
	m.Mode = ModeChannelPlaylistsLoading

	msg := "Loading playlists from " + name + "… (Esc to cancel)"
	cmd := spawn(ref, func() tea.Msg {
		playlists, err := m.Deps.Channel.ListPlaylists(contextOf(), *m.ChannelURL)
		if err != nil {
			return channelResult{Err: err}
		}
		return channelResult{Playlists: playlists}
	})
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// enqueueSelected appends the selected video or local file to the playback
// queue — the tail (e) or the head (n) — carrying its local flag
// (playmark's enqueue_selected/2). The write goes through the store seam
// (Deps.Queue.Enqueue/EnqueueNext) and the in-memory copy is re-read, so an
// enqueued item survives a quit and the Phase 6 queue modal has something
// persistent to manage.
func enqueueSelected(m Model, next bool) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	if m.View == ViewLocals && row.IsDir {
		// A local directory is not a media file: refuse with playmark's wording.
		return setStatus(m, "Only media files can be queued")
	}
	local := m.View == ViewLocals
	item := playItem{Title: row.Title, URL: row.URL, Local: local, Author: itemAuthor(row.Value)}
	return enqueueVideoRow(m, item, next)
}

// confirmDeleteLocalFile stages the local-file delete. A folder row is
// refused outright rather than staged — asking a question whose only answer
// is no is worse than not asking (playmark's confirm_delete_local_file/1).
func confirmDeleteLocalFile(m Model) (Model, tea.Cmd) {
	row, ok := selectedRow(m)
	if !ok {
		return m, nil
	}
	if row.IsDir {
		return setStatus(m, "Only files can be deleted")
	}
	m.Confirm = &Confirm{Action: "delete_local_entry", Prompt: `Delete file "` + row.Title + `" from disk?`}
	m.ConfirmReturn = m.Mode
	m.Mode = ModeConfirm
	m.Status = nil
	m.StatusKind = ""
	return m, nil
}

// refreshLocalEntries re-reads only the current folder frame through the
// tracked local request, keeping its filter and restored selection
// (playmark's refresh_local_entries/1).
func refreshLocalEntries(m Model) (Model, tea.Cmd) {
	dir := ""
	if m.LocalPath != nil {
		dir = *m.LocalPath
	}
	// The status names the folder being read: the registered root at the
	// top level, or the subfolder's own basename below it (playmark's
	// pending.name = state.channel_name).
	name := dir
	if m.LocalRoot != nil && m.LocalPath != nil && *m.LocalPath == *m.LocalRoot {
		if m.LocalRootName != nil {
			name = *m.LocalRootName
		}
	} else if m.LocalPath != nil {
		name = filepath.Base(*m.LocalPath)
	}
	selectedID := ""
	if row, ok := selectedRow(m); ok {
		selectedID = row.URL
	}
	// The frame's filter, cursor, and selected entry ride on the pending
	// request: the re-read commit restores them (the ordinary localResult path
	// has no per-request slot, so the pending state lives in the model).
	// Refresh marks it so the commit status carries playmark's "Refreshed: "
	// prefix.
	m.PendingRefresh = &localRefresh{Cursor: m.Selected, Filter: m.Filter, SelectedID: selectedID, Refresh: true}

	ref := newRef()
	m.LocalRequestRef = ref
	m.LoadingReturn = ModeVideos
	m.Mode = ModeLoading

	msg := "Refreshing " + name + "… (Esc to cancel)"
	cmd := spawn(ref, func() tea.Msg {
		entries, err := m.Deps.LocalFiles.ListEntries(contextOf(), dir)
		if err != nil {
			return localResult{Err: err}
		}
		return localResult{Entries: entries}
	})
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// localRefresh records the cursor/filter a local `r` or delete re-read
// restores after its commit, and the delete marker when the re-read follows a
// local-file delete (playmark's local_pending fields).
type localRefresh struct {
	Cursor int
	Filter string
	// SelectedID is the path of the entry that was selected when the re-read
	// started; the commit restores the cursor onto that entry when it is still
	// present, falling back to Cursor clamped (playmark's selected_id).
	SelectedID string
	Delete     bool
	DeleteName string
	Refresh    bool
}

// --- filter mode ---------------------------------------------------------------------

// openFilter opens the incremental filter over the current list, remembering
// the base mode to restore and prefilling the current term (playmark's
// open_filter/1).
func openFilter(m Model) (Model, tea.Cmd) {
	m.FilterReturn = m.Mode
	m.Mode = ModeFilter
	m.Input = m.Filter
	m.InputCursor = len([]rune(m.Input))
	return m, nil
}

// handleFilterKey: Enter/Esc close the field keeping the term; any other key
// edits it and the selection is reclamped into the narrowed list (playmark's
// handle_filter_key/3).
func handleFilterKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter, tea.KeyEsc:
		m.Mode = m.FilterReturn
		return m, nil
	}
	next, ok := editInput(m, msg)
	if !ok {
		return m, nil
	}
	m = next
	m.Filter = m.Input
	m.Selected = clampIndex(m.Selected, len(visibleList(m)))
	return m, nil
}

// editInput applies the shared text-field editing keys to m.Input/InputCursor:
// printable runes insert at the cursor; backspace deletes before it, delete
// after it; left/right/home/end move it. The bool reports whether the key was
// an editing key. Mirrors the key set ExRatatui's TextInput supports (playmark
// threads one shared TextInput through every field).
func editInput(m Model, msg tea.KeyMsg) (Model, bool) {
	runes, cursor := inputRunes(m)
	switch msg.Type {
	case tea.KeyBackspace:
		if cursor > 0 {
			runes = append(runes[:cursor-1], runes[cursor:]...)
			cursor--
		}
	case tea.KeyDelete:
		if cursor < len(runes) {
			runes = append(runes[:cursor], runes[cursor+1:]...)
		}
	case tea.KeyLeft:
		if cursor > 0 {
			cursor--
		}
	case tea.KeyRight:
		if cursor < len(runes) {
			cursor++
		}
	case tea.KeyHome:
		cursor = 0
	case tea.KeyEnd:
		cursor = len(runes)
	case tea.KeyRunes:
		insert := []rune(string(msg.Runes))
		runes = append(runes[:cursor], append(insert, runes[cursor:]...)...)
		cursor += len(insert)
	default:
		return m, false
	}
	m.Input = string(runes)
	m.InputCursor = cursor
	return m, true
}

// inputRunes returns Input as runes and InputCursor clamped into range, so a
// cursor left over from a longer value can never index out of bounds.
func inputRunes(m Model) ([]rune, int) {
	runes := []rune(m.Input)
	cursor := m.InputCursor
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}
	return runes, cursor
}

func trimLastRune(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return s
	}
	return string(runes[:len(runes)-1])
}

// --- input mode ------------------------------------------------------------------------

// handleInputKey: Esc cancels back to the list; Enter submits an add (empty
// input reports why); any other key edits the field (playmark's
// handle_input_key/2 + AddActions.start_add/2).
func handleInputKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.Mode = ModeList
		m.Input = ""
		m.InputCursor = 0
		m.Status = nil
		m.StatusKind = ""
		return m, nil
	case tea.KeyEnter:
		value := strings.TrimSpace(m.Input)
		if value == "" {
			hint := "Enter a URL first"
			if m.View == ViewLocals {
				hint = "Enter a directory path first"
			}
			return setErrorStatus(m, hint)
		}
		return startAdd(m, value)
	}
	next, ok := editInput(m, msg)
	if !ok {
		return m, nil
	}
	return next, nil
}

// --- channel playlists level ----------------------------------------------------------

func handleChannelPlaylistsKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "j":
			return moveChannelPlaylistsBy(m, 1), nil
		case "k":
			return moveChannelPlaylistsBy(m, -1), nil
		case "g":
			return moveChannelPlaylistsJump(m, jumpTop), nil
		case "G":
			return moveChannelPlaylistsJump(m, jumpBottom), nil
		case "p":
			return saveChannelPlaylist(m)
		case "s":
			return switchFromChannelPlaylists(m, source.TabStreams)
		case "v":
			return switchFromChannelPlaylists(m, source.TabVideos)
		case "/":
			m.Mode = ModeChannelPlaylistsFilter
			m.Input = m.ChannelPlaylistFilter
			m.InputCursor = len([]rune(m.Input))
			return m, nil
		}
	case tea.KeyDown:
		return moveChannelPlaylistsBy(m, 1), nil
	case tea.KeyUp:
		return moveChannelPlaylistsBy(m, -1), nil
	case tea.KeyHome:
		return moveChannelPlaylistsJump(m, jumpTop), nil
	case tea.KeyEnd:
		return moveChannelPlaylistsJump(m, jumpBottom), nil
	case tea.KeyPgUp:
		return moveChannelPlaylistsBy(m, -pageStep()), nil
	case tea.KeyPgDown:
		return moveChannelPlaylistsBy(m, pageStep()), nil
	case tea.KeyEnter:
		return loadChannelPlaylistVideos(m)
	case tea.KeyEsc:
		if m.ChannelPlaylistFilter != "" {
			m.ChannelPlaylistFilter = ""
			m.ChannelPlaylistSelected = 0
			return m, nil
		}
		return closeChannelPlaylists(m), nil
	}
	return m, nil
}

func visibleChannelPlaylists(m Model) []source.PlaylistContainer {
	return narrow(m.ChannelPlaylists, m.ChannelPlaylistFilter, []func(source.PlaylistContainer) string{
		func(c source.PlaylistContainer) string { return c.Title },
	})
}

func moveChannelPlaylistsBy(m Model, delta int) Model {
	playlists := visibleChannelPlaylists(m)
	if len(playlists) == 0 {
		return m
	}
	m.ChannelPlaylistSelected = clamp(m.ChannelPlaylistSelected+delta, 0, len(playlists)-1)
	return m
}

func moveChannelPlaylistsJump(m Model, target jumpTarget) Model {
	playlists := visibleChannelPlaylists(m)
	if idx, ok := jumpIndex(target, len(playlists)); ok {
		m.ChannelPlaylistSelected = idx
	}
	return m
}

// loadChannelPlaylistVideos opens the selected container's videos through
// the YouTubePlaylist source (playmark's load_channel_playlist_videos/1).
func loadChannelPlaylistVideos(m Model) (Model, tea.Cmd) {
	playlists := visibleChannelPlaylists(m)
	idx := clampIndex(m.ChannelPlaylistSelected, len(playlists))
	if len(playlists) == 0 {
		return m, nil
	}
	playlist := playlists[idx]
	title := playlist.Title
	url := playlist.URL
	m.ChannelName = &title
	m.ChannelURL = m.ChannelPlaylistChannelURL
	return fetchPlaylistVideos(m, url, title, ModeChannelPlaylists)
}

// saveChannelPlaylist persists the selected container as a saved playlist
// (playmark's save_channel_playlist/1): the save ref guards the in-flight
// spawn, so a second `p` before the first lands is ignored.
func saveChannelPlaylist(m Model) (Model, tea.Cmd) {
	if m.ChannelPlaylistSaveRef != "" {
		return m, nil
	}
	playlists := visibleChannelPlaylists(m)
	idx := clampIndex(m.ChannelPlaylistSelected, len(playlists))
	if len(playlists) == 0 {
		return m, nil
	}
	playlist := playlists[idx]
	title := playlist.Title
	url := playlist.URL
	channel := ""
	if m.ChannelPlaylistChannelName != nil {
		channel = *m.ChannelPlaylistChannelName
	}

	ref := newRef()
	m.ChannelPlaylistSaveRef = ref
	msg := "Saving " + title + "…"
	deps := m.Deps
	cmd := spawn(ref, func() tea.Msg {
		_, err := deps.Playlists.Add(url, title, channel)
		if err != nil {
			return addResult{Label: title, Err: err}
		}
		// Re-read the list in the same task so a large table never stalls
		// the commit on the UI goroutine.
		playlists, reloadErr := deps.Playlists.List()
		return addResult{Label: title, Reloaded: true, ReloadErr: reloadErr, Playlists: playlists}
	})
	m.Status = &msg
	m.StatusKind = StatusLoading
	return m, tea.Batch(cmd, armStatus(msg))
}

// switchFromChannelPlaylists refetches the channel's other playable tab from
// the container level (playmark's switch_from_channel_playlists/1).
func switchFromChannelPlaylists(m Model, tab source.Tab) (Model, tea.Cmd) {
	url := ""
	if m.ChannelPlaylistChannelURL != nil {
		url = *m.ChannelPlaylistChannelURL
	}
	name := ""
	if m.ChannelPlaylistChannelName != nil {
		name = *m.ChannelPlaylistChannelName
	}
	m.VideosReturn = ModeList
	// The channel context the fetch and its commit read back.
	m.ChannelName = m.ChannelPlaylistChannelName
	m.ChannelURL = m.ChannelPlaylistChannelURL
	m.VideoTab = tab
	return fetchVideosTab(m, url, name, tab)
}

// closeChannelPlaylists leaves the container level and drops back to the
// base list (playmark's close_channel_playlists/1).
func closeChannelPlaylists(m Model) Model {
	m.Mode = ModeList
	m.ChannelPlaylists = nil
	m.ChannelPlaylistSelected = 0
	m.ChannelPlaylistFilter = ""
	m.ChannelPlaylistChannelName = nil
	m.ChannelPlaylistChannelURL = nil
	m.ChannelName = nil
	m.ChannelURL = nil
	m.Videos = nil
	m.VideosReturn = ModeList
	m.Selected = 0
	m.Filter = ""
	m.Status = nil
	m.StatusKind = ""
	return m
}

func handleChannelPlaylistsFilterKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter, tea.KeyEsc:
		m.Mode = ModeChannelPlaylists
		return m, nil
	}
	next, ok := editInput(m, msg)
	if !ok {
		return m, nil
	}
	m = next
	m.ChannelPlaylistFilter = m.Input
	playlists := visibleChannelPlaylists(m)
	m.ChannelPlaylistSelected = clampIndex(m.ChannelPlaylistSelected, len(playlists))
	return m, nil
}

// --- playing (preparation) mode --------------------------------------------------------

// handlePlayingKey: the preparation mode's only key is Esc, which cancels the
// play (playmark's cancel_play/1). Cancel means stop waiting, not kill: the
// context is cancelled (asking the player to exit if it already launched),
// Playing is cleared so late reports fail the ref guard, and the mode returns
// to where the play was started. A queued item is deliberately not removed
// and the queue does not advance: cancelling is not completing.
func handlePlayingKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		if m.Playing == nil {
			// Defensive: a ModePlaying with no playing map has nothing to
			// cancel (playmark's cancel_play/1 no-op clause).
			return m, nil
		}
		cancelHandle(m.Playing.Ref)
		returnMode := modeOrList(m.Playing.ReturnMode)
		m = cancelPlay(m)
		m.Mode = returnMode
		return setStatus(m, "Canceled")
	}
	return m, nil
}

// --- fetching / loading cancel ---------------------------------------------------------

// handleFetchCancelKey handles Esc in the fetch and load states: the request
// ref is cleared so a late result from the abandoned task fails the ref guard
// (5.2 carry-forward: Esc invalidates non-play refs too), and the mode
// restores to where the fetch was started from.
func handleFetchCancelKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.Type != tea.KeyEsc {
		return m, nil
	}
	switch m.Mode {
	case ModeFetching:
		// The add task keeps running (nothing kills it), but its ref is
		// invalidated like every other request's: Esc means "drop whatever
		// the abandoned task eventually reports", so a late addResult fails
		// the stale-ref guard instead of committing over the restored list.
		m.AddRequestRef = ""
		m.Mode = ModeList
	case ModeChannelPlaylistsLoading:
		m.ChannelPlaylistsRequestRef = ""
		m.ChannelRequestRef = ""
		m.Mode = m.ChannelPlaylistsReturn
		if m.Mode == "" {
			m.Mode = ModeList
		}
	case ModeLoading:
		// Invalidate every browse request ref so whichever fetch is in
		// flight reports into a dropped ref. The pending local re-read record
		// goes with it so a late localResult cannot restore a stale frame.
		m.ChannelRequestRef = ""
		m.PlaylistRequestRef = ""
		m.LocalRequestRef = ""
		m.PendingRefresh = nil
		m.ChannelPlaylistsRequestRef = ""
		m.SearchRequestRef = ""
		m.ExploreRequestRef = ""
		m.AddRequestRef = ""
		m.BookmarkRequestRef = ""
		m.Mode = m.LoadingReturn
		if m.Mode == "" {
			m.Mode = ModeList
		}
	}
	return setStatus(m, "Canceled")
}

// --- shared row helpers -------------------------------------------------------------------

// enqueueVideoRow appends a play item to the playback queue — the tail (next
// false) or the head (next true) — through the queue store seam, then reloads
// the in-memory copy.
func enqueueVideoRow(m Model, item playItem, next bool) (Model, tea.Cmd) {
	qi := store.QueueItem{
		Title:  item.Title,
		URL:    item.URL,
		Author: item.Author,
		Local:  item.Local,
	}

	label := "Queued"
	if next {
		label = "Playing next"
	}
	ref := newRef()
	m.QueueRequestRef = ref
	deps := m.Deps
	cmd := spawn(ref, func() tea.Msg {
		var err error
		if next {
			_, err = deps.Queue.EnqueueNext(qi)
		} else {
			_, err = deps.Queue.Enqueue(qi)
		}
		if err != nil {
			return queueOpMsg{Op: "enqueue", Err: err}
		}
		items, err := deps.Queue.List()
		return queueOpMsg{Op: "enqueue", Items: items, Status: label + ": " + item.Title, Err: err, Reload: err != nil}
	})
	return m, cmd
}

// rowItem is the source-agnostic row the browse core reads: the id the
// stores key deletes on, the display title, the target url or path, and
// whether a local entry is a directory. builtRow adapts the four list row
// types into it so one set of handlers serves every list.
type rowItem struct {
	ID    int64
	Title string
	URL   string
	IsDir bool
	Value any
}

// selectedRow resolves the cursor's row from the visible list of the current
// base mode. Overlay modes (filter, confirm) resolve through effectiveMode so
// the cursor read agrees with what View renders (5.4 carry-forward).
func selectedRow(m Model) (rowItem, bool) {
	base := effectiveMode(m.Mode, m.returnForEffective())
	visible := visibleListWith(m, base)
	if m.Selected >= len(visible) {
		return rowItem{}, false
	}
	return visible[m.Selected], true
}

// returnForEffective resolves the return mode to hand effectiveMode: the
// filter's return for ModeFilter, the confirm's return for ModeConfirm.
func (m Model) returnForEffective() Mode {
	switch m.Mode {
	case ModeFilter:
		return m.FilterReturn
	case ModeConfirm:
		return m.ConfirmReturn
	}
	return m.Mode
}

// visibleList is the visible list for the current mode, resolving the
// overlay modes through effectiveMode.
func visibleList(m Model) []rowItem {
	return visibleListWith(m, effectiveMode(m.Mode, m.returnForEffective()))
}

// visibleListWith maps a base mode to its row list, narrowed by the active
// filter term. Mirrors playmark's Filter.visible/1.
func visibleListWith(m Model, base Mode) []rowItem {
	term := m.Filter
	if base == ModeChannelPlaylists {
		items := make([]rowItem, 0, len(m.ChannelPlaylists))
		for _, c := range narrow(m.ChannelPlaylists, m.ChannelPlaylistFilter, []func(source.PlaylistContainer) string{
			func(c source.PlaylistContainer) string { return c.Title },
		}) {
			items = append(items, rowItem{Title: c.Title, URL: c.URL, Value: c})
		}
		return items
	}
	switch base {
	case ModeVideos:
		if m.View == ViewLocals {
			items := make([]rowItem, 0, len(m.LocalRows))
			for _, e := range narrow(m.LocalRows, term, []func(source.LocalEntry) string{
				func(e source.LocalEntry) string { return e.Name },
			}) {
				items = append(items, rowItem{Title: e.Name, URL: e.Path, IsDir: e.IsDir, Value: e})
			}
			return items
		}
		items := make([]rowItem, 0, len(m.Videos))
		for _, v := range narrow(m.Videos, term, videoFields()) {
			items = append(items, rowItem{Title: v.Title, URL: v.URL, Value: v})
		}
		return items
	default:
		switch m.View {
		case ViewBookmarks:
			items := make([]rowItem, 0, len(m.Bookmarks))
			for _, b := range narrow(m.Bookmarks, term, bookmarkFields()) {
				items = append(items, rowItem{ID: b.ID, Title: b.Title, URL: b.URL, Value: b})
			}
			return items
		case ViewSubscriptions:
			items := make([]rowItem, 0, len(m.Subscriptions))
			for _, s := range narrow(m.Subscriptions, term, subscriptionFields()) {
				items = append(items, rowItem{ID: s.ID, Title: s.Name, URL: s.URL, Value: s})
			}
			return items
		case ViewPlaylists:
			items := make([]rowItem, 0, len(m.Playlists))
			for _, p := range narrow(m.Playlists, term, playlistFields()) {
				items = append(items, rowItem{ID: p.ID, Title: p.Title, URL: p.URL, Value: p})
			}
			return items
		case ViewLocals:
			items := make([]rowItem, 0, len(m.Locals))
			for _, l := range narrow(m.Locals, term, localFields()) {
				items = append(items, rowItem{ID: l.ID, Title: l.Name, URL: l.Path, Value: l})
			}
			return items
		}
	}
	return nil
}
