package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// This file is the Search overlay: the Go mirror of playmark's
// Playmark.TUI.SearchActions. Search is Explore's near-twin — a transient
// list, nothing persisted, opened over any browse mode and restored on Esc —
// but it carries two things Explore does not, and both are why it has its own
// cursor and filter fields rather than reusing the browse core's:
//
//  1. A query. It runs a four-mode sub-machine: ModeSearchInput collects the
//     query through the shared text input, ModeSearchLoading waits on the
//     task (Esc cancels, dropping the ref so a late result is ignored),
//     ModeSearchResults browses, and ModeSearchFilter narrows. `S` from the
//     results loops back to a fresh input without leaving the overlay.
//
//  2. A filter. It borrows the shared m.Input widget for both the query and
//     the filter term, but keeps its own SearchFilter/SearchSelected so a
//     nested navigation preserves the page underneath — every cursor move
//     here resolves through visibleSearch rather than the raw row list.
//
// Every row action — play, bookmark, enqueue — hands off to the same shared
// funnel a bookmark or a channel video uses (startPlay, the bookmark spawn,
// enqueueSelected's queue store), so a search result reaches the same funnels.
// The overlay owns only its own state keys: SearchVideos, SearchSelected,
// SearchQuery, SearchFilter, SearchReturn, SearchRequestRef.

// --- opening -----------------------------------------------------------------------

// openSearch opens the overlay in query-input mode, remembering the mode to
// restore on Esc (playmark's open_search/1). Clears every search field, so an
// overlay reopened after a previous search starts empty rather than showing
// stale rows.
func openSearch(m Model) (Model, tea.Cmd) {
	if !isSearchMode(m.Mode) {
		m.SearchReturn = m.Mode
	}
	m.Mode = ModeSearchInput
	m.SearchVideos = nil
	m.SearchSelected = 0
	m.SearchQuery = ""
	m.SearchFilter = ""
	m.SearchRequestRef = ""
	m.Input = ""
	m.Status = nil
	return m, nil
}

// isSearchMode reports whether a mode belongs to the search sub-machine.
func isSearchMode(mode Mode) bool {
	switch mode {
	case ModeSearchInput, ModeSearchLoading, ModeSearchResults, ModeSearchFilter:
		return true
	}
	return false
}

// --- key handlers -------------------------------------------------------------------

// handleSearchKey dispatches a key press inside the search overlay to the
// sub-mode's handler.
func handleSearchKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch m.Mode {
	case ModeSearchInput:
		return handleSearchInputKey(m, msg)
	case ModeSearchLoading:
		return handleSearchLoadingKey(m, msg)
	case ModeSearchResults:
		return handleSearchResultsKey(m, msg)
	case ModeSearchFilter:
		return handleSearchFilterKey(m, msg)
	}
	return m, nil
}

// handleSearchInputKey: Esc closes the overlay; Enter submits the query
// (empty reports a hint); any other key edits the field (playmark's
// handle_search_input_key/2).
func handleSearchInputKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		return closeSearch(m), nil
	case tea.KeyEnter:
		query := strings.TrimSpace(m.Input)
		if query == "" {
			return setStatus(m, "Enter a query first")
		}
		return startSearch(m, query)
	case tea.KeyBackspace:
		m.Input = trimLastRune(m.Input)
		return m, nil
	case tea.KeyRunes:
		m.Input += string(msg.Runes)
		return m, nil
	}
	return m, nil
}

// startSearch spawns the search task and drops into the loading state
// (playmark's start_search/2). The ref guards the late result.
func startSearch(m Model, query string) (Model, tea.Cmd) {
	ref := newRef()
	m.SearchRequestRef = ref
	m.SearchQuery = query
	m.Mode = ModeSearchLoading

	msg := "Searching " + query + "… (Esc to cancel)"
	cmd := spawn(ref, func() tea.Msg {
		videos, err := m.Deps.Search.Search(contextOf(), query)
		if err != nil {
			return searchResult{Err: err}
		}
		return searchResult{Videos: videos}
	})
	m.Status = &msg
	return m, tea.Batch(cmd, armStatus(msg))
}

