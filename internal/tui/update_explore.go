package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/source"
	"github.com/fazaimron27/playshell/internal/store"
)

// This file is the Explore overlay: the Go mirror of playmark's
// Playmark.TUI.ExploreActions. YouTube's homepage recommendations — a
// transient list with no persistence behind it, nothing saved, rows re-fetched
// every time the overlay opens. It opens over any browse mode (E) and restores
// that mode on Esc, but unlike the queue and history modals it has a loading
// state to cancel: Esc drops the request ref, so the in-flight fetch's late
// result is ignored rather than committed.
//
// It also has no filter. Search, its near-twin, keeps SearchFilter and its own
// cursor so a nested navigation can preserve the page underneath; Explore is a
// single flat list, so `/` is simply not bound here.
//
// Every row action — play, bookmark, enqueue — hands off to the same shared
// funnels Search uses (startPlay, the bookmark spawn, the queue store), so an
// Explore row reaches the same funnels a bookmark or a channel video does. The
// overlay owns only its own state keys: ExploreVideos, ExploreSelected,
// ExploreReturn, ExploreRequestRef.

// --- opening -----------------------------------------------------------------------

// openExplore opens the overlay and starts the homepage fetch, remembering the
// mode to restore on Esc (playmark's open_explore/1). The request ref guards
// the late result.
func openExplore(m Model) (Model, tea.Cmd) {
	// Reopening from inside the overlay re-fetches; ExploreReturn stays the
	// page underneath.
	if m.Mode != ModeExplore && m.Mode != ModeExploreLoading {
		m.ExploreReturn = m.Mode
	}
	ref := newRef()
	m.ExploreRequestRef = ref
	m.ExploreVideos = nil
	m.ExploreSelected = 0
	m.Mode = ModeExploreLoading

	msg := "Loading YouTube recommendations… (Esc to cancel)"
	cmd := spawn(ref, func() tea.Msg {
		videos, err := m.Deps.Explore.Explore(contextOf())
		if err != nil {
			return exploreResult{Err: err}
		}
		return exploreResult{Videos: videos}
	})
	m.Status = &msg
	return m, tea.Batch(cmd, armStatus(msg))
}

// --- key handlers -------------------------------------------------------------------

// handleExploreKey dispatches a key press inside the explore overlay. The
// loading state accepts only Esc (cancel); the results state browses the flat
// list.
func handleExploreKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch m.Mode {
	case ModeExploreLoading:
		if msg.Type == tea.KeyEsc {
			return cancelExplore(m)
		}
		return m, nil
	case ModeExplore:
		return handleExploreResultsKey(m, msg)
	}
	return m, nil
}

// handleExploreResultsKey browses the recommendations: cursor movement and
// row actions.
func handleExploreResultsKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "j":
			return moveExploreBy(m, 1), nil
		case "k":
			return moveExploreBy(m, -1), nil
		case "g":
			return moveExploreJump(m, jumpTop), nil
		case "G":
			return moveExploreJump(m, jumpBottom), nil
		case "E":
			// Re-fetch from inside the overlay.
			return openExplore(m)
		case "b":
			return bookmarkExploreSelected(m)
		case "e":
			return enqueueExploreSelected(m, false)
		case "n":
			return enqueueExploreSelected(m, true)
		}
	case tea.KeyDown:
		return moveExploreBy(m, 1), nil
	case tea.KeyUp:
		return moveExploreBy(m, -1), nil
	case tea.KeyHome:
		return moveExploreJump(m, jumpTop), nil
	case tea.KeyEnd:
		return moveExploreJump(m, jumpBottom), nil
	case tea.KeyPgUp:
		return moveExploreBy(m, -pageStep()), nil
	case tea.KeyPgDown:
		return moveExploreBy(m, pageStep()), nil
	case tea.KeyEnter:
		return playExploreSelected(m)
	case tea.KeyEsc:
		// Esc restores the mode Explore was opened from.
		m.Mode = exploreReturnMode(m)
		m.Status = nil
		return m, nil
	}
	return m, nil
}

// --- cursor and row helpers -----------------------------------------------------------

// moveExploreBy moves the explore cursor by a signed delta, clamped to the
// list.
func moveExploreBy(m Model, delta int) Model {
	if len(m.ExploreVideos) == 0 {
		return m
	}
	m.ExploreSelected = clamp(m.ExploreSelected+delta, 0, len(m.ExploreVideos)-1)
	return m
}

// moveExploreJump moves the explore cursor to a jump target, leaving an empty
// list's cursor untouched.
func moveExploreJump(m Model, target jumpTarget) Model {
	if idx, ok := jumpIndex(target, len(m.ExploreVideos)); ok {
		m.ExploreSelected = idx
	}
	return m
}

// selectedExploreVideo resolves the cursor's row.
func selectedExploreVideo(m Model) (source.Video, bool) {
	if m.ExploreSelected >= len(m.ExploreVideos) {
		return source.Video{}, false
	}
	return m.ExploreVideos[m.ExploreSelected], true
}

// playExploreSelected starts a play for the selected explore row through the
// shared play funnel (playmark's play_explore_selected/1).
func playExploreSelected(m Model) (Model, tea.Cmd) {
	video, ok := selectedExploreVideo(m)
	if !ok {
		return m, nil
	}
	return startPlay(m, playableVideo(video))
}

// bookmarkExploreSelected bookmarks the selected explore row through the same
// oEmbed funnel as every other video row (playmark's bookmark_explore_selected/1).
func bookmarkExploreSelected(m Model) (Model, tea.Cmd) {
	video, ok := selectedExploreVideo(m)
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

// enqueueExploreSelected appends the selected explore row to the playback
// queue — the tail (e) or the head (n) (playmark's enqueue_explore_selected/2).
func enqueueExploreSelected(m Model, next bool) (Model, tea.Cmd) {
	video, ok := selectedExploreVideo(m)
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

// commitExploreResult folds the explore result. The ref in the head is the
// staleness check: a canceled or superseded request must not replace a newer
// page. A failure returns to ExploreReturn — there is nothing to correct, so
// an empty Explore page has nothing to offer (unlike Search, which drops back
// to its input).
func (m Model) commitExploreResult(msg exploreResult) (Model, tea.Cmd) {
	if msg.Ref == "" || msg.Ref != m.ExploreRequestRef {
		return m, nil
	}
	if msg.Err != nil {
		m.ExploreRequestRef = ""
		m.Mode = exploreReturnMode(m)
		return setStatus(m, "Explore failed: "+msg.Err.Error())
	}

	m.ExploreVideos = msg.Videos
	m.ExploreSelected = 0
	m.ExploreRequestRef = ""
	m.Mode = ModeExplore
	if len(msg.Videos) == 0 {
		return setStatus(m, "No recommendations found")
	}
	return setStatus(m, countWithLabel(msg.Videos, "recommendation", ""))
}

// cancelExplore is Esc during the load: drops the ref so the abandoned task's
// late report fails the stale-ref guard, and restores the mode Explore was
// opened from. The spawned task keeps running (nothing kills it).
func cancelExplore(m Model) (Model, tea.Cmd) {
	m.ExploreRequestRef = ""
	m.Mode = exploreReturnMode(m)
	return setStatus(m, "Canceled")
}

// exploreReturnMode resolves ExploreReturn for a return: an unset return
// (older/forced test states) resolves to the base list.
func exploreReturnMode(m Model) Mode {
	if m.ExploreReturn == "" {
		return ModeList
	}
	return m.ExploreReturn
}
