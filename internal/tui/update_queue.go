package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"github.com/fazaimron27/playshell/internal/store"
)

// This file is the queue-manage modal: the Go mirror of playmark's
// Playmark.TUI.QueueActions. Like history it stores *content* rather than a
// handle — a queued row carries the source-agnostic play fields (title, url,
// local flag, author) the play path needs, so it replays without re-fetching,
// and duplicates are allowed (the deliberate opposite of the unique-index
// contexts).
//
// The modal opens over any browse mode — including with a player running — and
// Esc restores the mode it was opened from (QueueReturn). Every destructive
// key (remove one, clear all) is staged behind the shared :confirm mode rather
// than acting immediately, mirroring a list delete: the staged Confirm action
// runs from performConfirmed on "y".

// --- opening -----------------------------------------------------------------------

// openQueue opens the queue-manage modal, remembering the mode to restore on
// Esc and refreshing the in-memory queue from the store (playmark's
// open_queue/1). The cursor is clamped into the refreshed list.
func openQueue(m Model) (Model, tea.Cmd) {
	// The read is spawned: the modal opens immediately and fills in when the
	// list lands (a large queue scans off the UI goroutine). On error
	// commitQueueOp closes the modal back to where it was opened from.
	m.QueueReturn = m.Mode
	m.Mode = ModeQueueManage
	m.Status = nil
	m.StatusKind = ""
	m.QueueSelected = clampIndex(m.QueueSelected, len(m.Queue))
	ref := newRef()
	m.QueueRequestRef = ref
	deps := m.Deps
	return m, spawn(ref, func() tea.Msg {
		items, err := deps.Queue.List()
		return queueOpMsg{Op: "open", Items: items, Err: err}
	})
}

// commitQueueOp folds a finished queue store operation into the model. A
// stale ref (a newer operation superseded it) is dropped.
func commitQueueOp(m Model, msg queueOpMsg) (Model, tea.Cmd) {
	if msg.Ref != m.QueueRequestRef {
		return m, nil
	}
	if msg.Err != nil {
		switch msg.Op {
		case "open":
			if m.Mode == ModeQueueManage {
				m.Mode = modeOrList(m.QueueReturn)
			}
			return setErrorStatus(m, "Could not load queue: "+msg.Err.Error())
		case "remove":
			if msg.Reload {
				return setErrorStatus(m, "Could not reload queue: "+msg.Err.Error())
			}
			return setErrorStatus(m, "Could not remove from queue: "+msg.Err.Error())
		case "reorder":
			if msg.Reload {
				return setErrorStatus(m, "Could not reload queue: "+msg.Err.Error())
			}
			return setErrorStatus(m, "Could not reorder queue: "+msg.Err.Error())
		case "enqueue":
			if msg.Reload {
				return setErrorStatus(m, "Could not reload queue: "+msg.Err.Error())
			}
			return setErrorStatus(m, "Couldn't queue that item")
		}
		return setErrorStatus(m, msg.Err.Error())
	}
	m.Queue = msg.Items
	m.QueueSelected = clampIndex(m.QueueSelected, len(msg.Items))
	switch msg.Op {
	case "open":
		if m.Mode == ModeQueueManage {
			m.Status = nil
			m.StatusKind = ""
		}
	case "remove":
		return setStatus(m, "Removed from queue")
	case "reorder":
		// The cursor follows the moved item, not the index it moved from.
		for i, q := range msg.Items {
			if q.ID == msg.Moved {
				m.QueueSelected = i
				break
			}
		}
	case "enqueue":
		return setStatus(m, msg.Status)
	}
	return m, nil
}

// --- key handlers --------------------------------------------------------------------

// handleQueueKey dispatches a key press inside the queue-manage modal.
func handleQueueKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			return m, tea.Quit
		case "j":
			return moveQueueBy(m, 1), nil
		case "k":
			return moveQueueBy(m, -1), nil
		case "g":
			return moveQueueJump(m, jumpTop), nil
		case "G":
			return moveQueueJump(m, jumpBottom), nil
		case "[":
			return reorderQueue(m, true)
		case "]":
			return reorderQueue(m, false)
		case "d":
			return confirmRemoveQueued(m)
		case "c":
			return confirmClearQueue(m)
		}
	case tea.KeyDown:
		return moveQueueBy(m, 1), nil
	case tea.KeyUp:
		return moveQueueBy(m, -1), nil
	case tea.KeyHome:
		return moveQueueJump(m, jumpTop), nil
	case tea.KeyEnd:
		return moveQueueJump(m, jumpBottom), nil
	case tea.KeyPgUp:
		return moveQueueBy(m, -pageStep()), nil
	case tea.KeyPgDown:
		return moveQueueBy(m, pageStep()), nil
	case tea.KeyEnter:
		return startQueue(m)
	case tea.KeyEsc:
		m.Mode = modeOrList(m.QueueReturn)
		m.Status = nil
		m.StatusKind = ""
		return m, nil
	}
	return m, nil
}

// moveQueueBy moves the queue cursor by a signed delta, clamped at both ends.
func moveQueueBy(m Model, delta int) Model {
	if len(m.Queue) == 0 {
		return m
	}
	m.QueueSelected = clamp(m.QueueSelected+delta, 0, len(m.Queue)-1)
	return m
}