// handleSearchLoadingKey: the only key accepted while the search runs is Esc,
// which cancels (drops the ref so the abandoned task's late result is
// ignored) and closes the overlay.
func handleSearchLoadingKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc {
		return cancelSearch(m)
	}
	return m, nil
}

// handleSearchResultsKey browses the results list: cursor movement, row
// actions, `/` opens the filter field, and `S` loops back to a fresh input.
func handleSearchResultsKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "j":
			return moveSearchBy(m, 1), nil
		case "k":
			return moveSearchBy(m, -1), nil
		case "g":
			return moveSearchJump(m, jumpTop), nil
		case "G":
			return moveSearchJump(m, jumpBottom), nil
		case "S":
			// A fresh query without leaving the overlay: clear the results,
			// the filter, and the query, back to the input mode.
			m.Mode = ModeSearchInput
			m.SearchVideos = nil
			m.SearchSelected = 0
			m.SearchQuery = ""
			m.SearchFilter = ""
			m.Input = ""
			m.Status = nil
			return m, nil
		case "b":
			return bookmarkSearchSelected(m)
		case "e":
			return enqueueSearchSelected(m, false)
		case "n":
			return enqueueSearchSelected(m, true)
		case "/":
			m.Mode = ModeSearchFilter
			m.Input = m.SearchFilter
			return m, nil
		}
	case tea.KeyDown:
		return moveSearchBy(m, 1), nil
	case tea.KeyUp:
		return moveSearchBy(m, -1), nil
	case tea.KeyHome:
		return moveSearchJump(m, jumpTop), nil
	case tea.KeyEnd:
		return moveSearchJump(m, jumpBottom), nil
	case tea.KeyPgUp:
		return moveSearchBy(m, -pageStep()), nil
	case tea.KeyPgDown:
		return moveSearchBy(m, pageStep()), nil
	case tea.KeyEnter:
		return playSearchSelected(m)
	case tea.KeyEsc:
		if m.SearchFilter != "" {
			m.SearchFilter = ""
			m.SearchSelected = 0
			return m, nil
		}
		return closeSearch(m), nil
	}
	return m, nil
}

// handleSearchFilterKey: Enter/Esc close the filter field keeping the term;
// any other key edits it and the cursor is reclamped into the narrowed list
// (playmark's handle_search_filter_key/2).
func handleSearchFilterKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEnter, tea.KeyEsc:
		m.Mode = ModeSearchResults
		return m, nil
	case tea.KeyBackspace:
		m.Input = trimLastRune(m.Input)
	case tea.KeyRunes:
		m.Input += string(msg.Runes)
	default:
		return m, nil
	}
	m.SearchFilter = m.Input
	m.SearchSelected = clampIndex(m.SearchSelected, len(visibleSearch(m)))
	return m, nil
}

// --- cursor and row helpers -----------------------------------------------------------

// visibleSearch is the visible search list: rows narrowed by the overlay's
// own filter term. Mirrors playmark's Filter.visible_search/1.
func visibleSearch(m Model) []source.Video {
	return narrow(m.SearchVideos, m.SearchFilter, videoFields())
}

// moveSearchBy moves the search cursor by a signed delta, clamped to the
// visible list.
func moveSearchBy(m Model, delta int) Model {
	visible := visibleSearch(m)
	if len(visible) == 0 {
		return m
	}
	m.SearchSelected = clamp(m.SearchSelected+delta, 0, len(visible)-1)
	return m
}

// moveSearchJump moves the search cursor to a jump target, leaving an empty
// list's cursor untouched.
func moveSearchJump(m Model, target jumpTarget) Model {
	if idx, ok := jumpIndex(target, len(visibleSearch(m))); ok {
		m.SearchSelected = idx
	}
	return m
}

// selectedSearchVideo resolves the cursor's row in the visible search list.
func selectedSearchVideo(m Model) (source.Video, bool) {
	visible := visibleSearch(m)
	if m.SearchSelected >= len(visible) {
		return source.Video{}, false
	}
	return visible[m.SearchSelected], true
}

