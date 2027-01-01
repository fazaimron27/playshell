package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/store"
)

// This file is the watch-history modal: the Go mirror of playmark's
// Playmark.TUI.HistoryActions. History is written from startPlay — nothing
// here records a play; this module only reads the log back and acts on it.
// Like the queue it stores *content* rather than a handle, so each row
// carries the play fields (title, url, local flag, author) a replay needs and
// a replay never re-fetches. Unlike the queue, a rewatch upserts on the URL
// rather than appending, so the list holds one row per video.
//
// The modal shape mirrors the queue's: open over any browse mode (including
// Search and Explore), Esc restores the mode it was opened from
// (HistoryReturn), and destructive keys stage through the shared :confirm
// mode. "e"/"n" enqueue the selected entry — the same enqueue funnel every
// list uses.

// --- opening -----------------------------------------------------------------------

// openHistory opens the watch-history modal, remembering the mode to restore
// on Esc and refreshing the list so a play recorded since mount shows in
// order (playmark's open_history/1). The list read is spawned rather than run
// inline — a large history takes tens of ms to scan from SQLite, and Update
// must not block — and commitHistoryLoaded fills it in when it lands.
func openHistory(m Model) (Model, tea.Cmd) {
	m.HistoryReturn = m.Mode
	m.Mode = ModeHistory
	m.Status = nil
	m.StatusKind = ""
	m.HistorySelected = clampIndex(m.HistorySelected, len(m.History))
	ref := newRef()
	m.HistoryRequestRef = ref
	m.HistoryLoading = true
	deps := m.Deps
	return m, spawn(ref, func() tea.Msg {
		items, err := deps.History.List()
		return historyLoadedMsg{Items: items, Err: err}
	})
}

// commitHistoryLoaded folds a finished history read into the model. A stale
// ref (a newer open superseded this read) is dropped. On error the modal
// closes back to where it was opened from and the reason lands in the footer,
// matching what the old inline read did.
func commitHistoryLoaded(m Model, msg historyLoadedMsg) (Model, tea.Cmd) {
	if msg.Ref != m.HistoryRequestRef {
		return m, nil
	}
	m.HistoryLoading = false
	if msg.Err != nil {
		if m.Mode == ModeHistory {
			m.Mode = m.HistoryReturn
		}
		return setErrorStatus(m, "Could not load history: "+msg.Err.Error())
	}
	// A play recorded while the read was in flight left a row in m.History
	// (provisional, or already replaced by its persisted form) that the read
	// may not include; keep those rows ahead of the loaded list instead of
	// dropping the new play. On a collision the newer PlayedAt wins.
	loaded := make(map[string]int, len(msg.Items))
	for i, it := range msg.Items {
		loaded[it.URL] = i
	}
	var ahead []store.HistoryItem
	for _, it := range m.History {
		if i, ok := loaded[it.URL]; ok {
			if it.PlayedAt.After(msg.Items[i].PlayedAt) {
				msg.Items[i] = it
			}
			continue
		}
		ahead = append(ahead, it)
	}
	if len(ahead) > 0 {
		msg.Items = append(ahead, msg.Items...)
	}
	m.History = msg.Items
	m.HistorySelected = clampIndex(m.HistorySelected, len(m.History))
	return m, nil
}

// --- key handlers --------------------------------------------------------------------

// handleHistoryKey dispatches a key press inside the watch-history modal.
func handleHistoryKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "j":
			return moveHistoryBy(m, 1), nil
		case "k":
			return moveHistoryBy(m, -1), nil
		case "g":
			return moveHistoryJump(m, jumpTop), nil
		case "G":
			return moveHistoryJump(m, jumpBottom), nil
		case "d":
			return confirmRemoveHistory(m)
		case "c":
			return confirmClearHistory(m)
		case "e":
			return enqueueHistorySelected(m, false)
		case "n":
			return enqueueHistorySelected(m, true)
		}
	case tea.KeyDown:
		return moveHistoryBy(m, 1), nil
	case tea.KeyUp:
		return moveHistoryBy(m, -1), nil
	case tea.KeyHome:
		return moveHistoryJump(m, jumpTop), nil
	case tea.KeyEnd:
		return moveHistoryJump(m, jumpBottom), nil
	case tea.KeyPgUp:
		return moveHistoryBy(m, -pageStep()), nil
	case tea.KeyPgDown:
		return moveHistoryBy(m, pageStep()), nil
	case tea.KeyEnter:
		return replaySelectedHistory(m)
	case tea.KeyEsc:
		m.Mode = modeOrList(m.HistoryReturn)
		m.Status = nil
		m.StatusKind = ""
		return m, nil
	}
	return m, nil
}

// moveHistoryBy moves the history cursor by a signed delta, clamped at both
// ends.
func moveHistoryBy(m Model, delta int) Model {
	if len(m.History) == 0 {
		return m
	}
	m.HistorySelected = clamp(m.HistorySelected+delta, 0, len(m.History)-1)
	return m
}

// moveHistoryJump moves the history cursor to a jump-to-edge target.
func moveHistoryJump(m Model, target jumpTarget) Model {
	if idx, ok := jumpIndex(target, len(m.History)); ok {
		m.HistorySelected = idx
	}
	return m
}