// moveQueueJump moves the queue cursor to a jump-to-edge target.
func moveQueueJump(m Model, target jumpTarget) Model {
	if idx, ok := jumpIndex(target, len(m.Queue)); ok {
		m.QueueSelected = idx
	}
	return m
}

// selectedQueueItem resolves the cursor's queue row.
func selectedQueueItem(m Model) (store.QueueItem, bool) {
	if m.QueueSelected >= len(m.Queue) {
		return store.QueueItem{}, false
	}
	return m.Queue[m.QueueSelected], true
}

// --- removing and reordering -----------------------------------------------------------

// confirmRemoveQueued stages the single-item remove behind a confirmation,
// mirroring playmark's confirm_remove_queued/1. A no-op on an empty queue.
func confirmRemoveQueued(m Model) (Model, tea.Cmd) {
	item, ok := selectedQueueItem(m)
	if !ok {
		return m, nil
	}
	m.Confirm = &Confirm{
		Action: "remove_queued",
		Prompt: `Remove "` + item.Title + `" from the queue?`,
	}
	m.ConfirmReturn = m.Mode
	m.Mode = ModeConfirm
	m.Status = nil
	m.StatusKind = ""
	return m, nil
}

// removeQueued runs the staged remove: deletes through the store seam, re-reads
// the queue, and clamps the cursor (playmark's remove_queued/1).
func removeQueued(m Model) (Model, tea.Cmd) {
	item, ok := selectedQueueItem(m)
	if !ok {
		m.Mode = m.ConfirmReturn
		m.Confirm = nil
		return m, nil
	}
	// Remove and re-read run in the spawned task; the modal closes now and
	// commitQueueOp reports the outcome.
	ref := newRef()
	m.QueueRequestRef = ref
	m.Confirm = nil
	m.Mode = m.ConfirmReturn
	deps := m.Deps
	return m, spawn(ref, func() tea.Msg {
		if err := deps.Queue.Remove(item.ID); err != nil {
			return queueOpMsg{Op: "remove", Err: err}
		}
		items, err := deps.Queue.List()
		return queueOpMsg{Op: "remove", Items: items, Err: err, Reload: err != nil}
	})
}

// reorderQueue moves the selected item up or down through the store seam,
// keeping the cursor on the moved item so repeated presses walk it along
// (playmark's reorder_queued/2).
func reorderQueue(m Model, up bool) (Model, tea.Cmd) {
	item, ok := selectedQueueItem(m)
	if !ok {
		return m, nil
	}
	ref := newRef()
	m.QueueRequestRef = ref
	deps := m.Deps
	return m, spawn(ref, func() tea.Msg {
		var err error
		if up {
			err = deps.Queue.MoveUp(item.ID)
		} else {
			err = deps.Queue.MoveDown(item.ID)
		}
		if err != nil {
			return queueOpMsg{Op: "reorder", Err: err}
		}
		items, err := deps.Queue.List()
		return queueOpMsg{Op: "reorder", Items: items, Moved: item.ID, Err: err, Reload: err != nil}
	})
}

// --- clearing ----------------------------------------------------------------------------

// confirmClearQueue stages the whole-queue clear behind a confirmation. An
// empty queue gets a hint instead of a prompt for nothing
// (playmark's confirm_clear_queue/1).
func confirmClearQueue(m Model) (Model, tea.Cmd) {
	if len(m.Queue) == 0 {
		return setStatus(m, "Queue is already empty")
	}
	m.Confirm = &Confirm{
		Action: "clear_queue",
		Prompt: "Clear all " + countWithLabel(m.Queue, "queued item", "") + "?",
	}
	m.ConfirmReturn = m.Mode
	m.Mode = ModeConfirm
	m.Status = nil
	m.StatusKind = ""
	return m, nil
}

// clearQueue runs the staged clear (playmark's clear_queue/1).
func clearQueue(m Model) (Model, tea.Cmd) {
	if err := m.Deps.Queue.Clear(); err != nil {
		m.Confirm = nil
		m.Mode = m.ConfirmReturn
		return setErrorStatus(m, "Could not clear queue: "+err.Error())
	}
	m.Queue = nil
	m.QueueSelected = 0
	m.Confirm = nil
	m.Mode = m.ConfirmReturn
	return setStatus(m, "Queue cleared")
}

// --- starting playback from the head ------------------------------------------------------

// startQueue is Enter in the modal: it plays the head of the queue through the
// shared play funnel, origin :queue — the minimal form of playmark's
// start_queue/1 (the queue's auto-advance on completion belongs to task 6.4's
// playback funnel). A no-op (with a status) on an empty queue.
func startQueue(m Model) (Model, tea.Cmd) {
	if len(m.Queue) == 0 {
		return setErrorStatus(m, "Queue is empty")
	}
	head := m.Queue[0]
	item := playItem{
		Title:   head.Title,
		URL:     head.URL,
		Author:  head.Author,
		Local:   head.Local,
		QueueID: head.ID,
	}
	return startPlay(m, item)
}
