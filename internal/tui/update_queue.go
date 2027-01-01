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
	queue, err := m.Deps.Queue.List()
	if err != nil {
		return setErrorStatus(m, "Could not load queue: "+err.Error())
	}
	m.Queue = queue
	m.QueueSelected = clampIndex(m.QueueSelected, len(queue))
	m.QueueReturn = m.Mode
	m.Mode = ModeQueueManage
	m.Status = nil
	m.StatusKind = ""
	return m, nil
}

// --- key handlers --------------------------------------------------------------------

// handleQueueKey dispatches a key press inside the queue-manage modal.
func handleQueueKey(m Model, msg tea.KeyMsg) (Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			// q closes the modal like Esc, restoring the saved browse mode —
			// not a bare quit: the modal opens over any browse mode and a
			// player may be running, so quitting here would strand it with no
			// checkpoint write.
			m.Mode = modeOrList(m.QueueReturn)
			m.Status = nil
			m.StatusKind = ""
			return m, nil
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
		case "e":
			return enqueueQueueSelected(m, false)
		case "n":
			return enqueueQueueSelected(m, true)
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
	if err := m.Deps.Queue.Remove(item.ID); err != nil {
		m.Confirm = nil
		m.Mode = m.ConfirmReturn
		return setErrorStatus(m, "Could not remove from queue: "+err.Error())
	}
	queue, err := m.Deps.Queue.List()
	if err != nil {
		m.Confirm = nil
		m.Mode = m.ConfirmReturn
		return setErrorStatus(m, "Could not reload queue: "+err.Error())
	}
	m.Queue = queue
	m.QueueSelected = clampIndex(m.QueueSelected, len(queue))
	m.Confirm = nil
	m.Mode = m.ConfirmReturn
	return setStatus(m, "Removed from queue")
}

// reorderQueue moves the selected item up or down through the store seam,
// keeping the cursor on the moved item so repeated presses walk it along
// (playmark's reorder_queued/2).
func reorderQueue(m Model, up bool) (Model, tea.Cmd) {
	item, ok := selectedQueueItem(m)
	if !ok {
		return m, nil
	}
	var err error
	if up {
		err = m.Deps.Queue.MoveUp(item.ID)
	} else {
		err = m.Deps.Queue.MoveDown(item.ID)
	}
	if err != nil {
		return setErrorStatus(m, "Could not reorder queue: "+err.Error())
	}
	queue, err := m.Deps.Queue.List()
	if err != nil {
		return setErrorStatus(m, "Could not reload queue: "+err.Error())
	}
	m.Queue = queue
	// The cursor follows the moved item, not the index it moved from.
	m.QueueSelected = clampIndex(m.QueueSelected, len(queue))
	for i, q := range queue {
		if q.ID == item.ID {
			m.QueueSelected = i
			break
		}
	}
	return m, nil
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

// --- enqueueing -------------------------------------------------------------------------

// enqueueQueueSelected enqueues the selected queue item — tail (next false) or
// play-next (next true) — through the shared enqueue funnel. The queue allows
// duplicates, so re-enqueuing the same row is a valid repeat.
func enqueueQueueSelected(m Model, next bool) (Model, tea.Cmd) {
	item, ok := selectedQueueItem(m)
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