// selectedHistoryItem resolves the cursor's history row.
func selectedHistoryItem(m Model) (store.HistoryItem, bool) {
	if m.HistorySelected >= len(m.History) {
		return store.HistoryItem{}, false
	}
	return m.History[m.HistorySelected], true
}

// --- pruning --------------------------------------------------------------------------

// confirmRemoveHistory stages the single-entry remove behind a confirmation,
// mirroring playmark's confirm_remove_history/1. The selection index survives
// the :confirm mode, so removeHistory resolves the same entry on "y".
func confirmRemoveHistory(m Model) (Model, tea.Cmd) {
	item, ok := selectedHistoryItem(m)
	if !ok {
		return setStatus(m, "No history entry selected")
	}
	m.Confirm = &Confirm{
		Action: "remove_history",
		Prompt: `Remove "` + item.Title + `" from history?`,
	}
	m.ConfirmReturn = m.Mode
	m.Mode = ModeConfirm
	m.Status = nil
	m.StatusKind = ""
	return m, nil
}

// removeHistory runs the staged remove (playmark's remove_history/1).
func removeHistory(m Model) (Model, tea.Cmd) {
	item, ok := selectedHistoryItem(m)
	if !ok {
		m.Mode = m.ConfirmReturn
		m.Confirm = nil
		return m, nil
	}
	// The remove and the re-read both run in the spawned task: re-reading a
	// large history scans the whole table (~25ms at 10k rows), and Update must
	// not block on it. The modal closes immediately; commitHistoryRemoved
	// fills the list in when the result lands.
	ref := newRef()
	m.HistoryRequestRef = ref
	m.Confirm = nil
	m.Mode = m.ConfirmReturn
	deps := m.Deps
	return m, spawn(ref, func() tea.Msg {
		if err := deps.History.Remove(item.ID); err != nil {
			return historyRemovedMsg{Err: err}
		}
		items, err := deps.History.List()
		return historyRemovedMsg{Items: items, Err: err, Reload: err != nil}
	})
}

// commitHistoryRemoved folds a finished removal into the model. A stale ref
// (a newer history read superseded it) is dropped.
func commitHistoryRemoved(m Model, msg historyRemovedMsg) (Model, tea.Cmd) {
	if msg.Ref != m.HistoryRequestRef {
		return m, nil
	}
	m.HistoryLoading = false
	if msg.Err != nil {
		text := "Could not remove from history: "
		if msg.Reload {
			text = "Could not reload history: "
		}
		return setErrorStatus(m, text+msg.Err.Error())
	}
	m.History = msg.Items
	m.HistorySelected = clampIndex(m.HistorySelected, len(m.History))
	return setStatus(m, "Removed from history")
}

// confirmClearHistory stages the whole-history clear behind a confirmation.
// An empty history gets a hint instead of a prompt for nothing
// (playmark's confirm_clear_history/1).
func confirmClearHistory(m Model) (Model, tea.Cmd) {
	if len(m.History) == 0 {
		return setStatus(m, "History is already empty")
	}
	m.Confirm = &Confirm{
		Action: "clear_history",
		Prompt: "Clear all " + countWithLabel(m.History, "history entry", "history entries") + "?",
	}
	m.ConfirmReturn = m.Mode
	m.Mode = ModeConfirm
	m.Status = nil
	m.StatusKind = ""
	return m, nil
}

// clearHistory runs the staged clear (playmark's clear_history/1).
func clearHistory(m Model) (Model, tea.Cmd) {
	if err := m.Deps.History.Clear(); err != nil {
		m.Confirm = nil
		m.Mode = m.ConfirmReturn
		return setErrorStatus(m, "Could not clear history: "+err.Error())
	}
	m.History = nil
	m.HistorySelected = 0
	m.Confirm = nil
	m.Mode = m.ConfirmReturn
	return setStatus(m, "History cleared")
}

// --- replaying and enqueueing -----------------------------------------------------------

// replaySelectedHistory is Enter in the modal: it replays the selected entry
// through the shared play funnel. The history item carries its own local flag,
// so the play path forks (local file vs YouTube URL) without re-deriving it.
// A no-op on an empty list.
func replaySelectedHistory(m Model) (Model, tea.Cmd) {
	item, ok := selectedHistoryItem(m)
	if !ok {
		return m, nil
	}
	play := playItem{
		Title:  item.Title,
		URL:    item.URL,
		Author: item.Author,
		Local:  item.Local,
	}
	return startPlay(m, play)
}

// enqueueHistorySelected enqueues the selected history entry — tail (next
// false) or play-next (next true) — through the shared enqueue funnel.
// History items carry their own local flag, so the queue fork is free.
func enqueueHistorySelected(m Model, next bool) (Model, tea.Cmd) {
	item, ok := selectedHistoryItem(m)
	if !ok {
		return m, nil
	}
	play := playItem{
		Title:  item.Title,
		URL:    item.URL,
		Author: item.Author,
		Local:  item.Local,
	}
	return enqueueVideoRow(m, play, next)
}