// playSearchSelected starts a play for the selected search row through the
// shared play funnel (playmark's play_search_selected/1).
func playSearchSelected(m Model) (Model, tea.Cmd) {
	video, ok := selectedSearchVideo(m)
	if !ok {
		return m, nil
	}
	return startPlay(m, playableVideo(video))
}

// bookmarkSearchSelected bookmarks the selected search row through the same
// oEmbed funnel as every other video row (playmark's bookmark_search_selected/1).
func bookmarkSearchSelected(m Model) (Model, tea.Cmd) {
	video, ok := selectedSearchVideo(m)
	if !ok {
		return m, nil
	}
	url := video.URL
	title := video.Title

	ref := newRef()
	m.BookmarkRequestRef = ref
	msg := "Bookmarking " + title + "…"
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

// enqueueSearchSelected appends the selected search row to the playback
// queue — the tail (e) or the head (n) (playmark's enqueue_search_selected/2).
func enqueueSearchSelected(m Model, next bool) (Model, tea.Cmd) {
	video, ok := selectedSearchVideo(m)
	if !ok {
		return m, nil
	}
	item := playableVideo(video)
	qi := store.QueueItem{
		Title:  item.Title,
		URL:    item.URL,
		Author: item.Author,
		Local:  item.Local,
	}

	var err error
	if next {
		_, err = m.Deps.Queue.EnqueueNext(qi)
	} else {
		_, err = m.Deps.Queue.Enqueue(qi)
	}
	if err != nil {
		return setStatus(m, "Could not queue: "+err.Error())
	}
	queue, err := m.Deps.Queue.List()
	if err != nil {
		return setStatus(m, "Could not reload queue: "+err.Error())
	}
	m.Queue = queue
	return setStatus(m, "Queued "+item.Title)
}

// --- result commit and cancel ----------------------------------------------------------

// commitSearchResult folds the search result. The ref in the head is the
// staleness check: a result only lands while the overlay is still waiting on
// *that* request, so a page superseded by a newer query — or cancelled
// outright, which clears the ref — is dropped.
func (m Model) commitSearchResult(msg searchResult) (Model, tea.Cmd) {
	if msg.Ref == "" || msg.Ref != m.SearchRequestRef {
		return m, nil
	}
	if msg.Err != nil {
		// A failure drops back to the input mode so the query can be
		// corrected (playmark's error clause).
		m.SearchRequestRef = ""
		m.Mode = ModeSearchInput
		return setStatus(m, "Search failed: "+msg.Err.Error())
	}

	query := m.SearchQuery
	m.SearchVideos = msg.Videos
	m.SearchSelected = 0
	m.SearchFilter = ""
	m.SearchRequestRef = ""
	m.Mode = ModeSearchResults
	if len(msg.Videos) == 0 {
		return setStatus(m, "No results for "+query)
	}
	return setStatus(m, countWithLabel(msg.Videos, "result", "")+" for "+query)
}

// cancelSearch is Esc during the load: drops the ref so the abandoned task's
// late report fails the stale-ref guard, and restores the mode the overlay
// was opened from. The spawned task keeps running (nothing kills it), exactly
// as the browse core's Esc cancels work (playmark's cancel_search/1).
func cancelSearch(m Model) (Model, tea.Cmd) {
	m.SearchRequestRef = ""
	m.Mode = searchReturnMode(m)
	return setStatus(m, "Canceled")
}

// closeSearch leaves the overlay and restores the mode it was opened from.
func closeSearch(m Model) Model {
	m.Mode = searchReturnMode(m)
	m.SearchRequestRef = ""
	m.Status = nil
	return m
}

// searchReturnMode resolves SearchReturn for a return: an unset return or a
// self-referential one (older/forced test states) resolves to the base list.
func searchReturnMode(m Model) Mode {
	if m.SearchReturn == "" || isSearchMode(m.SearchReturn) {
		return ModeList
	}
	return m.SearchReturn
}
